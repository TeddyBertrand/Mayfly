// Command mayfly runs the receiver and the provisioner in one process.
// An in-memory job queue joins them, and the ops endpoints have their own listener.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/TeddyBertrand/Mayfly/internal/config"
	"github.com/TeddyBertrand/Mayfly/internal/github"
	"github.com/TeddyBertrand/Mayfly/internal/learn"
	"github.com/TeddyBertrand/Mayfly/internal/logkey"
	"github.com/TeddyBertrand/Mayfly/internal/metrics"
	"github.com/TeddyBertrand/Mayfly/internal/ops"
	"github.com/TeddyBertrand/Mayfly/internal/provisioner"
	"github.com/TeddyBertrand/Mayfly/internal/proxy"
	"github.com/TeddyBertrand/Mayfly/internal/receiver"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	// serverWebhook and serverOps name the two HTTP servers in logs.
	serverWebhook = "webhook"
	serverOps     = "ops"
)

// main wires config, the GitHub client, the Docker backend, the provisioner and the receiver,
// and runs them until SIGTERM or SIGINT.
func main() {
	args := os.Args[1:]
	if printVersion(args, os.Stdout) {
		return
	}
	if len(args) == 1 && args[0] == "--healthcheck" {
		os.Exit(runHealthcheck())
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	logger.Info("mayfly starting", logkey.Version, version)
	if err := run(logger); err != nil {
		logger.Error("mayfly failed", logkey.Err, err)
		os.Exit(1)
	}
}

// newLearning returns the learner saving to path and the list it saves, or nils when path is empty.
// An unreadable list is logged and starts over, since jobs run fine without it.
func newLearning(path string, logger *slog.Logger) (docker.Observer, *learn.Store) {
	if path == "" {
		return nil, nil
	}
	store, err := learn.Open(path)
	if err != nil {
		logger.Warn("learned list unreadable, starting empty", logkey.Err, err)
	}
	logger.Info("learning from jobs, per repository", logkey.File, path, logkey.Total, len(store.Repos()))
	return learn.NewLearner(store, logger), store
}

// startRebaker rebuilds the learned image in the background when learning is on and the quiet period is
// not 0. The returned channel closes once the loop has stopped, or at once when it never started.
func startRebaker(ctx context.Context, store *learn.Store, backend *docker.Backend, pcfg config.ProvisionerConfig, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	if store == nil || pcfg.LearnedQuiet == 0 {
		close(done)
		return done
	}
	builder := learn.NewBuilder(store, learn.NewResolver(), backend, pcfg.WorkerImage, logger)
	rebaker := learn.NewRebaker(store, builder, backend, pcfg.LearnedQuiet, pcfg.LearnedEvictAfter, pcfg.LearnedMaxRepos, logger)
	logger.Info("each repository's learned image rebuilds after its learning goes quiet", logkey.Wait, pcfg.LearnedQuiet.String(),
		logkey.MaxAge, pcfg.LearnedEvictAfter.String(), logkey.Total, pcfg.LearnedMaxRepos)
	go func() {
		rebaker.Run(ctx)
		close(done)
	}()
	return done
}

// run builds every component and blocks until shutdown completes.
func run(logger *slog.Logger) error {
	rcfg, err := config.LoadReceiver(os.Getenv, os.ReadFile)
	if err != nil {
		return err
	}
	pcfg, err := config.LoadProvisioner(os.Getenv, os.ReadFile, version, proxy.Settings())
	if err != nil {
		return err
	}
	price, err := config.LoadHostHourlyPrice(os.Getenv)
	if err != nil {
		return err
	}
	logger.Info("worker image selected", logkey.Image, pcfg.WorkerImage)
	key, err := github.ParsePrivateKey(pcfg.App.Key)
	if err != nil {
		return err
	}

	instance, err := newInstanceID()
	if err != nil {
		return err
	}
	logger = logger.With(logkey.Instance, instance)

	reg := metrics.NewRegistry()
	m := metrics.NewMayfly(reg)
	m.RegisterHostPrice(price)
	gh := github.NewClient(pcfg.App.APIURL, pcfg.App.ID, key)
	learner, learned := newLearning(pcfg.LearnedFile, logger)
	backend := docker.New(docker.Options{
		Socket: pcfg.Docker.Socket, Image: pcfg.WorkerImage, Network: pcfg.WorkerNetwork,
		CacheURL: pcfg.CacheURL, TmpfsBytes: pcfg.TmpfsBytes,
		Limits:   docker.Limits{MemoryBytes: pcfg.WorkerMemoryBytes, NanoCPUs: pcfg.WorkerNanoCPUs, Pids: int64(pcfg.WorkerPids)},
		ProxyEnv: proxy.WorkerEnv(pcfg.ProxyURLs),
		Files:    proxy.WorkerFiles(pcfg.ProxyURLs),
		Timeout:  pcfg.WorkerTimeout + pcfg.PoolIdleTimeout, Owner: instance, Metrics: m,
		Observer: learner,
	}, logger)
	prov := provisioner.New(gh, backend, provisioner.Options{
		Labels: rcfg.RunnerLabels, Workers: pcfg.Workers, QueueSize: pcfg.QueueSize, HostTag: pcfg.HostTag, Metrics: m,
		Policy: gh, TrustedPublicRepos: pcfg.TrustedPublicRepos,
		Pool: provisioner.PoolOptions{
			Repos: pcfg.PoolRepos, Size: pcfg.PoolSize, Max: pcfg.PoolMax, IdleTimeout: pcfg.PoolIdleTimeout,
			Installations: gh, Remover: gh,
		},
	}, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	rebakeDone := startRebaker(ctx, learned, backend, pcfg, logger)

	provDone := make(chan struct{})
	go func() {
		prov.Run(ctx)
		close(provDone)
	}()

	opsErr := make(chan error, 1)
	go func() {
		opsErr <- ops.Run(ctx, config.LoadOpsAddr(os.Getenv), rcfg.ShutdownTimeout,
			ops.NewHandler(instance, metrics.Handler(reg)), logger.With(logkey.Server, serverOps))
		// Stop everything if the ops server failed on its own, e.g. the port was taken.
		stop()
	}()

	err = receiver.Run(ctx, rcfg, logger.With(logkey.Server, serverWebhook), receiver.Handoff{OnQueued: prov.Enqueue, OnUpdate: prov.Update})
	// Stop the provisioner and the ops server too if the receiver failed on its own.
	stop()
	<-provDone
	<-rebakeDone
	return errors.Join(err, <-opsErr)
}
