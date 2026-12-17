# Design overview

Why Mayfly is built the way it is, in one read. Each section gives the reasoning and links to the numbered entries of [design-decisions.md](design-decisions.md), which hold the options and consequences in full. Checked against the code on 2026-11-29.

## What it does

Mayfly runs each GitHub Actions job on a fresh worker that lives for exactly that job. GitHub sends a `workflow_job` webhook; Mayfly verifies it, registers a single-use runner, starts it in a container, and removes everything when the job ends. A reaper cleans up whatever a crash leaves behind.

```
GitHub ──webhook──► receiver ──► provisioner ──► worker container (one job, then removed)
   ▲                                 │                 │
   └──── job status ◄──── reaper     │                 └─► cache server, Go, npm and PyPI proxies
                                     └─► Prometheus / Grafana
```

## Why Go

The language was set in the brief ("Go or Python") before the decision log started, so it has no entry of its own. What the code shows is why it fits:

- **The standard library covers the whole job.** The webhook server is `net/http` (005), the GitHub API and the App's JWT authentication are hand-written on `net/http` and `crypto/rsa` (006), and Docker is driven through its Engine API over the Unix socket (008). The only direct dependency in `go.mod` is the Prometheus client (020). Fewer dependencies means less to keep up to date and every request is visible, which matters for a project its owner must explain line by line.
- **One static binary.** The receiver, provisioner and reaper build into one binary (001), shipped in a `distroless/static` image with no shell (015).
- **Concurrency is the workload.** Mayfly waits on many slow things at once: webhooks, GitHub calls, containers that run for minutes. Goroutines and `context` cancellation map directly onto "one worker per job, stop it when the job is cancelled".

Python would have worked for the receiver, but it would have needed a runtime in the image and libraries for HTTP, JWT and Docker.

## Why just-in-time runners

A self-hosted runner can be registered three ways:

| | Long-lived runner | Registration token, `--ephemeral` | JIT config (Mayfly) |
|---|---|---|---|
| Jobs per runner | Many | One | One |
| State between jobs | Kept: files, caches, processes | None | None |
| Credential on the worker | A runner identity that keeps working | A token that can register any runner on the repository for an hour | A config valid for this one runner |
| Steps | Configure once | Get a token, then run `config.sh`, then `run.sh` | One API call, then `run.sh` |

JIT runners give the clean slate the brief asks for ("one job, then destroyed") with the smallest credential: whoever reads a worker's config can only start that runner, once. Mayfly calls `generate-jitconfig` with the App's installation token and passes the result to the container in an environment variable, never on the command line (009). The `classic` runner in the benchmarks is the long-lived option, kept as a reference ([benchmarks.md](benchmarks.md)).

One consequence shapes much of the design: GitHub gives a queued job to **any** idle runner with matching labels, not to the runner created for it. The job state machine follows runners by name rather than by job (`internal/provisioner/state.go`), and fork protection works per repository, not per job (033).

## Why Docker first

- **It runs everywhere Mayfly runs.** Development started on a laptop with a tunnel (002) and moved to one Azure VM created on demand (014); Docker works on both with nothing extra.
- **The runner already ships as an image.** Workers start from GitHub's official runner image (009), extended with pre-installed toolchains (022, 023).
- **Starting a container is fast**, and a warm pool of already-registered runners hides even that (025, 026): the first step starts after about 5s, inside the brief's under-10s target.
- **The backend is swappable.** The provisioner and the reaper talk to a `worker.Backend` interface, not to Docker (`internal/worker/worker.go`).

The cost is weaker isolation than a microVM: a job is root inside a container that shares the host's kernel. Mayfly narrows that instead of removing it: workers get no Docker socket or host path, an egress firewall keeps them away from the host, the private network and the cloud metadata service (016), they run with 7 capabilities and memory and process limits (032), and only private repositories that do not run fork pull requests are served (033). The [threat model](threat-model.md) walks through what is left. A Firecracker backend with snapshot and restore was planned as a stretch goal and dropped as not worth the effort for this project.

## Why this cache design

Speed came in steps, each benchmarked against GitHub-hosted runners on the same host ([benchmarks.md](benchmarks.md)):

| Step | Decision | Effect on the demo workflows |
|---|---|---|
| Pre-installed toolchains in the worker image | 022 | `go-build` from 85s to 49s: no Go download per job |
| Warm pool | 025, 026 | First step from 9-10s to 5s; with the image, 45s and 13s, on par with hosted |
| Local `actions/cache` server | 028 | Cached variants at 13s and 12s, under hosted |
| Go and npm proxies | 030 | No measurable change on the demo's few dependencies |
| PyPI proxy (proxpi), off by default | 044 | A warm proxy installs 9 packages in 19 s against 60-75 s from PyPI; a cold one takes 106-111 s (local test) |
| Rust crate proxy (nginx), off by default | 045 | A warm proxy fetches fd's 129 crates in 1.2 s against 22 s from crates.io (local test) |
| tmpfs for scratch directories | 029 | About 1s, at the timestamps' resolution; off by default (043) |

The cache itself is an existing server (falcondev's `github-actions-cache-server`) rather than one written for Mayfly (028). It speaks the protocol the current `actions/cache` uses, so workflows stay unchanged, and it scopes entries per repository and branch. The price is a binary patch of the runner in the worker image, needed because the runner overwrites the cache URL Mayfly sets; the image build fails if the patch stops applying. A shared cache volume on the workers would have been simpler and faster, but any job could have poisoned it for every other.

The final stack is on par with hosted runners and 16-24% faster on the cached Go build, with identical medians across runs. That falls short of the brief's 30-50% target on the demo's short workflows: each Mayfly job spends about 5s before its first step, and on 13s jobs that fixed cost is most of what remains.

## What was left out, and why

| Left out | Why | Where |
|---|---|---|
| Firecracker microVMs | Not worth the effort for this project; the container is hardened instead | M7, #46-#49 |
| Registry mirror for Docker images | Workers have no Docker daemon, so jobs never pull images | #34 |
| A test of cache isolation between branches | Rests on the cache server's documented scoping, accepted in the threat model | #33 |
| A 24-hour soak test | Too costly in time on the cloud host; the reaper and its tests cover orphans | #42 |
| A per-job fork check | Leaks whenever any runner is idle, since GitHub routes jobs to any matching runner | 033 |
| Separate binaries joined by a message broker | One host is the target, so one binary passes jobs through an in-memory channel | 001 |
| Running on Kubernetes (ARC) | Outside the brief: Mayfly is a focused single-host implementation, not a replacement for ARC | [brief.md](../brief.md) |
| Persistent job state | Kept in memory; after a restart the reaper removes orphaned workers by owner instance | 011, 012 |
| Retrying stuck jobs | Logged, not retried: the reaper is a separate process and cannot put a job back in mayfly's queue. Retrying waits until real runs show how often jobs get stuck | 013 |
| A CPU cap by default | It would slow builds on a 2-vCPU host; available through `MAYFLY_WORKER_CPUS` | 032 |
| A disk limit per worker | Not decided yet; listed as open in the threat model | [threat-model.md](threat-model.md) |
| macOS and Windows runners, multi-tenancy, billing | Outside the brief | [brief.md](../brief.md) |
