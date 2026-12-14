// Command bench runs the demo workflows on several runner types and summarizes GitHub's job timings.
// See docs/benchmarks.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
	"github.com/TeddyBertrand/Mayfly/internal/benchui"
	"github.com/TeddyBertrand/Mayfly/internal/config"
	"github.com/TeddyBertrand/Mayfly/internal/github"
	"github.com/TeddyBertrand/Mayfly/internal/logkey"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	defaultRepo       = "TeddyBertrand/mayfly-demo"
	defaultRef        = "main"
	defaultWorkflows  = "go-build,npm-test"
	defaultRunners    = "hosted,mayfly,classic"
	defaultWarmup     = 2
	defaultRuns       = 10
	defaultPoll       = 5 * time.Second
	defaultRunTimeout = 10 * time.Minute
	defaultTolerance  = 0.10
	// exitCompareFailed is the exit status when a cell is outside the tolerance, distinct from a usage or I/O error.
	exitCompareFailed = 2
	// resultsPerm lets others read the results; they hold timings and run IDs, nothing secret.
	resultsPerm = 0o644
	// compareFiles is how many CSV files compare takes: a baseline and a repetition.
	compareFiles = 2
	// tokenEnv holds the GitHub token; `gh auth token` prints one with the needed Actions write scope.
	tokenEnv = "GH_TOKEN"
	// tokenFileEnv names a file holding the token, for bench serve in Compose, where it is a secret.
	tokenFileEnv = "GH_TOKEN_FILE"
	// defaultAddr is where bench serve listens: loopback only, since the server holds the token (decision 038).
	defaultAddr = "127.0.0.1:8090"
	// defaultCatalog is the runner catalog, relative to the repository root.
	defaultCatalog = "bench/runners.json"
	// defaultResultsDir is where bench serve writes and reads the CSVs, relative to the repository root.
	defaultResultsDir = "bench/results"
	// defaultMayflyRepo publishes the Mayfly releases the UI can switch to.
	defaultMayflyRepo = "TeddyBertrand/Mayfly"
	// defaultSocket is the Docker socket used to switch Mayfly versions.
	defaultSocket = "/var/run/docker.sock"
	// defaultMayflyContainer and defaultTunnelContainer are the names Compose gives the usual services.
	defaultMayflyContainer = "mayfly-mayfly-1"
	defaultTunnelContainer = "mayfly-tunnel-1"
	// defaultTunnelMetrics is cloudflared's metrics endpoint as compose.yaml publishes it on the host.
	defaultTunnelMetrics = "http://127.0.0.1:20241/quicktunnel"
	// defaultMayflyMetrics is the ops listener of a Mayfly started with make compose-dev, seen from the host.
	defaultMayflyMetrics = "http://127.0.0.1:8081/metrics"
	// defaultPreset is how careful the form's first choice is.
	defaultPreset = "normal"
	// readHeaderTimeout bounds a request's headers; no write timeout, since an event stream stays open.
	readHeaderTimeout = 10 * time.Second
	// shutdownTimeout bounds how long open requests may take to finish on exit.
	shutdownTimeout = 5 * time.Second
)

// errOutsideTolerance reports a comparison where at least one cell moved more than allowed.
var errOutsideTolerance = errors.New("at least one cell is outside the tolerance")

// usage is printed for a missing or unknown subcommand.
const usage = `usage:
  bench run -out results.csv [flags]   dispatch the runs, write a CSV and print the summary
  bench summary results.csv            print the summary of a CSV
  bench compare a.csv b.csv [flags]    check that median totals moved by at most -tolerance
  bench serve [flags]                  start runs from a local web UI and watch each job land`

// main dispatches to a subcommand and exits non-zero on failure.
func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// SIGTERM too: docker stop sends it, and serve must put the usual Mayfly back before exiting.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout, logger)
	switch {
	case err == nil:
	case errors.Is(err, errOutsideTolerance):
		os.Exit(exitCompareFailed)
	default:
		logger.Error("bench failed", logkey.Err, err)
		os.Exit(1)
	}
}

// run executes the subcommand in args, writing tables to out.
func run(ctx context.Context, args []string, out io.Writer, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "run":
		return runBench(ctx, args[1:], out, logger)
	case "summary":
		return runSummary(args[1:], out)
	case "compare":
		return runCompare(args[1:], out)
	case "serve":
		return runServe(ctx, args[1:], logger)
	default:
		return fmt.Errorf("unknown subcommand %q\n%s", args[0], usage)
	}
}

// runBench parses the run flags, runs the benchmark into the CSV file and prints its summary.
func runBench(ctx context.Context, args []string, out io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var (
		cfg                bench.Config
		workflows, runners string
		outPath, apiURL    string
		catalogPath        string
	)
	fs.StringVar(&cfg.Repo, "repo", defaultRepo, "repository holding the demo workflows")
	fs.StringVar(&cfg.Ref, "ref", defaultRef, "git ref to run the workflows on")
	fs.StringVar(&workflows, "workflows", defaultWorkflows, "comma-separated workflow names (file name without .yml)")
	fs.StringVar(&runners, "runners", defaultRunners, "comma-separated runner types from the catalog")
	fs.StringVar(&catalogPath, "catalog", defaultCatalog, "runner catalog giving each runner type's runs-on labels")
	fs.IntVar(&cfg.Warmup, "warmup", defaultWarmup, "warm-up iterations per cell, recorded but not summarized")
	fs.IntVar(&cfg.Runs, "runs", defaultRuns, "measured iterations per cell")
	fs.DurationVar(&cfg.Poll, "poll", defaultPoll, "how often a run's status is checked")
	fs.DurationVar(&cfg.RunTimeout, "run-timeout", defaultRunTimeout, "give up on one run after this long")
	fs.StringVar(&cfg.HostTag, "host-tag", "", "MAYFLY_HOST_TAG of the host under test; mayfly jobs on other runners are recorded as foreign")
	fs.StringVar(&outPath, "out", "", "CSV file to write (required, must not exist)")
	fs.StringVar(&apiURL, "api", config.DefaultGitHubAPIURL, "GitHub REST API base URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg.Workflows, cfg.Runners = splitList(workflows), splitList(runners)
	if outPath == "" {
		return errors.New("-out is required")
	}
	if cfg.Runs < 1 || cfg.Warmup < 0 || len(cfg.Workflows) == 0 || len(cfg.Runners) == 0 {
		return errors.New("need -runs >= 1, -warmup >= 0, and at least one workflow and runner")
	}
	catalog, err := bench.LoadCatalog(catalogPath)
	if err != nil {
		return err
	}
	if cfg.Labels, err = catalog.Labels(cfg.Runners); err != nil {
		return err
	}
	token := os.Getenv(tokenEnv)
	if token == "" {
		return fmt.Errorf("%s is not set; run with %s=$(gh auth token)", tokenEnv, tokenEnv)
	}

	// O_EXCL: never overwrite an earlier benchmark's results.
	f, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	w, err := bench.NewWriter(f)
	if err != nil {
		return err
	}

	sf, err := os.OpenFile(bench.StepsFile(outPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		return err
	}
	defer func() { _ = sf.Close() }()
	sw, err := bench.NewStepWriter(sf)
	if err != nil {
		return err
	}

	var recs []bench.Record
	h := &bench.Harness{API: github.NewTokenClient(apiURL, token), Logger: logger, Now: time.Now, Sleep: bench.SleepContext}
	runErr := h.Run(ctx, cfg, func(r bench.Record) error {
		recs = append(recs, r)
		return errors.Join(w.Write(r), sw.Write(r))
	})
	if err := writeTables(out, recs); err != nil {
		return err
	}
	return runErr
}

// runSummary prints the summary table of one CSV file.
func runSummary(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: bench summary results.csv")
	}
	recs, err := readFile(args[0])
	if err != nil {
		return err
	}
	if err := readStepsFile(bench.StepsFile(args[0]), recs); err != nil {
		return err
	}
	return writeTables(out, recs)
}

// writeTables writes the summary of recs, followed by the phase table when they have steps.
func writeTables(out io.Writer, recs []bench.Record) error {
	if err := bench.WriteSummary(out, bench.Summaries(recs)); err != nil {
		return err
	}
	return bench.WritePhases(out, recs)
}

// readStepsFile adds the steps in the file at path to recs; runs from before step files have none.
func readStepsFile(path string, recs []bench.Record) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := bench.ReadSteps(f, recs); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// runCompare prints how each cell's median total moved between two CSV files and fails outside the tolerance.
func runCompare(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	tolerance := fs.Float64("tolerance", defaultTolerance, "largest allowed change of a median total, as a fraction")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != compareFiles {
		return errors.New("usage: bench compare [-tolerance 0.10] a.csv b.csv")
	}
	a, err := readFile(fs.Arg(0))
	if err != nil {
		return err
	}
	b, err := readFile(fs.Arg(1))
	if err != nil {
		return err
	}
	ok, err := bench.WriteComparison(out, bench.Compare(bench.Summaries(a), bench.Summaries(b), *tolerance), *tolerance)
	if err != nil {
		return err
	}
	if !ok {
		return errOutsideTolerance
	}
	return nil
}

// runServe serves the live UI on a loopback address until ctx ends, then stops a running benchmark and
// waits for it to write its files.
func runServe(ctx context.Context, args []string, logger *slog.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var (
		o                   = benchui.Options{Now: time.Now, Logger: logger}
		addr, api, hostList string
		jobs, runners       string
		socket, metrics     string
		mayflyC, tunnelC    string
		mayflyMetrics       string
	)
	fs.StringVar(&addr, "addr", defaultAddr, "loopback address to listen on")
	fs.StringVar(&o.Dir, "results", defaultResultsDir, "directory the runs are written to and read from")
	fs.StringVar(&o.CatalogPath, "catalog", defaultCatalog, "runner catalog; the page adds runners to it")
	fs.StringVar(&o.Base.Repo, "repo", defaultRepo, "repository holding the benchmark workflows; the page commits new jobs to it")
	fs.StringVar(&o.Base.Ref, "ref", defaultRef, "branch the workflows run on and new jobs are committed to")
	fs.DurationVar(&o.Base.Poll, "poll", defaultPoll, "how often a run's status is checked")
	fs.DurationVar(&o.Base.RunTimeout, "run-timeout", defaultRunTimeout, "give up on one run after this long")
	fs.StringVar(&o.Base.HostTag, "host-tag", "", "MAYFLY_HOST_TAG of the usual Mayfly, used when no version is picked")
	fs.StringVar(&o.MayflyRepo, "mayfly-repo", defaultMayflyRepo, "repository whose releases the version picker lists")
	fs.StringVar(&api, "api", config.DefaultGitHubAPIURL, "GitHub REST API base URL")
	fs.StringVar(&jobs, "workflows", defaultWorkflows, "jobs picked when the page opens")
	fs.StringVar(&runners, "runners", defaultRunners, "runners picked when the page opens")
	fs.StringVar(&socket, "docker-socket", defaultSocket, "Docker socket used to switch Mayfly versions; empty turns switching off")
	fs.StringVar(&mayflyC, "mayfly-container", defaultMayflyContainer, "container of the usual Mayfly")
	fs.StringVar(&tunnelC, "tunnel-container", defaultTunnelContainer, "container of the cloudflared tunnel")
	fs.StringVar(&metrics, "tunnel-metrics", defaultTunnelMetrics, "cloudflared quick tunnel metrics URL, which tells its address")
	fs.StringVar(&mayflyMetrics, "mayfly-metrics", defaultMayflyMetrics, "Mayfly's ops /metrics, read before and after each burst")
	fs.StringVar(&hostList, "hosts", "", "comma-separated host:port browsers use; required to listen beyond loopback, e.g. in a container")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var err error
	if o.Hosts, err = serveHosts(addr, splitList(hostList)); err != nil {
		return err
	}
	if _, err := bench.LoadCatalog(o.CatalogPath); err != nil {
		return err
	}
	token, err := readToken()
	if err != nil {
		return err
	}
	client := github.NewTokenClient(api, token)
	o.API, o.Jobs = client, benchui.NewJobStore(client, o.Base.Repo, o.Base.Ref, time.Now)
	o.Defaults = benchui.Form{Runners: splitList(runners), Jobs: splitList(jobs), Preset: defaultPreset}
	if o.Mayfly, err = mayflySwitch(ctx, socket, mayflyC, tunnelC, metrics, logger); err != nil {
		return err
	}
	o.Probe = &benchui.Probe{MetricsURL: mayflyMetrics, Client: &http.Client{}}
	if o.Mayfly != nil {
		o.Probe.Memory = docker.NewControl(socket).WorkersMemory
	}

	h := &bench.Harness{API: client, Logger: logger, Now: time.Now, Sleep: bench.SleepContext}
	runFn := func(ctx context.Context, cfg bench.Config, hooks benchui.Hooks, emit func(bench.Record) error) error {
		h := *h
		h.OnStart, h.Observe = hooks.OnStart, hooks.Observe
		return h.Run(ctx, cfg, emit)
	}
	m := benchui.NewManager(runFn, o.Dir, time.Now, logger)
	handler, err := benchui.NewServer(m, o)
	if err != nil {
		return err
	}
	// BaseContext ends every request, open event streams included, when ctx ends, so Shutdown does not wait on them.
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: readHeaderTimeout, BaseContext: func(net.Listener) context.Context { return ctx }}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	logger.Info("bench ui listening", logkey.Addr, addr, logkey.URL, "http://"+o.Hosts[0])
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	m.Stop()
	m.Wait()
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(sctx)
}

// mayflySwitch returns the version switch over the Docker socket, or nil when socket is empty or missing.
// It puts the usual Mayfly back if an earlier serve was killed in the middle of a run.
func mayflySwitch(ctx context.Context, socket, mayflyC, tunnelC, metrics string, logger *slog.Logger) (*benchui.Mayfly, error) {
	if socket == "" {
		return nil, nil
	}
	if _, err := os.Stat(socket); err != nil {
		logger.Warn("mayfly version switch off: no docker socket", logkey.Err, err)
		return nil, nil
	}
	mf := benchui.NewMayfly(docker.NewControl(socket), mayflyC, tunnelC, metrics)
	leftover, err := mf.Leftover(ctx)
	if err != nil {
		logger.Warn("mayfly version switch off: docker unreachable", logkey.Err, err)
		return nil, nil
	}
	if leftover {
		logger.Warn("restoring the usual mayfly after an interrupted run")
		if err := mf.Restore(ctx); err != nil {
			return nil, err
		}
	}
	return mf, nil
}

// serveHosts returns the Host values bench serve accepts. Without explicit hosts, addr must be a loopback IP.
// With them, any addr is allowed: in a container the server listens on all interfaces and the published
// port, kept on the host's loopback, decides who reaches it.
func serveHosts(addr string, hosts []string) ([]string, error) {
	if len(hosts) > 0 {
		return hosts, nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("-addr %s: must be a loopback IP such as 127.0.0.1, or name the published hosts with -hosts", addr)
	}
	return benchui.LoopbackHosts(addr)
}

// readToken returns the GitHub token from GH_TOKEN, or from the file GH_TOKEN_FILE names, as Compose secrets are.
func readToken() (string, error) {
	if token := os.Getenv(tokenEnv); token != "" {
		return token, nil
	}
	path := os.Getenv(tokenFileEnv)
	if path == "" {
		return "", fmt.Errorf("%s is not set; run with %s=$(gh auth token), or point %s at a file holding it", tokenEnv, tokenEnv, tokenFileEnv)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", tokenFileEnv, err)
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", fmt.Errorf("%s: %s is empty", tokenFileEnv, path)
	}
	return token, nil
}

// readFile reads the records of the CSV file at path.
func readFile(path string) ([]bench.Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	recs, err := bench.ReadRecords(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return recs, nil
}

// splitList splits a comma-separated flag value, dropping empty items and spaces.
func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
