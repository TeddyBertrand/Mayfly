// Swaps the Mayfly instance that receives the webhooks for a chosen release, and back.

package benchui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	// ImageRepo is where every Mayfly release image is published.
	ImageRepo = "ghcr.io/teddybertrand/mayfly"
	// targetName is the container of the Mayfly version under test.
	targetName = "mayfly-bench"
	// setWebhookName is the one-off container that points the App webhook at the tunnel.
	setWebhookName = "mayfly-bench-setwebhook"
	// serviceAlias is the name the tunnel forwards webhooks to; the version under test takes it over.
	serviceAlias = "mayfly"
	// benchHostTag marks the runners of the version under test, so jobs taken by another instance are flagged.
	benchHostTag = "bench"
	// hostTagEnv is the setting that carries the host tag.
	hostTagEnv = "MAYFLY_HOST_TAG"
	// workerCPUsEnv and workersEnv are the settings a CPU sweep and a burst change.
	workerCPUsEnv = "MAYFLY_WORKER_CPUS"
	workersEnv    = "MAYFLY_WORKERS"
	// setWebhookPath is the setwebhook binary inside the Mayfly image.
	setWebhookPath = "/usr/local/bin/setwebhook"
	// webhookPath is Mayfly's webhook route; a GET answers 405 once the tunnel reaches it.
	webhookPath = "/webhook"
	// stopGrace lets a stopping Mayfly remove its workers, as compose.yaml's stop_grace_period does.
	stopGrace = time.Minute
	// tunnelWait and reachWait bound how long the tunnel URL and the webhook take to appear.
	tunnelWait = 30 * time.Second
	reachWait  = 3 * time.Minute
	// pollEvery is how often those two are checked.
	pollEvery = 2 * time.Second
	// probeTimeout bounds one HTTP check.
	probeTimeout = 5 * time.Second
	// maxProbeBody caps how much of the tunnel's answer is read.
	maxProbeBody = 64 << 10
	// activeNone and activeStopped are what Active reports when no Mayfly exists, or the usual one is stopped.
	activeNone    = "not set up"
	activeStopped = "stopped"
	// labelRole marks the containers bench serve starts.
	labelRole = "mayfly.role"
)

var (
	// tunnelHostPattern finds the quick tunnel's host name in cloudflared's metrics answer.
	tunnelHostPattern = regexp.MustCompile(`[a-z0-9-]+\.trycloudflare\.com`)
	// cpuPattern accepts what MAYFLY_WORKER_CPUS takes: a positive number such as 2 or 1.5.
	cpuPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	// versionPattern accepts a release tag such as v0.4.6 or 0.4.6.
	versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)
	// hostTagSince is the first release that names runners after MAYFLY_HOST_TAG (decision 031).
	hostTagSince = [3]int{0, 4, 6}
	// oldestImage is the first release with an image on GHCR.
	oldestImage = [3]int{0, 2, 0}
)

// Docker is the part of docker.Control the switch uses.
type Docker interface {
	Inspect(ctx context.Context, name string) (docker.Container, bool, error)
	EnsureImage(ctx context.Context, image string) error
	Run(ctx context.Context, name string, spec docker.RunSpec) (string, error)
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string, grace time.Duration) error
	Remove(ctx context.Context, name string) error
	Wait(ctx context.Context, name string) (int, error)
}

// Mayfly swaps the Mayfly instance that receives this machine's webhooks for a chosen release, and back.
// The copy keeps the usual container's settings, secrets and network name, so only the image changes.
type Mayfly struct {
	docker  Docker
	http    *http.Client
	base    string
	tunnel  string
	metrics string
	sleep   func(ctx context.Context, d time.Duration) error
	// public turns the tunnel's host name into its address; tests point it at a local server.
	public func(host string) string
}

// NewMayfly returns a switch for the usual Mayfly container base, the tunnel container tunnel, and the
// cloudflared metrics URL that tells the tunnel's public address.
func NewMayfly(d Docker, base, tunnel, metrics string) *Mayfly {
	return &Mayfly{docker: d, http: &http.Client{Timeout: probeTimeout}, base: base, tunnel: tunnel, metrics: metrics, sleep: sleep,
		public: func(host string) string { return "https://" + host }}
}

// Prepare starts release version in place of the usual Mayfly and points the webhook at it, describing each
// step through say. It returns the host tag the benchmark should check, empty for releases without one.
func (m *Mayfly) Prepare(ctx context.Context, t Target, say func(string)) (string, error) {
	tagged := true
	if t.Version != "" {
		v, ok := parseVersion(t.Version)
		if !ok {
			return "", fmt.Errorf("%q is not a release version such as 0.4.6", t.Version)
		}
		if less(v, oldestImage) {
			return "", fmt.Errorf("Mayfly %s has no published image; the oldest one is 0.2.0", t.Version)
		}
		tagged = !less(v, hostTagSince)
	}
	if t.CPUs != "" && !cpuPattern.MatchString(t.CPUs) {
		return "", fmt.Errorf("%q is not a number of CPUs such as 2 or 1.5", t.CPUs)
	}
	base, found, err := m.docker.Inspect(ctx, m.base)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("Mayfly is not set up on this machine yet: run `make compose-dev` once, then try again")
	}
	// The usual image is the one built from this repository, which has every setting.
	image := base.Image
	if t.Version != "" {
		image = ImageRepo + ":" + strings.TrimPrefix(t.Version, "v")
		say("Downloading Mayfly " + t.Version + " (only the first time)")
		if err := m.docker.EnsureImage(ctx, image); err != nil {
			return "", err
		}
	}
	say("Pausing your usual Mayfly")
	if err := m.docker.Stop(ctx, m.base, stopGrace); err != nil {
		return "", err
	}
	if err := m.docker.Stop(ctx, targetName, stopGrace); err != nil {
		return "", err
	}
	if err := m.docker.Remove(ctx, targetName); err != nil {
		return "", err
	}
	say("Starting " + t.String())
	env := withEnv(base.Env, hostTagEnv, benchHostTag)
	if t.CPUs != "" {
		env = withEnv(env, workerCPUsEnv, t.CPUs)
	}
	if t.Workers > 0 {
		env = withEnv(env, workersEnv, strconv.Itoa(t.Workers))
	}
	spec := docker.RunSpec{Image: image, Env: env, User: base.User, GroupAdd: base.GroupAdd,
		Binds: base.Binds, Network: base.Network, Aliases: []string{serviceAlias}, ReadOnly: base.ReadOnly,
		Labels: map[string]string{labelRole: "bench-target"}}
	if _, err := m.docker.Run(ctx, targetName, spec); err != nil {
		return "", err
	}
	url, err := m.tunnelURL(ctx, say)
	if err != nil {
		return "", err
	}
	say("Telling GitHub where to send jobs")
	if err := m.setWebhook(ctx, base, url+webhookPath); err != nil {
		return "", err
	}
	say("Waiting until GitHub can reach Mayfly")
	if err := m.waitReachable(ctx, url+webhookPath); err != nil {
		return "", err
	}
	if !tagged {
		return "", nil
	}
	return benchHostTag, nil
}

// Target is a Mayfly setting under test: a release (empty for the usual image), the CPUs each job gets
// (empty to keep the usual setting) and how many jobs Mayfly runs at once (0 to keep it).
type Target struct {
	Version string
	CPUs    string
	Workers int
}

// String describes t for the page, e.g. "Mayfly 0.4.6, 2 CPUs per job".
func (t Target) String() string {
	s := "your usual Mayfly"
	if t.Version != "" {
		s = "Mayfly " + t.Version
	}
	if t.CPUs != "" {
		s += ", " + t.CPUs + " CPUs per job"
	}
	if t.Workers > 0 {
		s += ", " + strconv.Itoa(t.Workers) + " jobs at once"
	}
	return s
}

// Changes reports whether t differs from the usual Mayfly, so the page has to start a copy for it.
func (t Target) Changes() bool {
	return t != Target{}
}

// Restore removes the version under test and starts the usual Mayfly again. The tunnel address is unchanged,
// so the webhook needs no update.
func (m *Mayfly) Restore(ctx context.Context) error {
	return errors.Join(m.docker.Remove(ctx, targetName), m.docker.Start(ctx, m.base))
}

// Leftover reports whether a version under test is still there, which only happens after a crash mid-run.
func (m *Mayfly) Leftover(ctx context.Context) (bool, error) {
	_, found, err := m.docker.Inspect(ctx, targetName)
	return found, err
}

// Active describes which Mayfly receives jobs: the version under test, the usual one, or none.
func (m *Mayfly) Active(ctx context.Context) (string, error) {
	if t, found, err := m.docker.Inspect(ctx, targetName); err != nil {
		return "", err
	} else if found && t.Running {
		return "Mayfly " + strings.TrimPrefix(t.Image, ImageRepo+":") + " (under test)", nil
	}
	b, found, err := m.docker.Inspect(ctx, m.base)
	switch {
	case err != nil:
		return "", err
	case !found:
		return activeNone, nil
	case !b.Running:
		return activeStopped, nil
	}
	return "your usual Mayfly (" + strings.TrimPrefix(b.Image, ImageRepo+":") + ")", nil
}

// tunnelURL starts the tunnel if needed and returns its public https address.
func (m *Mayfly) tunnelURL(ctx context.Context, say func(string)) (string, error) {
	if _, found, err := m.docker.Inspect(ctx, m.tunnel); err != nil {
		return "", err
	} else if !found {
		return "", errors.New("the tunnel is not set up on this machine yet: run `make compose-dev` once, then try again")
	}
	say("Opening the tunnel GitHub sends jobs through")
	if err := m.docker.Start(ctx, m.tunnel); err != nil {
		return "", err
	}
	var host string
	err := m.poll(ctx, tunnelWait, func() bool {
		body, _ := m.get(ctx, m.metrics)
		host = tunnelHostPattern.FindString(body)
		return host != ""
	})
	if err != nil {
		return "", fmt.Errorf("the tunnel did not report its address within %s", tunnelWait)
	}
	return m.public(host), nil
}

// setWebhook runs setwebhook from the usual Mayfly image with its settings and secrets, and waits for it.
func (m *Mayfly) setWebhook(ctx context.Context, base docker.Container, url string) error {
	if err := m.docker.Remove(ctx, setWebhookName); err != nil {
		return err
	}
	spec := docker.RunSpec{Image: base.Image, Entrypoint: []string{setWebhookPath}, Cmd: []string{url}, Env: base.Env,
		User: base.User, Binds: base.Binds, Network: base.Network, ReadOnly: base.ReadOnly,
		Labels: map[string]string{labelRole: "bench-setwebhook"}}
	if _, err := m.docker.Run(ctx, setWebhookName, spec); err != nil {
		return err
	}
	code, err := m.docker.Wait(ctx, setWebhookName)
	rmErr := m.docker.Remove(context.WithoutCancel(ctx), setWebhookName)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("setting the webhook failed (exit %d); see `docker logs` of a manual run of setwebhook", code)
	}
	return rmErr
}

// waitReachable waits until GET url answers 405, which only Mayfly's webhook route does.
func (m *Mayfly) waitReachable(ctx context.Context, url string) error {
	err := m.poll(ctx, reachWait, func() bool {
		_, status := m.get(ctx, url)
		return status == http.StatusMethodNotAllowed
	})
	if err != nil {
		return fmt.Errorf("GitHub cannot reach Mayfly through %s after %s; check `docker logs mayfly-bench`", url, reachWait)
	}
	return nil
}

// poll calls done every pollEvery until it reports true or limit passes.
func (m *Mayfly) poll(ctx context.Context, limit time.Duration, done func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for !done() {
		if err := m.sleep(ctx, pollEvery); err != nil {
			return err
		}
	}
	return nil
}

// get fetches url and returns the start of its body and its status, or zero when the request failed.
func (m *Mayfly) get(ctx context.Context, url string) (string, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0
	}
	resp, err := m.http.Do(req)
	if err != nil {
		return "", 0
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxProbeBody))
	return string(b), resp.StatusCode
}

// withEnv returns env with key set to value, replacing an existing entry.
func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, key+"=") {
			out = append(out, e)
		}
	}
	return append(out, key+"="+value)
}

// parseVersion reads a release tag into its three numbers.
func parseVersion(v string) ([3]int, bool) {
	m := versionPattern.FindStringSubmatch(v)
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := range out {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, true
}

// less reports whether version a is older than b.
func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// sleep waits d, or returns ctx's error if it ends first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
