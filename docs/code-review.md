# Code review of the whole project (2026-12-24)

This is a review of all of Mayfly at commit `b8b7851` (`dev`): the Go code, the images, the Compose files, Terraform and cloud-init, the CI workflows, the scripts and the docs. No code was changed.

## Short version

**The project is in good shape.** The structure is clear, the security thinking is real, the decisions are written down, and all tests pass, including with Go's race detector on. I found no leaked secret and no way for an outsider to start a job.

The weak spot is **what happens when something outside Mayfly fails for a moment**. Starting a runner, running a job and cleaning up is solid. But a short GitHub outage, a failed download or a firewall script that does not run can each cost more than it should: a job that never starts, a good image deleted, a protection that is silently missing.

Separately, **some real projects pass on GitHub's runners but fail on a Mayfly worker**. You already track these as issues, and they matter more than most of what I found in the code. See [Real projects that fail on a worker](#real-projects-that-fail-on-a-worker).

If you only fix five things from the code review itself, fix these:

| # | Problem | Why it comes first | Size |
|---|---|---|---|
| [1](#1-a-restart-during-an-outage-deletes-good-learned-images) | A restart during an outage deletes good learned images | Proven; contradicts decision 036 | S |
| [2](#2-one-failed-policy-read-loses-the-job) | One failed policy read loses the job | Proven; contradicts decision 033 | S |
| [3](#3-if-the-firewall-script-fails-workers-start-anyway) | If the firewall script fails, workers start anyway | Security, and close to a one-line fix | S |
| [4](#4-the-go-version-is-old-and-no-longer-patched) | The Go version is old and no longer patched | 46 known standard library vulnerabilities in the released binaries | S |
| [5](#5-a-lost-job-is-never-picked-up-again) | A lost job is never picked up again | It turns every other failure into a stuck job | M |

## How to read this

Each finding says how sure I am:

- **Proven**: I wrote a small throwaway test, outside the repository, and saw it happen.
- **From the code**: it follows from reading the code, but I did not run it.
- **To check**: it also depends on how GitHub, Docker or Azure behaves, which I could not try.

Sizes are rough: **S** is a small local change, **M** touches several files or needs a design choice, **L** is a project of its own.

**What I could not test:** Docker was not running on this machine, and I touched neither Azure nor the real GitHub App. Anything about real containers, real image builds or the real VM comes from reading.

---

## Part 1: possible errors

### 1. A restart during an outage deletes good learned images

**Proven. Size S.** [`internal/learn/rebaker.go`](../internal/learn/rebaker.go#L184), `bakeDue` and `removeSuperseded`

The *rebaker* is the loop that builds one Docker image per repository, with the tools its jobs were seen using. It remembers which image each repository uses in a map called `current`. That map lives in memory, so it is empty after a restart.

At startup the rebaker tries to build every image. Before it can even notice that an image already exists, it has to look up versions on go.dev, GitHub and other sites. If one lookup fails, the build fails and the repository is not added to `current`. The cleanup step then runs, sees an image that no repository claims, and deletes it.

So the image was fine, the internet was not, and the image is gone. Jobs run on the slower base image until a retry works (every 10 minutes) and the image has been rebuilt. Decision 036 promises the opposite: "a failed build keeps the previous image".

In my test the first build failed, and the existing image was removed straight away.

**Fix:** never clean up images of a repository whose build has not succeeded yet. This is easy to check, because every tag starts with a hash of the repository name. A nice addition is to use the newest local image of each repository at startup while the check runs, so a restart costs nothing.

### 2. One failed policy read loses the job

**Proven. Size S.** [`internal/provisioner/provisioner.go`](../internal/provisioner/provisioner.go#L264), `register`

Before registering a runner, Mayfly asks GitHub whether the repository is safe to serve (private, no fork pull requests). Refusing when it cannot tell is right; this is called *failing closed*.

The problem is where the check sits: before the retry loop, not inside it. Registering a runner gets five attempts. The policy check gets one. A single 502 from GitHub is enough to drop the job, and nothing brings it back (see finding 5). The answer is cached for one minute only, so most jobs on a quiet repository do this read.

In my test, one temporary error gave one policy read, zero registration attempts, and a job that was no longer tracked. Decision 033 says an outage "delays jobs".

The failure is also counted under `jit_config` in the metrics, so the dashboard points at the wrong call.

**Fix:** move the check inside `retry.Do`. A refusal is not a temporary error, so it would still stop at once. Count read errors under the `policy` stage.

### 3. If the firewall script fails, workers start anyway

**From the code. Size S. Security.** [`infra/terraform/cloud-init.yaml`](../infra/terraform/cloud-init.yaml#L85)

On the VM, a script adds firewall rules that stop workers from reaching the Azure *metadata service*, a special address (169.254.169.254) where any program on the VM can ask for the VM's identity. That identity can read the Key Vault, which holds the GitHub App key and the webhook secret.

`mayfly.service` says it starts `After=` the firewall service. In systemd, `After=` only means "wait for it". It does not mean "only if it worked"; that is `Requires=`. If `iptables` fails for any reason, Mayfly still starts and runs jobs without the protection. Nothing tells you.

**Fix:** add `mayfly-egress.service` to the `Requires=` line. Even better, have `mayfly-deploy` check that the rule exists before it starts Compose. Test one Docker restart afterwards, since `Requires=` also links how the two services stop.

### 4. The Go version is old and no longer patched

**Proven. Size S.** [`go.mod`](../go.mod), [`Dockerfile`](../Dockerfile#L3)

`go.mod` says `go 1.23.0`, and CI and the release workflow install exactly that version. The Docker image uses `golang:1.23-bookworm`. The Go 1.23 line no longer gets security fixes.

I ran `govulncheck`, Go's official scanner, which only counts vulnerabilities in functions the program can really reach:

| Built with | Used for | Vulnerabilities reached |
|---|---|---|
| Go 1.23.0 | release archives, CI | 46 |
| Go 1.23.12 (the version I assumed for the image tag) | the Docker image | 41 |
| Go 1.26.12 | comparison | 0 |

They are in the standard library, mostly `net/http` and the TLS and certificate code, which Mayfly uses for every webhook and every GitHub call. The number does not mean there are 46 ways in: many need unusual conditions. It does mean that a scanner run on the image will look bad, and that the fix is cheap.

**Fix:** move to a supported Go version in both places, and run `govulncheck` in CI so this does not come back quietly.

### 5. A lost job is never picked up again

**From the code, and GitHub's docs. Size M.** Decision 013

When Mayfly gives up on a job, the job stays "queued" on GitHub until a person notices. This happens when:

- the five attempts run out, after about 15 seconds of waiting at most;
- GitHub asks for a wait longer than 30 seconds because of a rate limit;
- the queue is full, and Mayfly answers 503;
- Mayfly restarts while jobs are waiting, or is down when the webhook arrives.

The [code comment](../internal/receiver/server.go#L123) and [architecture.md](architecture.md) both suggest that GitHub sends the webhook again after a 503. It does not: [GitHub's documentation](https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries) says failed deliveries are not redelivered automatically. Someone has to click a button or call the API.

Decision 013 chose on purpose to only log stuck jobs, and that was fine for a first version. I would revisit it now, because it is what turns small problems into visible ones.

**Fix:** a small *reconciliation loop*. At startup and every few minutes, Mayfly lists the queued jobs on GitHub and passes each one to `Enqueue`. Most of it exists already: the reaper has the code that lists queued jobs, and `Enqueue` ignores a job it already knows. The alternative is to ask GitHub to redeliver failed webhooks, but that misses jobs lost after the webhook was accepted. This is a design decision, so it belongs in the decision log.

### 6. Two goroutines share the installation ID without the lock

**Proven, by the race detector. Size S.** [`internal/provisioner/pool.go`](../internal/provisioner/pool.go#L353), `setInstallations`, `runWarm`, `retire`

A *data race* is when one goroutine writes a value while another reads it without coordination. Here the pool loop writes `installationID` under the lock, but `runWarm` (lines 515 and 534) and `retire` (line 424) read it without the lock.

It needs two pooled repositories, one of which the App cannot find (a typo is enough). It is mild today, because the same number is written again each time. But Go gives no guarantee about programs with races, and the normal tests did not catch it because no test has that setup.

**Fix:** pass the ID to `runWarm` as a value read under the lock, as `checkPolicies` already does. Also run CI with `-race`.

### 7. One typo in the pool settings makes the pool expensive and noisy

**From the code. Size S.** [`internal/provisioner/pool.go`](../internal/provisioner/pool.go#L334), `resolveMissing`

With the same typo, Mayfly lists every repository of every installation again at each wake-up: every job event and every 30 seconds. Each time it logs an error. The pool loop also makes its GitHub calls one after another, so slow calls delay the refill of repositories that are fine.

**Fix:** wait longer between lookups for a repository that is still missing, and log it once until its state changes.

### 8. One broken installation blinds the reaper for all repositories

**To check. Size S.** [`internal/github/list.go`](../internal/github/list.go#L70), `Repos`

`Repos()` walks through every installation of the GitHub App and stops at the first error. If one account suspends the App, getting its token should fail. The whole listing then fails, so the reaper skips stale registrations and stuck jobs for everyone.

I did not check GitHub's exact answer for a suspended installation. With a single account this cannot affect you today.

**Fix:** log the failing installation, skip it and return the others. The caller must know the list is partial, so it does not treat missing repositories as gone.

### 9. Some stuck jobs are not reported

**To check. Size S.** [`internal/github/list.go`](../internal/github/list.go#L139), `QueuedJobs`

The reaper looks for stuck jobs only in workflow *runs* whose status is `queued`. A run with two jobs, one running and one waiting, should have the status `in_progress`, so its waiting job is never looked at. That is a common shape: a build, then tests in parallel.

**Fix:** list the `in_progress` runs too. It costs more API calls, so it is worth doing together with finding 5, which needs the same list.

### 10. The reaper trusts a single "offline" answer

**From the code. Size S.** [`internal/reaper/reason.go`](../internal/reaper/reason.go#L48)

When GitHub says a runner is offline, the reaper removes its container in the same sweep. Everywhere else it is more careful: two missed probes before it declares Mayfly gone, ten minutes before it deletes a registration. Here a short network cut between the runner and GitHub can kill a job that would have recovered.

There is a smaller case too. When a job ends, Mayfly keeps the container for up to 30 seconds to read what was installed. If the reaper passes at that moment, it finds the registration gone, removes the container and counts an orphan that was not one.

**Fix:** require the same answer in two sweeps in a row before removing.

### 11. Two conflicting packages block a repository's image for good

**From the code. Size M.** [`internal/learn/dockerfile.go`](../internal/learn/dockerfile.go#L117), `renderPackages`

All the apt packages learned for a repository go into one `apt-get install`. If two jobs installed packages that cannot live together, the command fails and so does the whole image. Learned packages never expire, on purpose: nothing tells Mayfly when one is used. So the conflict stays. The rebaker tries again every 10 minutes, forever, and nothing new can be learned for that repository. A warning in the logs is the only sign.

**Fix:** if the group fails, install the packages one by one and skip those that fail. Wait longer after each failed build, and count failures in a metric.

### 12. A learned image build can hang forever

**From the code. Size S.** [`internal/worker/docker/build.go`](../internal/worker/docker/build.go#L38)

The build has no time limit, and neither do the `curl` commands inside it. Builds run one at a time, so one stalled download stops learning for every repository until Mayfly restarts.

**Fix:** a timeout around `BuildImage`, and `--max-time` with `--retry` on each `curl`.

### 13. Learned image builds run outside the worker firewall

**From the code. Size S. Security.** [`internal/worker/docker/build.go`](../internal/worker/docker/build.go#L44)

The firewall rules of finding 3 apply to the `mayfly-workers` network. Image builds do not name a network, so they run on Docker's default one, where the rules do not apply. These builds run code from outside as root: apt install scripts and Python's `setup.sh`, which is downloaded without a checksum.

The sources are trustworthy ones, so the risk is low. But this is the one place where downloaded code runs with fewer limits than a job has. Builds also have no memory or CPU limit, so a big one can slow down the running jobs.

**Fix:** pass `networkmode=mayfly-workers` and a memory limit to the build request. Check first that everything the build downloads is reachable from that network.

### 14. The worker timeout is not the one you set

**Proven for the startup failure, from the code for the rest. Size S.** [`cmd/mayfly/main.go`](../cmd/mayfly/main.go#L119), [`internal/config/provisioner.go`](../internal/config/provisioner.go#L145)

There are two surprises with `MAYFLY_WORKER_TIMEOUT`:

- Every worker gets the timeout **plus** the pool idle time, even with no pool. "6h" is really 6h30.
- Setting only `MAYFLY_WORKER_TIMEOUT=20m` stops Mayfly from starting. The error is about `MAYFLY_POOL_IDLE_TIMEOUT` (30 minutes by default), which you never set and which does nothing without a pool.

**Fix:** use the idle time only when a pool is configured, and add it only for warm runners. The reaper computes its own maximum age from the same two settings ([`internal/config/reaper.go`](../internal/config/reaper.go#L64)), so change both together.

### 15. A job asking for a label you do not have blocks a slot

**From the code; known in decision 007. Size S.** [`internal/workflow/job.go`](../internal/workflow/job.go#L41)

A job with `runs-on: [mayfly, gpu]` passes the filter, because it contains `mayfly`. Mayfly starts a runner without `gpu`, and GitHub never gives it that job. The runner waits until its timeout, holding one of the `MAYFLY_WORKERS` slots (2 by default). Two such jobs can stop all cold starts for hours, unless other jobs come and use those runners.

**Fix:** also require that every label of the job is one the runners have. Decision 007 already describes this. It is a stricter check, so mention it in the release notes.

### 16. A cancelled job can leave an idle runner behind

**Proven at the state machine level. Size M.** [`internal/provisioner/state.go`](../internal/provisioner/state.go)

GitHub gives jobs to any runner with the right labels, not to the one started for that job. Say runner A takes job B, and job A is then cancelled. Runner B now has nothing to do, but Mayfly no longer links it to a waiting job, so it does not stop it. It idles until the timeout or until another job arrives.

[state-machine.md](state-machine.md) calls this harmless. For correctness it is, but it holds a slot for hours.

**Fix:** when a job is cancelled before it started, stop a runner that is idle, not only the one with the matching ID. The warm pool already knows how to retire an idle runner safely, so the logic can be shared.

### 17. A registry hiccup drops the job

**Proven. Size S.** [`internal/worker/docker/engine.go`](../internal/worker/docker/engine.go#L123), `pullImage`

Every other Docker call marks a lost connection as "try again". `pullImage` does not, and an error reported in the middle of the download is not retried either. This matters only when the worker image is not on the host yet, so mostly right after an install or an upgrade.

**Fix:** wrap the connection error like the other calls, and retry stream errors unless they say the image does not exist or access is denied.

### 18. An image deleted by hand is not rebuilt

**From the code. Size S.** [`internal/worker/docker/images.go`](../internal/worker/docker/images.go#L50)

If you run `docker image prune -a`, the backend notices and falls back to the base image. But the rebaker keeps its own `current` map and still believes the image is in use. Nothing is rebuilt until the next new tool or a restart.

**Fix:** let one side own this information. The backend could tell the rebaker that an image is missing.

### Smaller ones

- **Revoked tokens are reused.** When GitHub answers 401, the cached installation token is kept until it expires, up to about an hour. Drop it and try once more. ([`client.go`](../internal/github/client.go#L74))
- **Some rate limits are not recognised.** A 403 for a "secondary" rate limit without the usual headers counts as a permanent error. ([`client.go`](../internal/github/client.go#L130))
- **`jobs waiting` can briefly show -1.** The counter goes up after the job is queued, so a fast worker can take it down first. Swap the two steps. ([`provisioner.go`](../internal/provisioner/provisioner.go#L119))
- **The list of changed files has no size limit.** A job that creates millions of files makes Mayfly read a huge answer, and its container has no memory limit. ([`engine.go`](../internal/worker/docker/engine.go#L207))
- **`learned.json` is saved without `fsync`.** A power cut at the wrong time could leave an empty file. Only learned data is at risk. ([`store.go`](../internal/learn/store.go#L480))
- **A stopped burst can leave runs behind.** In the bench, when a run fails hard, the rest of its burst is neither cancelled nor recorded. No command uses bursts today. ([`harness.go`](../internal/bench/harness.go#L127))

---

## Part 2: possible refactors

None of these change what Mayfly does. They are sorted by how much they help.

### A. Delete the dead code first

**Size S.** It is the easiest win, and there is less to explain afterwards.

- All of [`internal/github/repo.go`](../internal/github/repo.go) (157 lines) and its tests: releases, workflow files, runner lists. Only the old benchmark web page used it, and that page was removed in #261. Since it is under `internal/`, no other repository can import it.
- In [`internal/bench/harness.go`](../internal/bench/harness.go#L67), the options `Burst`, `HostTagged`, `OnStart` and `Observe` are never set by the `bench` command. Decide on #272 first, because bursts may come back.
- `containerExists` in [`engine.go`](../internal/worker/docker/engine.go#L240) and `MemoryDeduper.len` in [`dedupe.go`](../internal/receiver/dedupe.go#L66) are not used outside tests.

### B. Split the warm pool

**Size L.** [`internal/provisioner/pool.go`](../internal/provisioner/pool.go) (605 lines)

This is the hardest file to explain. It mixes three jobs: counting runners, calling GitHub and running the loop. The race of finding 6 is a direct result, since it is hard to see what the lock protects.

I would pull the counting out into a small type that never calls GitHub and has no lock of its own. It would answer questions like "how many runners are missing?" and "which runner takes this job?". The three maps `idle`, `retiring` and `busy` could become one state per runner, so a runner cannot be in two of them. The rest of the file would hold the lock and make the calls.

It also prepares #215 (pool sized from demand), which will change exactly this part. The trade-off is that you touch code that works, so do it just before #215, not for its own sake.

### C. One function instead of three in the learned store

**Size M.** [`internal/learn/store.go`](../internal/learn/store.go#L284) (501 lines)

`Add`, `AddPackages` and `AddActions` are the same function with different types. One generic function can replace them, as `upsert` already does a level below. Splitting the file in two (the lists, and the saving) would help too. One job can also save the file up to five times; one save at the end is enough.

### D. One place for repository names

**Size S.** "Make a repository name comparable" is written in five places: `repoKey` in the provisioner, another `repoKey` in `learn`, `strings.ToLower` in the Docker backend, `parseRepos` in the config and `repoPattern` in the GitHub client. They agree today. A tiny package with one `Parse` and one `Key` makes sure they stay that way.

### E. A shorter configuration loader

**Size M.** [`internal/config/provisioner.go`](../internal/config/provisioner.go)

The file repeats the same "parse, check, return" block about 25 times and stops at the first mistake. A small helper that collects errors would shorten it and tell the user everything that is wrong at once. The alternative is a configuration library, but that is a new dependency for little gain.

### F. Tidy the Docker package

**Size M.** [`internal/worker/docker`](../internal/worker/docker)

- `start` returns four values. A small `running` struct would read better.
- `containerSpec` sets an image, then `start` replaces it. Pass the right one in.
- The user ID 1001 is defined three times, under two naming styles (`runnerUID` and `runnerGID` in `tmpfs.go`, `runnerID` in `write.go`).
- Building an image and writing files each create their HTTP request by hand, beside the shared `send`. One helper for "send this tar archive" would do.
- `createNetwork` tests for status 409 itself although `isConflict` exists.
- Pulling and building read the same kind of progress stream in two different ways.

### G. Small repetitions

**Size S each.**

- Parsing "checksum, then file name" lines is written once per tool in `internal/learn/source`, and so is the table of CPU architecture names.
- Docker errors are logged by the backend and then again by the provisioner, so one failure looks like two.
- `scripts/dev.sh` and `scripts/compose-dev.sh` share the code that waits for the tunnel.

---

## Part 3: possible improvements

### Catch problems earlier (CI)

- **Add `go test -race`.** It is the check that finds problems like finding 6. It needs a test for that case too.
- **Add `govulncheck`** (finding 4).
- **Check the rest of the repository.** Nothing in CI looks at the shell scripts (`shellcheck`) or at Terraform (`terraform fmt -check` and `terraform validate`), and both run on the real VM.
- **Pin GitHub Actions to a commit.** `actions/checkout@v4` can change under you. It matters most in the release workflow, which can publish images. Dependabot can keep the pins fresh.
- **Fix the release dry run.** It starts only for changes in `cmd/`, the Dockerfile and a few others. A change in `internal/` or `go.mod` can break the release build without the dry run noticing. ([`release.yml`](../.github/workflows/release.yml#L13))

### Know when something is wrong

- **Alerts.** The metrics are good, but nobody is told. Four rules cover most of it: a stuck job appeared, provisioning failures are rising, the reaper has not swept for a while, a target is down.
- **Metrics for learned images.** Builds that worked, builds that failed, and time taken. Findings 1, 11 and 12 are all invisible on the dashboard today.
- **A counter for dropped jobs:** queue full, and dropped at shutdown.

### Make restarts gentler

Stopping Mayfly kills the running jobs. That is a known choice, but it makes every upgrade cost something. An optional *drain* mode would stop taking new jobs, wait for the running ones up to a limit, and then exit. Together with finding 5, an upgrade would lose nothing.

### Terraform

- **Expose the missing settings.** Worker memory, CPU and process limits, the worker timeout, the queue size and all the learned-image settings exist in Mayfly but cannot be set from Terraform.
- **The default VM is too small for the default worker.** `Standard_B2ats_v2` has 1 GB of memory, while one worker may use 2 GB. Issue #214 covers the startup check; a warning on the `vm_size` variable would already help.
- **Fail loudly on old versions.** `mayfly_version` is `1.1.0` by default and `cargo_proxy_enabled` needs 1.2.0. Turn on the second without changing the first and nothing happens. A Terraform `precondition` can refuse that.

I also measured the size of the cloud-init file, since Azure refuses more than 64 KB. With placeholder values it comes to about 38 KB, so there is room, but keep an eye on it when adding files.

### Watch the GitHub API budget if you grow

At each sweep, every minute, the reaper makes about two calls per repository, plus one per queued run and one per worker. GitHub allows an App at least 5,000 calls per hour per installation. By my estimate the reaper alone gets there at around 40 repositories. With one repository it is nothing, so this only needs a line in the docs for now.

### Tests

Coverage is high where it matters: over 90% in the provisioner, reaper, receiver, learning and config packages. The gaps are:

| Package | Coverage |
|---|---|
| `cmd/reaper`, `cmd/setwebhook` | 0% |
| `cmd/mayfly` | 22% |
| `cmd/bench` | 55% |
| `internal/ops` | 67% |
| `internal/learn/tool` | 69% |

What I miss most is one end-to-end test: a signed webhook goes in, a fake GitHub and a fake Docker answer, and the container is created and removed. The tests here are mostly about one package at a time, while several findings above sit *between* packages.

---

## Part 4: docs that no longer match the code

| Where | It says | The code does |
|---|---|---|
| [`terraform.tfvars.example`](../infra/terraform/terraform.tfvars.example) | tmpfs is on by default at 1500m | It is off by default (the later update of decision 043) |
| [architecture.md](architecture.md), two places | GitHub redelivers after a 503 | It does not (finding 5) |
| [metrics.md](metrics.md), `mayfly_provision_failures_total` | Stages are `jit_config` and `worker` | There is also `policy` |
| [local-dev.md](local-dev.md), `MAYFLY_WORKER_TIMEOUT` | Maximum worker lifetime | The pool idle time is added to it |
| [local-dev.md](local-dev.md), `MAYFLY_WORKER_MAX_AGE` | Default is the worker timeout + 15m | The pool idle time is added here too |
| Comment on `checkPolicies` in `pool.go` | Fails closed on a read error | Keeps the previous answer |

---

## What is already good

This is worth keeping, and worth saying in an interview:

- **Data from jobs is never trusted.** Everything a job reports is checked strictly before it can reach a Dockerfile. That is the riskiest idea in the project, and it is handled with care.
- **Secrets stay out of logs.** Types that hold credentials hide them when printed, and webhook signatures are compared in constant time.
- **Retries are thought through.** Each attempt uses a new runner name, because a lost answer may hide a registration that worked.
- **Order matters, and the code knows it.** An idle runner is deregistered before it is stopped, so GitHub cannot give it a job in between.
- **The reaper is a separate process,** so it can clean up after Mayfly crashes.
- **Very few dependencies,** and a decision log that explains the choices, including the ones that were reversed.

## Real projects that fail on a worker

I did not find these myself, and I have not reproduced them. They are open issues in M9, from the MayflyBench run of 2026-12-18 on 1.2.0-rc.4, on a local host with all the package proxies on. I added them on 2026-12-30, because a review that leaves them out gives the wrong priorities.

| Issue | Project | On a worker | On GitHub's runners | Cause |
|---|---|---|---|---|
| [#285](https://github.com/TeddyBertrand/Mayfly/issues/285) | Codex (lint) | Failed 3 of 3 | Passed 5 of 5 | OpenSSL is not found; many 30-second network timeouts too |
| [#286](https://github.com/TeddyBertrand/Mayfly/issues/286) | Flask | Failed 2 of 2 | Passed 5 of 5 | The PyPI proxy address does not match the lockfile |
| [#287](https://github.com/TeddyBertrand/Mayfly/issues/287) | Vite | Failed 3 of 3 | Passed 4 of 5 | Unknown: the test server is not listening |
| [#288](https://github.com/TeddyBertrand/Mayfly/issues/288) | TypeScript | Failed 2 of 2 | Passed 5 of 5 | Unknown: perhaps out of memory; one run hung |
| [#289](https://github.com/TeddyBertrand/Mayfly/issues/289) | Black | 1.75 times slower | The reference | Unknown, and based on one counted run |

What the code says about them:

- **#285:** the [worker image](../images/worker/Dockerfile#L51) installs `pkg-config` but not `libssl-dev`, the package with the OpenSSL headers. That fits the error, but adding it has not been tried. The timeouts are a separate question.
- **#286:** Mayfly sets [`UV_DEFAULT_INDEX`](../internal/proxy/pypi.go#L12) to the proxy. `uv --locked` then sees a different address from the one written in `uv.lock`, and refuses to continue. The proxy is off by default, so only hosts that turn it on are affected. How to redirect uv without this is a design decision.
- **#287 and #288:** both need a new run with the container logs kept. The logs of the first run are gone or could not be matched to a job.
- **#289:** needs more runs before anyone calls it a problem. The host was a laptop under WSL2, which may explain part of it.

This also shows a gap in the tests: nothing checks that the worker image can run a project like these. A short list of real projects, run on each release candidate, would catch it before a release.

## Already on your list

I noticed these too, but you track them already: the memory check at startup (#214), pool size from demand (#215), the Go build cache (#216), the final benchmark (#220), tmpfs sizing (#258) and bursts (#272). The threat model also accepts that workers have no disk limit.

## The order I would follow

1. **Projects that fail, clearest causes first:** #286 (after a design decision) and #285.
2. **The small reliability fixes:** findings 1, 2, 3, 4 and 17, plus the race of finding 6, with `-race` and `govulncheck` in CI. Every change is small. They would ship in 1.2.0, because `dev` already holds new features (Rust and uv learning, the crate proxy).
3. **The failures without a known cause:** a new run with the logs kept, for #288 and #287, and more runs of Black for #289. I would do this before 1.2.0 too, at least to know the causes.
4. **Clean up:** delete the dead code and correct the docs of part 4.
5. **Stop losing jobs:** the reconciliation loop (5), with 9, 10, 15 and 16, which touch the same ideas. Start with a design decision.
6. **Make learning sturdier:** 11, 12, 13 and 18, with the learned-image metrics.
7. **Refactor when you need to:** the warm pool just before #215, the rest when you are in those files anyway.

## How to explain this to someone else

Mayfly starts, runs and cleans up runners reliably; what is left is of two kinds. Some real projects still need something the worker does not give them, and the only way to find those is to run them. The code review itself mostly found gaps in how Mayfly recovers when GitHub, a download site or the host fails for a moment. The common cause is that some state lives only in memory and some steps get only one try, so a short outage can become a lost job or a deleted image. The answer is not more retries everywhere, but reconciliation: regularly comparing what should be true with what is true, and fixing the difference. Kubernetes controllers work on the same idea, and Mayfly's reaper already does it for cleaning up.
