// Builds a real learned image on the local Docker daemon; opt in with MAYFLY_DOCKER_TEST=1.

package learn

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/config"
	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	liveBase       = "ghcr.io/actions/actions-runner:2.338.2"
	liveBuildLimit = 10 * time.Minute
)

// TestLiveBuild bakes Node and Python into the runner image and runs the result to prove both are usable.
func TestLiveBuild(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to build a learned image on the local Docker daemon")
	}
	backend := docker.New(docker.Options{Socket: config.DefaultDockerSocket, Image: liveBase, Owner: "test-instance"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), liveBuildLimit)
	defer cancel()
	if _, err := backend.ImageExists(ctx, liveBase); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(store, NewResolver(), backend, liveBase, slog.New(slog.NewTextHandler(io.Discard, nil)))
	node := Toolchain{toolNode, "24.22.3", b.arch}
	python := Toolchain{toolPython, "3.12.8", b.arch}
	if _, err := store.Add(testRepo, []Toolchain{node, python}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tag, err := b.Build(ctx, testRepo)
	if err != nil || tag == "" {
		t.Fatalf("Build = %q, %v", tag, err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })

	script := "ls /opt/hostedtoolcache/node/24.22.3/" + node.Arch + ".complete /opt/hostedtoolcache/Python/3.12.8/" + python.Arch + ".complete && " +
		"/opt/hostedtoolcache/node/24.22.3/" + node.Arch + "/bin/node --version && " +
		"/opt/hostedtoolcache/Python/3.12.8/" + python.Arch + "/bin/python --version && id -un && " +
		"test -w /opt/hostedtoolcache/node && test -w /opt/hostedtoolcache/Python"
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--entrypoint", "sh", tag, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("the learned image does not hold a usable toolchain: %v\n%s", err, out)
	}
	for _, want := range []string{"v24.22.3", "Python 3.12.8", "runner"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	again, err := b.Build(ctx, testRepo)
	if err != nil || again != tag {
		t.Errorf("second Build = %q, %v; want the same tag %q", again, err, tag)
	}
}

// TestLiveBuildRust bakes two Rust releases, then checks a job builds with no setup step and no download,
// and that the hook reports stable only once cargo did real work.
func TestLiveBuildRust(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to build a learned image on the local Docker daemon")
	}
	backend := docker.New(docker.Options{Socket: config.DefaultDockerSocket, Image: liveBase, Owner: "test-instance"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), liveBuildLimit)
	defer cancel()
	if _, err := backend.ImageExists(ctx, liveBase); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(store, NewResolver(), backend, liveBase, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := store.Add(testRepo, []Toolchain{{tool.Rust, "stable", b.arch}, {tool.Rust, "1.90.0", b.arch}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tag, err := b.Build(ctx, testRepo)
	if err != nil || tag == "" {
		t.Fatalf("Build = %q, %v", tag, err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })

	hook, err := filepath.Abs(hookScript)
	if err != nil {
		t.Fatal(err)
	}
	report := "MAYFLY_TOOLCHAINS_OUT=/tmp/t MAYFLY_ACTIONS_OUT=/tmp/a sh /hook.sh; "
	// The build runs before any rustup command, like a job without a setup step.
	script := "id -un; cargo --version; " + report + "echo before=[$(cat /tmp/t)]; " +
		"cargo init /tmp/p 2>&1; cargo build --manifest-path /tmp/p/Cargo.toml 2>&1; " + report + "echo after=[$(cat /tmp/t)]; " +
		"rustup toolchain install stable --profile minimal 2>&1; rustup toolchain install 1.90.0 --profile minimal 2>&1"
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "-v", hook+":/hook.sh:ro", "--entrypoint", "sh", tag, "-c", script).CombinedOutput()
	t.Logf("job output (err %v):\n%s", err, out)
	for _, want := range []string{"runner", "before=[]", "after=[rust/stable/" + b.arch + "]"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(string(out), "info: downloading") {
		t.Error("a baked toolchain was downloaded again")
	}
}

// TestLiveBuildUV bakes uv and its Python, then checks uv is found in the tool cache, a project syncs with
// downloads disabled, and the hook reports the Python once the way setup-uv puts its folder on PATH.
func TestLiveBuildUV(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to build a learned image on the local Docker daemon")
	}
	backend := docker.New(docker.Options{Socket: config.DefaultDockerSocket, Image: liveBase, Owner: "test-instance"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), liveBuildLimit)
	defer cancel()
	if _, err := backend.ImageExists(ctx, liveBase); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(store, NewResolver(), backend, liveBase, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := store.Add(testRepo, []Toolchain{{tool.UV, "0.14.0", b.arch}, {tool.UVPython, "3.13.18", b.arch}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tag, err := b.Build(ctx, testRepo)
	if err != nil || tag == "" {
		t.Fatalf("Build = %q, %v", tag, err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })

	hook, err := filepath.Abs(hookScript)
	if err != nil {
		t.Fatal(err)
	}
	native, _ := source.UVArch(b.arch)
	uvDir := "/opt/hostedtoolcache/uv/0.14.0/" + native
	pyDir := "/home/runner/.local/share/uv/python"
	script := "set -e; id -un; ls " + uvDir + ".complete; export UV_PYTHON_INSTALL_DIR=" + pyDir + " PATH=" + uvDir + ":" + pyDir + ":$PATH; " +
		"uv --version; uv python list --only-installed; mkdir /tmp/p; cd /tmp/p; " +
		"printf '[project]\\nname=\"t\"\\nversion=\"0\"\\nrequires-python=\">=3.13\"\\n' > pyproject.toml; " +
		"UV_PYTHON=3.13 uv sync --no-python-downloads 2>&1; " +
		"MAYFLY_TOOLCHAINS_OUT=/tmp/t MAYFLY_ACTIONS_OUT=/tmp/a sh /hook.sh; echo report=[$(cat /tmp/t)]"
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "-v", hook+":/hook.sh:ro", "--entrypoint", "sh", tag, "-c", script).CombinedOutput()
	t.Logf("job output (err %v):\n%s", err, out)
	if err != nil {
		t.Fatalf("the learned image does not run uv on its baked Python: %v", err)
	}
	for _, want := range []string{"runner", "uv 0.14.0", "cpython-3.13.18", "Using CPython 3.13.18", "uv-python/3.13.18/" + b.arch} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

// TestLiveRebake runs one rebake on the real daemon and checks a superseded learned image is removed.
func TestLiveRebake(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to rebake on the local Docker daemon")
	}
	backend := docker.New(docker.Options{Socket: config.DefaultDockerSocket, Image: liveBase, Owner: "test-instance"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), liveBuildLimit)
	defer cancel()
	if _, err := backend.ImageExists(ctx, liveBase); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	old := learnedRepository + ":superseded-test"
	if out, err := exec.Command("docker", "tag", liveBase, old).CombinedOutput(); err != nil {
		t.Skipf("cannot tag %s: %v\n%s", liveBase, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", old).Run() })

	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := NewBuilder(store, NewResolver(), backend, liveBase, logger)
	if _, err := store.Add(testRepo, []Toolchain{{toolNode, "24.22.3", b.arch}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r := NewRebaker(store, b, backend, time.Minute, 0, 0, logger)
	if !r.bake(ctx, testRepo) || r.current[testRepo] == "" {
		t.Fatalf("bake failed, current = %q", r.current[testRepo])
	}
	current := r.current[testRepo]
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", current).Run() })

	tags, err := backend.ListImages(ctx, learnedRepository)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range tags {
		if tag == old {
			t.Errorf("superseded image %s was not removed", old)
		}
	}
	if !strings.Contains(strings.Join(tags, " "), current) {
		t.Errorf("current image %s is not listed in %v", current, tags)
	}
}

// TestLiveBuildPackagesAndActions bakes an apt package and a public action into the runner image,
// and checks that a package outside the base's sources and a private action are left out.
func TestLiveBuildPackagesAndActions(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to build a learned image on the local Docker daemon")
	}
	backend := docker.New(docker.Options{Socket: config.DefaultDockerSocket, Image: liveBase, Owner: "test-instance"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), liveBuildLimit)
	defer cancel()
	if _, err := backend.ImageExists(ctx, liveBase); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(store, NewResolver(), backend, liveBase, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := store.AddPackages(testRepo, []string{"jq", "not-a-real-package"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddActions(testRepo, []Action{{"actions", "checkout", "v4"}, {"mayfly-test-nobody", "no-such-repo", "v1"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	tag, err := b.Build(ctx, testRepo)
	if err != nil || tag == "" {
		t.Fatalf("Build = %q, %v", tag, err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })

	script := "jq --version && ls /opt/actionarchivecache && for f in /opt/actionarchivecache/actions_checkout/*.tar.gz; do tar -tzf $f | head -3; done"
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "--entrypoint", "sh", tag, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("the learned image lacks the package or the action: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "jq-") || !strings.Contains(string(out), "actions_checkout") || strings.Contains(string(out), "no-such-repo") {
		t.Errorf("unexpected image content:\n%s", out)
	}
}
