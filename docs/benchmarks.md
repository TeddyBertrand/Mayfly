# Benchmarks

How Mayfly is compared with other runners: what is measured, how, and how much the numbers can be trusted. The harness is [`cmd/bench`](../cmd/bench/main.go), with its logic in [`internal/bench`](../internal/bench/). The workloads are the demo repo's `go-build` and `npm-test` ([demo-repo.md](demo-repo.md)).

## Runner types

Each demo workflow takes a `runs_on` input with the runner labels as JSON, so the same job runs on any runner type. `bench` fills it from the catalog [`bench/runners.json`](../bench/runners.json), which starts with three types:

| Runner type | Labels | What it is |
|---|---|---|
| `hosted` | `ubuntu-24.04` | GitHub-hosted runner: a fresh VM per job, 2 vCPU and 7 GB for a private repo |
| `mayfly` | `[self-hosted, mayfly]` | A Mayfly worker: a fresh container per job, started from a JIT config |
| `classic` | `[self-hosted, classic]` | A stock self-hosted runner: one long-lived container, registered once, taking job after job |

`classic` is how most teams self-host before building anything like Mayfly. It runs the same `actions-runner` image on the same host and the same `mayfly-workers` network as Mayfly's workers, so only the lifecycle differs:

```
              isolation per job   startup cost         state between jobs
hosted        fresh VM            GitHub's queue       none
classic       none                ~0 (already up)      everything persists (_work, tool cache)
mayfly        fresh container     container boot       none
```

`classic` keeps `_work/_tool` in its volume, so after the first job `setup-go` and `setup-node` find their toolchain already there. That is not a flaw in the comparison: it is the speed a shared, persistent runner buys, at the cost of one job seeing what the previous one left behind. Mayfly gives that up for a clean environment per job, and M4 sets out to win the speed back without sharing state.

Start and stop it with `make classic-up` and `make classic-down` ([makefile.md](makefile.md#bench-targets)). It is named `classic-runner`, outside Mayfly's `mayfly-` prefix, so the reaper never touches it.

## What is measured

Every number comes from the jobs API (`GET /repos/{repo}/actions/runs/{id}/jobs`): GitHub's clock, the same for every runner type, independent of the host clock (as for the metrics, decision 020).

| Metric | From | To | What it shows |
|---|---|---|---|
| queue | job `created_at` | job `started_at` | How long until a runner picked the job up |
| first step | job `created_at` | `started_at` of the first step after "Set up job" | When the workflow's own work begins: the brief's "first step under 10 s" target |
| total | job `created_at` | job `completed_at` | What a developer waits for |

```
created_at ──queue──► started_at ── "Set up job" ──► first step ──── steps ────► completed_at
    │                                                     │                           │
    └───────────────── first step ───────────────────────┘                           │
    └──────────────────────────────────────── total ─────────────────────────────────┘
```

GitHub's timestamps have **1-second resolution**, so every value is in whole seconds and ±1 s is noise. That matters most for short jobs: on a 17 s `npm-test`, one second is 6%.

The time between the dispatch call and the job's `created_at` (one or two seconds of GitHub-internal work) is the same for every runner type and is not counted.

## How a benchmark runs

`bench run` dispatches each run with `return_run_details`, which makes GitHub return the new run's ID, so no search by name or time is needed. It then polls the run every 5 s until it completes, reads its one job, computes the three durations and appends a CSV row.

- **Sequential.** One job at a time. Mayfly and `classic` share the host, and parallel jobs would compete for its CPUs, so a run is only dispatched once the previous one has completed.
- **Round-robin.** The order is: for each iteration, for each workflow, every runner type in turn (`hosted`, `mayfly`, `classic`, `hosted`...). A slow period on GitHub's side then spreads over all runner types instead of landing on one.
- **Warm-up.** The first 2 iterations of every cell (one workflow on one runner type) are recorded with `warmup=true` and left out of the summary. They pay one-off costs: the first image pull, the first toolchain download on `classic`, cold DNS and disk caches.
- **Run count.** 10 measured iterations per cell by default, so 72 runs for the default 2 workflows, 3 runner types and 2 + 10 iterations: about 45 minutes.
- **Failures.** A run that does not succeed is recorded with its conclusion and no timings, counted in the summary's `failed` column and left out of the statistics.
- **Timeouts.** A run still not completed after 10 minutes is recorded as `timed_out` (a failure) and cancelled, and the benchmark goes on. GitHub occasionally accepts a dispatch and never creates the job: the run stays `queued`, with no jobs and an unevaluated `run-name`. Nothing reaches Mayfly then, and GitHub refuses to cancel such a run (`409`); it expires on its own. Two timeouts in a row stop the benchmark, since that points to a broken setup (Mayfly down, dead tunnel) rather than a glitch. A GitHub error on dispatch also stops it. Either way the CSV keeps every row written so far.
- **Foreign jobs.** GitHub gives a job to any idle runner with matching labels, so a second Mayfly instance on the same repo (a forgotten local stack, say) can take jobs meant for the host under test. With `-host-tag`, a `mayfly` job whose runner name does not start with `mayfly-<tag>-` is recorded as `foreign` (a failure), and two in a row stop the benchmark (decision 031). The host sets its tag with `MAYFLY_HOST_TAG`; Terraform uses `azure`.
- **Settling.** The runs and jobs endpoints are updated separately: a run can read `completed` while its job still reads `in_progress` for a few seconds. The harness waits until both agree before measuring.

## How the summary is computed

For each cell, over the measured runs that succeeded:

- **Median.** The middle value after sorting; for an even count, the mean of the two middle values (so it can end in .5 s). The median is the headline number because CI timings have a long tail: one slow image pull or GitHub hiccup moves a mean, not a median.
- **p90.** Nearest-rank: the ⌈0.9·n⌉-th sorted value, always a value that was really measured. With n = 10 it is the 9th fastest run: "9 runs out of 10 were at most this".
- **Min and max**, for the spread.

## Repeatability

The claim: **re-running the benchmark gives a median total time within ±10% per cell**. ±10% is tight enough to back up the 30-50% speed-up the brief aims for, and loose enough for the noise of shared hosted runners.

`bench compare a.csv b.csv` checks it: for every cell it computes |median_b − median_a| / median_a and fails (exit status 2) if any cell is above `-tolerance` (default 0.10), or is missing or has no successful runs on one side.

### Check of 2026-11-16 (local)

Mayfly at commit `01303f9` on the owner's machine (WSL2, Docker Desktop, 20 CPUs), `classic` and the Mayfly workers on the same Docker engine, hosted runners from GitHub. Two full runs one after the other with the defaults: [a](../bench/results/2026-11-16-local-a.md) ([CSV](../bench/results/2026-11-16-local-a.csv)) and [b](../bench/results/2026-11-16-local-b.md) ([CSV](../bench/results/2026-11-16-local-b.csv)).

Median total time per cell, with the change between the two runs (`bench compare`, exit status 0):

| workflow | runner | median total A | median total B | change | within ±10% |
|---|---|---|---|---|---|
| go-build | hosted | 52s | 49s | 5.8% | yes |
| go-build | mayfly | 55.5s | 57s | 2.7% | yes |
| go-build | classic | 14s | 14s | 0.0% | yes |
| npm-test | hosted | 18s | 16.5s | 8.3% | yes |
| npm-test | mayfly | 33s | 34s | 3.0% | yes |
| npm-test | classic | 14s | 13.5s | 3.6% | yes |

All six cells are within ±10%, so the claim holds on this check. The worst cell, `npm-test` on `hosted`, moved 8.3%: that is 1.5 s on a 16-18 s job, close to the 1 s timestamp resolution. Margins are thin on the short workflow, so the tolerance should not be tightened.

Five runs ended `timed_out` with no job and no runner (one of them a warm-up run): GitHub accepted the dispatch and never created the job, as described under Timeouts. They hit all three runner types, so Mayfly is not the cause. They are in the CSVs and counted in `failed`, and the medians come from the remaining runs (9 or 10 per cell).

`mayfly` on `go-build` in run B has a 108 s outlier (the median stays 57 s), which is why the median, not the mean, is the headline number.

These local numbers check the harness, not Mayfly: the baseline on the 2 vCPU Azure host is below.

## Baseline of 2026-11-25 (Azure, unoptimized Mayfly)

The starting point every M4 and M5 optimization is measured against.

| | |
|---|---|
| Host | Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, one Docker host (`MAYFLY_WORKERS=1`) |
| Mayfly | image `0.2.6`, no optimization: fresh worker per job, nothing cached, `setup-go` and `setup-node` download their toolchain every run |
| Harness | commit `436bba6`, `hosted,mayfly`, 2 warm-up + 10 measured iterations per cell |
| Runs | two full runs one after the other: [a](../bench/results/2026-11-25-azure-a.md) ([CSV](../bench/results/2026-11-25-azure-a.csv)) and [b](../bench/results/2026-11-25-azure-b.md) ([CSV](../bench/results/2026-11-25-azure-b.csv)); 0 failed jobs out of 96 |

Median total time (queue + boot + steps), run A and run B:

| workflow | runner | A | B | change |
|---|---|---|---|---|
| go-build | hosted | 46.5s | 47s | 1.1% |
| go-build | mayfly | 85s | 85.5s | 0.6% |
| npm-test | hosted | 11s | 13s | 18.2% |
| npm-test | mayfly | 31s | 32s | 3.2% |

First step starts after (median, A / B): hosted 5-5.5s, mayfly 9.5-10s. Queue time: hosted 3s, mayfly 7s.

Mayfly is about 1.8x slower than hosted on `go-build` and about 2.8x on `npm-test`. That is the gap M4 and M5 have to close.

### Repeatability

`bench compare` exits with status 2: three cells are within ±10% (0.6% to 3.2%), but hosted `npm-test` moved 18.2%. That is 2 s on an 11-13 s job, so it is close to the 1 s timestamp resolution, and it is on the hosted side, which Mayfly does not control (its own `npm-test` cell moved 3.2%). The Mayfly cells, the ones the baseline is for, repeat well: `go-build` ran between 84 s and 90 s over 20 measured jobs. The claim therefore holds for Mayfly and fails for one noisy hosted cell. The tolerance stays at 10%.

### CPU credits: no throttling

B-series VMs earn CPU credits while idle and spend them under load; an empty balance throttles the VM to its baseline share of CPU and would make a long benchmark look slow for the wrong reason. Azure Monitor shows the balance over the two runs (07:35 to 09:20 UTC):

| metric | value |
|---|---|
| CPU Credits Remaining | 60.8 at the start, 67.3 at the end, rising |
| Average CPU | 24-31% |

The balance never dropped, so the VM was not throttled and the numbers measure Mayfly, not the VM size.

### Why `go-build` is slower on Mayfly

Step durations of one job per runner type (run A), in seconds:

| step | hosted | mayfly |
|---|---|---|
| `actions/setup-go` | 7 | 34 |
| `go build` | 16 | 23 |
| `go vet` | 4 | 7 |
| `go test` | 4 | 6 |
| everything else | 9 | 5 |

Two causes, both visible here:

1. **Toolchain download.** A hosted runner ships Go and Node in its tool cache, so `setup-go` takes 7 s and `setup-node` under 1 s. A fresh Mayfly worker has an empty cache and downloads the toolchain each time: 34 s for Go, 15 s for Node. This is about 27 s of the 38 s `go-build` gap and about 15 s of the 20 s `npm-test` gap. It is the price of a clean environment per job, and it is what the pre-baked worker image (M4) targets.
2. **Slower CPU.** The same compile steps take about 1.5x longer (`go build` 16 s against 23 s). The host has 2 shared vCPUs and the worker shares them with the reaper, Prometheus and Grafana. Locally, on 20 cores, `go-build` on Mayfly took 55 s against 50 s hosted.

Boot adds about 4 s (queue 7 s against 3 s, first step 10 s against 5.5 s): the container start and the runner registering.

This breakdown comes from one job per runner type in run A, so it shows where the time goes, not an exact split.

## Pre-baked worker image of 2026-11-25 (Azure)

The first M4 step, measured alone (decisions 022 to 024): the same workloads on the same host with the worker image of release 0.3.6, which has Go 1.27.4 and Node 24.22.3 in its tool cache.

| | |
|---|---|
| Host | the baseline's: Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, `MAYFLY_WORKERS=1` |
| Mayfly | image `0.3.6` with `ghcr.io/teddybertrand/mayfly-worker:0.3.6`; the baseline ran `0.2.6` with the stock runner. Releases 0.3.0 and 0.3.5 changed no behaviour, so the image is the only change that matters here |
| Harness | commit `182327c`, `hosted,mayfly`, 2 warm-up + 10 measured iterations per cell, same as the baseline |
| Runs | two full runs one after the other: [a](../bench/results/2026-11-25-azure-image-a.md) ([CSV](../bench/results/2026-11-25-azure-image-a.csv)) and [b](../bench/results/2026-11-25-azure-image-b.md) ([CSV](../bench/results/2026-11-25-azure-image-b.csv)); 0 failed jobs out of 96 |

Median total time of Mayfly, baseline against the image (run A / run B):

| workflow | baseline | with the image | change |
|---|---|---|---|
| go-build | 85s / 85.5s | 49s / 49s | -42% / -43% |
| npm-test | 31s / 32s | 17.5s / 17s | -44% / -47% |

Against GitHub-hosted runners in the same runs, `go-build` on Mayfly is now about on par (49s against 47s and 48s, from 1.8x slower), and `npm-test` about 1.3x slower (17.5s and 17s against 13s, from 2.8x).

**Startup did not move.** Queue time is 6-7s and the first step starts at 9-10s, as in the baseline. The image removes the toolchain download from the steps, but a container starts as fast as before. The brief's under-10s first step is the warm pool's target, not this image's.

**One step explains the gain.** In a smoke job on this host `setup-go` took 1s, against 34s in the baseline; `setup-node` was 0s in a local run, against 15s. The compile, vet and test steps are unchanged.

### Repeatability

`bench compare` between a and b exits with status 0: all four cells are within ±10%. The Mayfly cells moved 0.0% (`go-build`) and 2.9% (`npm-test`), and `go-build` ran between 48s and 50s over 20 measured jobs.

### CPU credits: no throttling

Azure Monitor over the two runs (13:30 to 14:46 UTC): CPU Credits Remaining rose from 60.5 to 66.4, and average CPU stayed at 24-31%. The VM was not throttled.

### What it costs

| | stock runner | worker image |
|---|---|---|
| Image size on disk | 2.18 GB | 2.83 GB (+645 MB, +30%) |
| First pull on the host | | about 1 minute (the first job queued 68s against the usual 7s) |

The pull happens once per host, and the warm-up iterations of a benchmark never include it because it is paid by the first job. Every release also rebuilds and pushes the image (decision 023).

### What this does not show

Only Go and Node are baked in, and the workloads only use those two, so Rust, C and C++ jobs are not measured and are not faster yet. The remaining `npm-test` gap against hosted (about 4s) is slower install and test steps on 2 shared vCPUs, which caches and tmpfs address in M5. This is two runs on one host on one day.

## Warm pool of 2026-11-26 (Azure), alone and with the worker image

The second M4 step (decisions 025 and 026), measured alone and then combined with the worker image.

| | |
|---|---|
| Host | the baseline's: Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, `MAYFLY_WORKERS=1` |
| Mayfly | image `0.3.9`, warm pool on the demo repo with `MAYFLY_POOL_SIZE=1` and the default cap of 2, idle timeout 30m |
| Pool alone | `worker_image` set to the stock `ghcr.io/actions/actions-runner:2.338.2` |
| Combined | the default `ghcr.io/teddybertrand/mayfly-worker:0.3.9`; changing the image replaced the VM |
| Harness | commit `1a4328e`, `hosted,mayfly`, 2 warm-up + 10 measured iterations per cell, as before |
| Runs | two full runs per setup. Pool alone: [a](../bench/results/2026-11-26-azure-pool-a.md) ([CSV](../bench/results/2026-11-26-azure-pool-a.csv)) and [b](../bench/results/2026-11-26-azure-pool-b.md) ([CSV](../bench/results/2026-11-26-azure-pool-b.csv)). Combined: [a](../bench/results/2026-11-26-azure-image-pool-a.md) ([CSV](../bench/results/2026-11-26-azure-image-pool-a.csv)) and [b](../bench/results/2026-11-26-azure-image-pool-b.md) ([CSV](../bench/results/2026-11-26-azure-image-pool-b.csv)). 0 failed jobs out of 192 |

Each run started only once the host's warm runner was online on GitHub.

### Each step against the baseline

Medians of Mayfly, run A / run B. The baseline and the image alone are the runs of 2026-11-25 above.

| | Baseline | Image alone | Pool alone | Combined |
|---|---|---|---|---|
| Queue | 7s / 7s | 7s / 6s | 2s / 2s | 2s / 2s |
| First step, both workflows | 10s / 9.5-10s | 9.5-10s / 9s | **5s / 5s** | **5s / 5s** |
| go-build total | 85s / 85.5s | 49s / 49s | 83s / 84.5s | **45s / 45s** |
| npm-test total | 31s / 32s | 17.5s / 17s | 28s / 29s | **13s / 13s** |

- **First step under 10s: met.** With the pool it starts after 5s at the median in all four runs, and the highest p90 of any Mayfly cell is 7s. The baseline sat at 9.5-10s, so the real result is that startup roughly halved.
- **The two steps are separate gains.** The pool removes the boot from the wait and barely changes total time beyond that (go-build -1 to -2%, npm-test about -10%), since a stock runner still downloads Go and Node in every job. The image shortens the steps but did not move startup. Only the two together do both: against the baseline, go-build is 47% faster and npm-test 58-59%.

The image-alone runs used 0.3.6 and these use 0.3.9, which adds the pool and its metrics.

### Against GitHub-hosted runners in the same runs

Median total time with the pool and the image, run A / run B:

| workflow | GitHub-hosted | Mayfly | hosted min-max (A, B) | Mayfly min-max (A, B) |
|---|---|---|---|---|
| go-build | 48s / 52.5s | 45s / 45s | 36-54s, 36-67s | 44-46s, 44-48s |
| npm-test | 13s / 14s | 13s / 13s | 10-21s, 10-26s | 12-22s, 12-16s |

The claim these numbers support is **on par with GitHub-hosted runners on these two workflows**. `npm-test` is tied within timestamp resolution. Mayfly's `go-build` median is 3s and 7.5s lower, but hosted times spread widely and their fastest runs beat every Mayfly run, so this is not evidence that Mayfly is faster in general. Its `go-build` times were much steadier.

### What the pool did

Mayfly's own counters and logs, saved before each VM was removed:

| | Pool alone | Combined |
|---|---|---|
| Pool requests | 48 hits, 0 misses | 48 hits, 0 misses |
| Jobs run on a `mayfly-warm-*` runner (CSV) | 48 of 48 | 48 of 48 |
| Mean claim time | 4.6s | 5.0s |
| Cold boots, provision failures | 0, 0 | 0, 0 |
| `WARN` or `ERROR` log lines | 0 | 0 |

Claim time is longer than the 2s queue time because it ends when the `in_progress` webhook reaches Mayfly ([metrics.md](metrics.md)). On the combined host the reaper also removed the offline registration left by the replaced VM. No runner idled long enough to be retired, so retirement was not exercised on Azure.

### Repeatability

`bench compare` exits with status 0 for both setups, with all four cells within ±10%. Pool alone moved 1.1% to 7.7%. Combined moved 0.0% on both Mayfly cells, and 9.4% and 7.7% on the hosted ones.

### CPU credits: partly covered

Azure Monitor's readings cover about one hour of each setup, not the whole of it, because the queries set no end time and the VM was destroyed before this was noticed.

| Setup | Readings (UTC) | CPU Credits Remaining | Average CPU |
|---|---|---|---|
| Pool alone (runs 11:52-13:21) | 15-minute points 11:45-12:30 | 60.6 rising to 63.2 | 26-28% |
| Combined (runs 13:26-14:34) | 15-minute points 13:30-14:00 | 61.1 rising to 62.5 | 25-29% |

Nothing points to throttling: the balance stayed high where it was read, and each run B matched its run A. The later part of each run B has no reading.

### What this does not show

- **The pool at its best.** Jobs ran one at a time with a hosted job in between, so the pool had time to refill. Bursts, misses and the cap were not measured here.
- **What the pool costs.** An idle runner holds memory and a live registration while it waits; neither was measured.
- **Readiness.** The pool counts a runner as idle once it is registered, before its container is running and connected. A job could then reserve a runner that is still pulling its image. These runs waited for the runner to be online before starting.
- Two small workflows, one host size, one day.

## Local cache server of 2026-11-27 (Azure)

The first M5 step (#32, decision 028): `actions/cache` traffic from workers goes to a cache server on the host instead of GitHub's cache service. Measured on the cached variants of the two workloads, `go-build-cached` and `npm-test-cached`, which differ from the originals only by their cache inputs ([demo-repo.md](demo-repo.md)).

| | |
|---|---|
| Host | the baseline's: Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, `MAYFLY_WORKERS=1` |
| GitHub cache | release `0.4.0`, no cache server: workers cache to GitHub's service, as hosted runners do. `hosted,mayfly` |
| Local cache | release `0.4.1` with `cache_enabled = true`; changing it replaced the VM. `mayfly` only |
| Local cache and pool | release `0.4.1`, cache and warm pool on the demo repo (`MAYFLY_POOL_SIZE=1`); replaced the VM again. `mayfly` only |
| Harness | 2 warm-up + 10 measured iterations per cell, as before. The warm-ups fill the cache, so measured runs are cache hits |
| Runs | one run per setup: [GitHub cache](../bench/results/2026-11-27-azure-cache-github.md) ([CSV](../bench/results/2026-11-27-azure-cache-github.csv)), [local cache](../bench/results/2026-11-27-azure-cache-local.md) ([CSV](../bench/results/2026-11-27-azure-cache-local.csv)), [local cache and pool](../bench/results/2026-11-27-azure-cache-pool.md) ([CSV](../bench/results/2026-11-27-azure-cache-pool.csv)). 0 failed jobs out of 96 |

Hosted runners do not use Mayfly, so they were measured once, in the first setup, and serve as the reference for all three.

### Cache hit on the local server

Before the second setup's run, `go-build-cached` ran twice on Mayfly. The first job missed although GitHub's cache already held the same key from the first setup, so it never asked GitHub, and it saved a 29 MB entry into the cache server's volume. The second logged `Cache hit for: setup-go-…` and `Cache restored successfully`.

### Results

Medians, with the range of total time. Work is total minus first step: the time the job's steps take once it runs.

| | Hosted | Mayfly, GitHub cache | Mayfly, local cache | Mayfly, local cache and pool |
|---|---|---|---|---|
| Queue | 2.5-3s | 6.5-7s | 6-7s | **2s** |
| First step | 4-5.5s | 9.5-10s | 9-10s | **5s** |
| go-build-cached work | 12.5s | 10s | **8s** | **8s** |
| npm-test-cached work | 9s | 10s | **8s** | **7s** |
| go-build-cached total | 17s (10-26s) | 20s (19-25s) | 18s (17-19s) | **13s (13-14s)** |
| npm-test-cached total | 13.5s (10-25s) | 19s (19-21s) | 17s (16-18s) | **12s (12-13s)** |

- **Caching is the large step.** The uncached `go-build` took 49s with the worker image alone (2026-11-25); cached, it takes 18-20s, since modules and build outputs are restored instead of downloaded and compiled.
- **The local server saves about 2s per job** over GitHub's cache on both workflows, all of it in the work: the restore stays on the host.
- **With the pool, Mayfly is ahead of hosted runners in these runs:** 13s against 17s on `go-build-cached` (24% less) and 12s against 13.5s on `npm-test-cached` (11% less). Startup is level (5s against 4-5.5s), and the work is faster and much steadier: Mayfly's totals span 1s, hosted ones 15s.
- **Against the brief's 30-50% target**, the medians fall short (11-24%). Against hosted p90 (24s and 19s), Mayfly is 42% and 32% faster. The registry mirror, package proxy and tmpfs steps of M5 are still to come.

### Deploy bug found

On both fresh hosts with `cache_enabled = true`, `compose up` failed: the `cache` service joins the external `mayfly-workers` network, which only mayfly created, at the first job. It was worked around on the host by creating the network with its bridge name and restarting `mayfly.service`, then fixed in the deploy script (#156) and released as 0.4.2.

### What this does not show

- **Repeatability.** Each setup ran once, so `bench compare` was not run. The Mayfly cells had narrow ranges (1-6s), but a second run would be needed to claim the ±10% of earlier sections.
- **CPU credits.** Azure Monitor was not read for these runs.
- **A cold cache.** Measured runs are all hits on a cache filled by the warm-ups. A first run after a lockfile change pays the full download plus the save.
- **Isolation.** The server checks each job's token and scopes entries per repository and branch; that is the subject of #33 and was not tested here.
- Two small workflows, one host size, one day.

## Worker tmpfs of 2026-11-27/28 (Azure)

The second M5 step (#36, decision 029): each worker keeps `_work`, `/tmp` and the Go and npm caches in memory under a 1500m budget, instead of overlayfs on the VM's disk. Measured with and without it, on top of the local cache and the warm pool, on all four workloads.

| | |
|---|---|
| Host | the baseline's: Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, `MAYFLY_WORKERS=1` |
| tmpfs off | release `0.4.3`, `cache_enabled = true`, warm pool on the demo repo |
| tmpfs on | release `0.4.4`, the same plus `worker_tmpfs_size = "1500m"`; changing it replaced the VM. 0.4.4 differs from 0.4.3 only by the `exec` mount option, which has no effect with tmpfs off |
| Harness | `mayfly` only, `go-build,npm-test,go-build-cached,npm-test-cached`, 2 warm-up + 10 measured iterations per cell |
| Memory | a script on the host read each worker's cgroup `memory.current` and the `shmem` line of `memory.stat` every second; the peak per container is used |
| Runs | [off](../bench/results/2026-11-27-azure-tmpfs-off.md) ([CSV](../bench/results/2026-11-27-azure-tmpfs-off.csv), [memory](../bench/results/2026-11-27-azure-tmpfs-off-mem.log)) and [on](../bench/results/2026-11-28-azure-tmpfs-on.md) ([CSV](../bench/results/2026-11-28-azure-tmpfs-on.csv), [memory](../bench/results/2026-11-28-azure-tmpfs-on-mem.log)). 0 failed jobs out of 96, all 80 measured jobs on warm runners |

### A first run that failed

The first run with tmpfs, on 0.4.3, failed 40 of 40 jobs. Docker mounts tmpfs `noexec` by default, so `npm test` could not run `vitest` from `node_modules/.bin` and `go test` could not run its test binaries in `/tmp`. The local check before release had built a binary but never run one. The mounts now add `exec` (#166, release 0.4.4), which restores what the disk allowed; `nosuid` and `nodev` stay.

### Results

Medians, with the range of total time. Work is total minus first step.

| workflow | total, off | total, on | work, off | work, on |
|---|---|---|---|---|
| go-build | 49s (49-50s) | 48s (47-48s) | 44s | 43.5s |
| npm-test | 13.5s (12-22s) | 12s (12-13s) | 8.5s | 8s |
| go-build-cached | 14s (13-14s) | 13s (12-13s) | 9s | 8s |
| npm-test-cached | 13s (12-14s) | 12s (12-13s) | 8s | 8s |

| Memory per worker (peak) | off | on |
|---|---|---|
| Total, median / max | 307 MB / 689 MB | 293 MB / 660 MB |
| Shared memory (tmpfs), median / max | 44 MB / 45 MB | 176 MB / 247 MB |

- **The gain is about 1s per job, at the limit of what the timestamps resolve.** Every cell moved down by 0-1.5s, mostly in the work, but timestamps have 1s resolution, so the claim is "up to about 1s", not a percentage.
- **The page cache was already doing most of the work.** Without tmpfs, the files a job writes stay in memory too, and are counted in the container's memory, which is why the total peak barely changes. The disk was not the bottleneck on these workloads.
- **What tmpfs changes is that the memory is pinned.** Page cache can be reclaimed under pressure; tmpfs pages cannot while the job runs. With tmpfs, up to 247 MB per job was held that way, within a 1.5 GB cap.
- **Decision:** tmpfs stayed off by default at first. Every cell was faster with it and no job failed, so decision 043 turned it on by default at 1500m, the size measured here. It was turned off again before any release (#249): a real Go project overflows its share of that size. `MAYFLY_WORKER_TMPFS_SIZE` turns it on.

### What this does not show

- **Repeatability.** One run per setup, as for the cache. The differences are close to the noise floor, so a second run could move them by 1s either way.
- **Heavier I/O.** Both workloads write tens to a few hundred MB. A large monorepo build or many parallel jobs could behave differently.
- **Memory pressure.** With `MAYFLY_WORKERS=1` the host never ran short; the cost of pinned memory with several workers at once was not measured.

## Final M5 stack of 2026-11-29 (Azure)

The M5 closing benchmark (#37): everything M5 kept, together, against GitHub-hosted runners, twice for repeatability, then once without the package proxies (#35, decision 030) to isolate them.

| | |
|---|---|
| Host | the baseline's: Azure `Standard_B2als_v2` (2 vCPU AMD, 4 GB), Denmark East, `MAYFLY_WORKERS=1` |
| Mayfly | release `0.4.6`: worker image, warm pool on the demo repo, local cache server, Go and npm proxies, `host_tag = "azure"`. tmpfs off (decision 029) |
| Runs A and B | `hosted,mayfly`, `go-build,npm-test,go-build-cached,npm-test-cached`, 2 warm-up + 10 measured iterations per cell, `-host-tag azure` |
| Proxies off | `mayfly` only, same settings, right after B on the same VM: the two proxy URLs cleared in the host's `.env` and Mayfly restarted, so the cache, the pool and the machine stayed the same. Through Terraform the change would have replaced the VM |
| Runs | [A](../bench/results/2026-11-29-azure-final-a.md) ([CSV](../bench/results/2026-11-29-azure-final-a.csv)), [B](../bench/results/2026-11-29-azure-final-b.md) ([CSV](../bench/results/2026-11-29-azure-final-b.csv)), [proxies off](../bench/results/2026-11-29-azure-final-noproxy.md) ([CSV](../bench/results/2026-11-29-azure-final-noproxy.csv)). 0 failed and 0 foreign jobs out of 240; every Mayfly job ran on a `mayfly-azure-` runner |

### A first attempt that measured two hosts

The first run of the day, on 0.4.5, was discarded ([CSV](../bench/results/2026-11-29-azure-full-a.csv), kept as evidence and left out of every table). 11 of 20 Mayfly npm jobs failed: Verdaccio was OOM-killed 42 times at its 256 MB limit while serving large tarballs (#176, now 512 MB; a cold `npm ci` of the demo peaks at about 350 MiB). And the Go timings split into two groups, 13s and 27-29s. The slow jobs had run on the owner's local dev Mayfly, which pooled the same repo with the stock runner image, so they downloaded Go again and used no proxy. GitHub gives a job to any idle runner with the right labels, and both instances named their runners alike, so nothing flagged it. Runner names now carry a host tag and `bench run -host-tag` records such jobs as `foreign` and stops after two in a row (#177, decision 031). Before these runs, a short run with the local stack still up stopped exactly that way.

### Results

Median total time, with the range.

| workflow | hosted, A / B | Mayfly, A / B | Mayfly, proxies off |
|---|---|---|---|
| go-build | 44.5s / 42.5s (32-54s) | 46s / 46s (45-48s) | 46s (45-47s) |
| npm-test | 16s / 11.5s (8-23s) | 13s / 13s (12-13s) | 13s (12-14s) |
| go-build-cached | 17s / 15.5s (10-21s) | 13s / 13s (12-14s) | 13s (13-14s) |
| npm-test-cached | 14s / 12.5s (9-24s) | 13s / 13s (12-14s) | 13s (12-14s) |

- **Mayfly repeats to the second.** All four medians are identical in A, B and the proxies-off run, and no Mayfly job strayed more than 2s from them. Hosted medians moved up to 28% between A and B (`npm-test`, 16s to 11.5s), so `bench compare` flags two hosted cells and no Mayfly one.
- **Against hosted runners, Mayfly is on par, and faster only on the cached Go build.** It is 2.5-4s faster on `go-build-cached`. On both npm workflows it sits within hosted's spread: 1s faster in A and 0.5s slower in B on the cached one, 3s faster in A and 1.5s slower in B on the cold one. Cold `go-build` is 1.5-3.5s slower: the build itself runs on 2 slower vCPUs.
- **The brief's 30-50% target is not reached.** The best cell, `go-build-cached`, is 16-24% faster than hosted. Every Mayfly job here takes 13s, of which about 5s pass before the first step (queue 2s, then `Set up job` and the runner's own start), so the workflow's own steps are no longer where the remaining time is.
- **The first-step target is met.** The first step starts after a median 5s on Mayfly, against the brief's under 10s, and against 4-5.5s on hosted.
- **The package proxies change nothing measurable here.** With them off the medians are the same. The steps they act on take 0-2s either way: `go mod download` has a median of 0s with Athens and 1s without, `npm ci` 2s in both. The demo depends on a handful of Go modules and a few dozen npm packages, and the Azure VM downloads them from the public registries in about a second. They stay an off-by-default option for repositories with heavier dependency trees or a slower uplink.

### What M5 changed, step by step

| workflow | baseline (0.2.6) | worker image and pool (0.3.9) | plus local cache (0.4.1) | final stack (0.4.6) |
|---|---|---|---|---|
| go-build | 85s | 45s | | 46s |
| npm-test | 31s | 13s | | 13s |
| go-build-cached | | | 13s | 13s |
| npm-test-cached | | | 12s | 13s |

Medians of run A of each earlier section. Cold jobs went from about twice hosted to on par with it through the worker image and the pool (M4); M5's cache brought the cached variants under hosted. The proxies, tmpfs and the release fixes kept those numbers and added none.

### What this does not show

- **A real repository.** The brief's target is set "on a real repo". The demo's workflows are short and their dependencies few, which caps what caching and proxies can save.
- **Concurrency.** Jobs run one at a time with `MAYFLY_WORKERS=1`, as in every run so far.
- **The 1s resolution.** Differences of 1s or less between cells, such as `npm-test-cached`, are within the noise of GitHub's timestamps.

## PyPI proxy of 2026-12-10 (local, not Azure)

Sizing of the proxy of decision 044, measured on the owner's PC with Docker, not on the Azure host and not through Mayfly workers. One `pip install` of nine packages (`requests numpy pandas flask pydantic black pytest django scipy`, 78 MB of files) in a clean `python:3.12-slim` container, with proxpi 1.3.1 on the same Docker network. Two repetitions each, on a home connection, so the absolute times only say how the three cases compare.

| Case | Run 1 | Run 2 |
|---|---|---|
| No proxy, straight from PyPI | 60 s | 75 s |
| Proxy, empty cache | 111 s | 106 s |
| Proxy, warm cache | 19 s | 19 s |

- **A warm proxy is 3-4 times faster than PyPI**, which is the gain for a job whose `actions/cache` entry misses but whose packages another job already fetched.
- **A cold proxy is slower than no proxy** (about 45-50 s more here): proxpi downloads a file into its cache before it serves it. Only the first job to need a package pays it, so a host that runs a workflow once pays the penalty and gets nothing back.
- **Memory is not the constraint.** Process memory stayed at about 55 MB while a 590 MB wheel (`torch`, no dependencies) went through and into the cache; the 585 MiB the container's peak reported was page cache, which the kernel reclaims under a limit. The limit is 256m, more than four times that, after the Verdaccio OOM of #176 at the same value. The cache cap is 2 GiB.
- **pip needs `PIP_TRUSTED_HOST`.** With only `PIP_INDEX_URL` on a plain-HTTP address, pip ignored the proxy ("not a trusted or secure host") and found no package, so Mayfly sets both.
- Not measured: `uv` (set through `UV_DEFAULT_INDEX`, tested only as an environment variable of the worker), and Python jobs on a real Mayfly host, which wait for the final benchmark (#220).

## Step breakdown of real projects, 2026-12-13 (local, not Azure)

Where the time goes in four real CI jobs (#211), to decide whether a Go build cache (#216) is worth building. These are not publishable timings: one or a few tries each, on a laptop. #220 measures those.

| | |
|---|---|
| Host | the owner's machine: i7-13700H, WSL2, 20 CPUs seen by a job. Hosted runners had 2 vCPUs and 8 GB |
| Mayfly | built from the #211 branch, worker image with a C compiler (#244), local cache server, 2 CPUs per worker, `MAYFLY_WORKERS=2`, tmpfs on |
| Jobs | `cibench-cli` (Go), `cibench-fd` (Rust), `cibench-vue` (Node), `cibench-pydantic` (Python) |
| Runs | [hosted and Mayfly](../bench/results/2026-12-13-step-breakdown-1037.md) ([CSV](../bench/results/2026-12-13-step-breakdown-1037.csv), [steps](../bench/results/2026-12-13-step-breakdown-1037.steps.csv)): 1 warm-up and 1 try, 10 GB per worker, 8 GB of tmpfs, no warm pool. [warm pool](../bench/results/2026-12-13-warm-pool.md) ([CSV](../bench/results/2026-12-13-warm-pool.csv), [steps](../bench/results/2026-12-13-warm-pool.steps.csv)): Mayfly only, `fd`, `vue` and `pydantic`, 3 tries, same sizes. [cli](../bench/results/2026-12-13-cli-warm.md) ([CSV](../bench/results/2026-12-13-cli-warm.csv), [steps](../bench/results/2026-12-13-cli-warm.steps.csv)): Mayfly only, warm pool, 2 tries, 14 GB per worker, 13 GB of tmpfs |

### Results

Median total time, with the range when there was more than one try.

| job | hosted (1 try) | Mayfly, no pool (1 try) | Mayfly, warm pool |
|---|---|---|---|
| `cli` | 554s | failed, cache folder full | 541.5s (534-549s, 2 tries) |
| `fd` | 80s | 85s | 84s (80-86s, 3 tries) |
| `vue` | 87s | 96s | 94s (91-104s, 3 tries) |
| `pydantic` | 169s | 176s | 177s (161-184s, 3 tries) |

- **Mayfly is level with hosted on the same 2 CPUs.** No gap is larger than the spread between tries: `pytest` alone ranged from 83s to 106s on the same job.
- **The warm pool fixes most of the start.** The first step starts after 6s, against 11-13s without it and 5s on hosted.
- **`fd` pays for Rust.** Installing the toolchain takes 12-14s on Mayfly and 1s hosted, where it is preinstalled (#246).
- **The default worker limits do not fit a real Go project.** With 2 GB per worker and 1500 MB of tmpfs, `go mod download` in `cli` filled its 250 MB share. With 8 GB of tmpfs the Go build cache filled its 1.3 GB share. It passed with 13 GB.
- **A full cache folder also saves an incomplete cache, silently.** The `cli` warm-up with 8 GB of tmpfs succeeded, but its 1.3 GB Go cache share was full (1310 MiB of files were saved), so later jobs restored a cache missing what was compiled last: `Build` recompiled 199 packages on Mayfly and none hosted, 10-11s against 2s. The entry's key does not change, so it is never saved again. The `cli` times above include this.

### Compile share

Median time of the compile steps over all steps. A test step that also compiles counts as tests.

| job | hosted | Mayfly |
|---|---|---|
| `cli` | 227s, 41% | 229s, 43% |
| `fd` | 50s, 67% | 47s, 61% |
| `vue`, `pydantic` | 0% | 0% |

### Should #216 be built?

**No, not on this evidence.** #216 is a Go build cache, so only `cli` counts. Its compile share is large, but those 227-229s were measured with the Go cache already restored by `setup-go`, hosted and on Mayfly. With no cache, compiling on Mayfly took 344-415s, so the cache already saves about 2-3 minutes without #216.

What is left is most likely linking the test binaries, which a Go build cache does not store. This is inferred, not measured. A `GOCACHEPROG` cache could still help where `actions/cache` misses: a changed `go.sum`, or a workflow without caching. These runs rebuild one commit, so they do not show that case.

## Running it

The harness dispatches workflows, which needs a token with Actions write on the demo repo. Your `gh` login has it; the GitHub App deliberately does not (read only), so the harness never uses App credentials.

```bash
make compose-dev      # Mayfly, behind the tunnel, webhook pointed at it
make classic-up       # the stock runner
GH_TOKEN=$(gh auth token) go run ./cmd/bench run -out bench/results/$(date -u +%F)-a.csv
GH_TOKEN=$(gh auth token) go run ./cmd/bench run -out bench/results/$(date -u +%F)-b.csv
go run ./cmd/bench compare bench/results/$(date -u +%F)-a.csv bench/results/$(date -u +%F)-b.csv
```

| Flag | Default | Meaning |
|---|---|---|
| `-repo` | `TeddyBertrand/mayfly-demo` | Repository with the workflows |
| `-workflows` | `go-build,npm-test` | Workflow file names without `.yml` |
| `-runners` | `hosted,mayfly,classic` | Runner types from the catalog |
| `-catalog` | `bench/runners.json` | Runner catalog giving each type's labels |
| `-warmup` | `2` | Warm-up iterations per cell |
| `-runs` | `10` | Measured iterations per cell |
| `-poll` | `5s` | Status check interval |
| `-run-timeout` | `10m` | Give up on one run, record it as `timed_out` |
| `-host-tag` | (empty) | `MAYFLY_HOST_TAG` of the host under test; `mayfly` jobs on other runners are recorded as `foreign`. Empty turns the check off |
| `-out` | (required) | CSV file; an existing file is never overwritten |

`bench summary file.csv` reprints the table of an earlier run. The summary goes to stdout and progress logs to stderr, so `> results.md` keeps only the table.

Hosted runs on a private repo use GitHub Actions minutes, billed per job rounded up to the minute: about 24 per default benchmark.

Stopping `bench run` with Ctrl-C also cancels the workflow run in flight on GitHub, so no job is left behind.

### Live UI

```bash
GH_TOKEN=$(gh auth token) go run ./cmd/bench serve    # then open http://127.0.0.1:8090
```

`bench serve` runs the same harness from a browser ([decision 038](design-decisions.md)), for people who do not write CI too. The page first checks that everything is ready (GitHub token, which Mayfly gets jobs, self-hosted runners online), then asks three questions:

1. **Which computers to compare.** Cards from [`bench/runners.json`](../bench/runners.json). The Mayfly card has a version picker: your usual Mayfly, or any release from 0.2.0. Picking a release makes the page start that image in place of the usual container for the length of the run, re-point the webhook, and put everything back afterwards. "+ Add a computer" saves another self-hosted runner (a name and its labels) to the catalog.
2. **Which jobs.** Cards for every workflow of the demo repository that starts with `# mayfly-bench-title:`. The eleven real-project jobs of the full benchmark ([demo-repo.md](demo-repo.md#the-full-benchmark-cibench-)) sit in their own section, with a button that picks only them; they are kept for the final M9 run. "+ Add a job" starts from a built-in template (say hello, Python packages, system packages, a Rust build) or pasted steps, and commits the workflow to the demo repository.
3. **How careful.** Quick look (each job once), Normal (one warm-up, three tries), Publishable (two warm-ups, ten tries, as the published results), or custom counts under Advanced, with an optional file name.

Under "Put Mayfly under pressure" sit the two tests kept for the final M9 benchmark (#220):

- **Bursts.** "Send each job 5, 10 or 20 times at once" dispatches every copy together and polls them together, at most one check per job per second, so a burst of 20 stays within GitHub's API rate. Each copy waits up to the run timeout times the burst size, since a host that runs one job at a time finishes the last copy after all the others. Every burst becomes one row of `<date>-<name>.bursts.csv` and of the "Jobs sent together" table: copies finished, average and longest wait for a computer, slowest job, and for Mayfly what it did to serve them, read from its ops `/metrics` before and after the burst: warm-pool hits and misses (`mayfly_pool_requests_total`, from 0.3.9) and cold boots (`mayfly_worker_boot_seconds_count`, which only counts jobs that waited for a worker to start). Peak worker memory is sampled through Docker every 2 s while the burst runs, without the page cache, as `docker stats` counts it. A release without a metric, or a page without Docker access, leaves those cells empty.
- **CPU sweep.** Ticking several of 1, 2, 4 and 8 CPUs per job (`MAYFLY_WORKER_CPUS`) makes each value its own computer, `mayfly-cpu2` in the CSV and "Mayfly, 2 CPUs per job" on the page, with the Mayfly runner's labels. The run is split into stages: the other computers and the first value, then one stage per further value, each starting a Mayfly copy with that setting before its jobs, so Mayfly restarts once per value instead of once per job. A sweep needs no release: without one, the copy keeps the usual image. "Jobs Mayfly runs at the same time" sets `MAYFLY_WORKERS` the same way, for bursts. A CPU limit is a Docker quota on the same machine, not a bigger or smaller machine: it shows how much the CPUs Mayfly hands out matter, not what another Azure size would do.

Above Start, the page counts the jobs, the rough time and the GitHub minutes they use. Start writes `bench/results/<date>-<name>.csv` row by row and its `.md` summary at the end, as `bench run` does; the name is made from the choices (e.g. `mayfly-0-4-6-vs-hosted`) unless one is typed. While it runs, the page shows each setup step, the job in flight, how many are done, the median and range chart, and the findings as sentences ("Mayfly 0.4.6 ran "Build a Go program" in 13 s, 3 s faster than GitHub's computers (16 s)."), updated as each job finishes. Stop cancels the run in flight on GitHub and keeps what was measured. One run at a time.

The home page also lists every CSV in `bench/results`, grouped by its [`runs.json`](../bench/results/runs.json) section, with the history table of [What M5 changed, step by step](#what-m5-changed-step-by-step). A run started from the UI shows under "Not in runs.json yet" until it gets an entry; a test fails while a CSV is in neither list of `runs.json`.

To keep it running, start it with Compose instead, on http://127.0.0.1:3004. It restarts with Docker and writes into the repo's `bench/` folder (results and runner catalog) through a bind mount. It gets the Docker socket to switch Mayfly versions, so it needs the usual stack (`make compose-dev`, with the tunnel) running on the same machine. Run it on your own machine rather than on the host under test, so it does not share the CPUs it measures.

```bash
gh auth refresh -s workflow    # once: lets the page save new jobs under .github/workflows
gh auth token > ~/.config/mayfly/bench-token && chmod 600 ~/.config/mayfly/bench-token
echo "BENCH_TOKEN_PATH=$HOME/.config/mayfly/bench-token" >> .env
docker compose --profile bench up -d --build bench
```

The token reaches the container as a Compose secret (`GH_TOKEN_FILE`), never as an environment value. Inside the container the server listens on all interfaces, which Docker needs to forward the port; the port is published on the host's loopback only (`BENCH_PUBLISH`), and `-hosts` (`BENCH_HOSTS`) lists the `Host` values browsers send. Change both together, or every request is refused with 421. Rebuild with `--build` after pulling changes, and stop it with `docker compose --profile bench stop bench`.

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8090` | Listen address; must be a loopback IP unless `-hosts` is set |
| `-hosts` | (empty) | Comma-separated `host:port` values browsers use; empty means the loopback `-addr` and `localhost` on its port |
| `-results` | `bench/results` | Directory runs are written to and read from |
| `-catalog` | `bench/runners.json` | Runner catalog; the page adds runners to it |
| `-workflows`, `-runners` | as `bench run` | Jobs and computers picked when the page opens |
| `-host-tag` | (empty) | `MAYFLY_HOST_TAG` of the usual Mayfly; a picked release gets `bench` from 0.4.6 |
| `-docker-socket` | `/var/run/docker.sock` | Used to switch Mayfly versions; empty or missing turns the picker off |
| `-mayfly-container`, `-tunnel-container` | `mayfly-mayfly-1`, `mayfly-tunnel-1` | The usual containers, as Compose names them |
| `-tunnel-metrics` | `http://127.0.0.1:20241/quicktunnel` | Where cloudflared tells its public address |
| `-mayfly-metrics` | `http://127.0.0.1:8081/metrics` | Mayfly's ops `/metrics`, read before and after each burst; Compose uses `http://mayfly:8081/metrics` |
| `-mayfly-repo` | `TeddyBertrand/Mayfly` | Repository whose releases the picker lists |
| `-repo`, `-ref`, `-poll`, `-run-timeout`, `-api` | as `bench run` | Fixed for every run of the session; new jobs are committed to `-repo` on `-ref` |

How it works: the harness calls back before each job and after it; the server keeps the run's state and wakes every open page through Server-Sent Events, one long HTTP response per tab that carries the re-rendered panel. htmx, vendored in [`internal/benchui/static`](../internal/benchui/static/VENDORED.md), swaps it into the page; the charts are SVG drawn by Go. The server answers only requests addressed to its own loopback address, and refuses posts from other sites, since it holds the token.

## CSV format

One row per job, in the order run:

`dispatched_at, workflow, runner, iteration, warmup, run_id, job_id, runner_name, conclusion, queue_s, first_step_s, total_s`

`runner_name` is what GitHub reports (`GitHub Actions …`, `mayfly-<job id>-…`, `classic-runner`), so every row can be checked against the runner that really ran it, and `run_id` links it to the run on GitHub. In a CPU sweep, `runner` carries the setting (`mayfly-cpu2`), so each row says which one it ran under.

`make bench-phases` does it in one command: it starts Mayfly with the local cache and workers of 14 GB, 13 GB of tmpfs (what `cli` needs) and 2 CPUs, rebuilds the bench page and starts `cli`, `fd`, `vue` and `pydantic` on hosted and Mayfly, one warm-up and one measured try each. `START=0 make bench-phases` only sets up. It needs the bench page's token ([live UI](#live-ui)).

Every run also writes `<date>-<name>.steps.csv`, one row per step of each successful job:

`run_id, workflow, runner, iteration, warmup, number, step, seconds`

The summary groups them into phases by step name ([`internal/bench/phases.go`](../internal/bench/phases.go)): setup and toolchains, dependencies, compile, tests and other, with the median of each over the measured runs and the compile share of all steps. GitHub's step times have a resolution of one second, and a step that compiles and tests at once counts as tests. The raw names are kept, so a wrong grouping can be fixed and `bench summary` run again without new jobs.

A run with bursts adds `<date>-<name>.bursts.csv`, one row per burst:

`workflow, runner, iteration, warmup, size, succeeded, queue_mean_s, queue_max_s, total_max_s, pool_hits, pool_misses, cold_boots, peak_memory_mb`

The last four are empty for other runners and when Mayfly does not report them. The copies of a burst are also ordinary rows of the main CSV, with the same iteration.
