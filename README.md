<a href="https://teddy-bertrand.vercel.app/projects/mayfly"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/mayfly-hero-dark.svg"><img src="docs/assets/mayfly-hero-light.svg" alt="Mayfly: ephemeral GitHub Actions runners that live for exactly one job" width="100%"></picture></a>

- **One job, one worker.** Each job runs in a fresh container with a single-use runner, removed when the job ends. Nothing carries over to the next job.
- **One host, one command.** Mayfly, its reaper, a cache server, package proxies, Prometheus and Grafana run from one Compose file, deployed to Azure with `terraform apply`.
- **Measured, not claimed.** Every optimization was benchmarked against GitHub-hosted runners on a released version.

```
GitHub ──webhook──► receiver ──► provisioner ──► worker container (one job, then removed)
   ▲                                 │                 │
   └──── job status ◄──── reaper     │                 └─► cache server, Go, npm and PyPI proxies
                                     └─► Prometheus / Grafana
```

GitHub sends a `workflow_job` webhook. Mayfly verifies its signature, registers a just-in-time runner for the repository, starts it in a container, and removes everything when the job ends. A warm pool keeps runners already registered for the repositories that need them, and a reaper cleans up whatever a crash leaves behind. Why it is built this way is in the [design overview](docs/design-overview.md).

## Results

Final M5 stack, release 0.4.6, on an Azure `Standard_B2als_v2` (2 vCPU, 4 GB), median total job time over 10 runs, two runs of the whole benchmark ([details](docs/benchmarks.md#final-m5-stack-of-2026-11-29-azure), [methodology](docs/benchmarks.md#how-a-benchmark-runs)):

| workflow | GitHub-hosted, run A / B | Mayfly, run A / B |
|---|---|---|
| go-build | 44.5s / 42.5s | 46s / 46s |
| npm-test | 16s / 11.5s | 13s / 13s |
| go-build-cached | 17s / 15.5s | 13s / 13s |
| npm-test-cached | 14s / 12.5s | 13s / 13s |

- Mayfly gave the **same median in both runs** on every workflow; hosted runners moved by up to 28%.
- It is **on par with hosted runners**, and 16-24% faster on the cached Go build. That is short of the brief's 30-50% target on these short demo workflows: each Mayfly job spends about 5s before its first step, most of what is left on a 13s job.
- The **first step starts after 5s**, inside the brief's under-10s target.
- From the unoptimized baseline of 85s and 31s, the gains came from the pre-baked worker image, the warm pool and the local cache. The package proxies added nothing measurable on the demo, and tmpfs about 1s per job; tmpfs is off by default, since real projects overflow it, and `MAYFLY_WORKER_TMPFS_SIZE` turns it on. Each step is in [benchmarks.md](docs/benchmarks.md), and `bench serve` runs a benchmark from a browser, showing each job as it lands ([live UI](docs/benchmarks.md#live-ui)).

## Quick start

Both paths need a **GitHub App** installed on the repositories Mayfly serves, which must be private ([decision 033](docs/design-decisions.md)). Create it as described in [docs/github-app.md](docs/github-app.md), and keep its private key and webhook secret outside the repository.

### Locally, behind a tunnel

Needs Docker with Compose v2, `make`, `git`, `curl` and the GitHub CLI `gh` logged in. Go is not needed: everything builds in Docker, and the tunnel runs in a container.

```bash
git clone https://github.com/TeddyBertrand/Mayfly.git && cd Mayfly
cp .env.example .env
```

Fill in `.env`: the App ID, the paths to the key and the webhook secret, `MAYFLY_UID` (the owner of those files, `id -u`) and `DOCKER_GID` (`getent group docker | cut -d: -f3`). The stack publishes mayfly on `127.0.0.1:8080` and Grafana on `127.0.0.1:3000`; if either port is taken, set `MAYFLY_PUBLISH` or `GRAFANA_PUBLISH` in `.env`, e.g. `GRAFANA_PUBLISH=127.0.0.1:3300`. Then:

```bash
make compose-dev
```

It builds the image, starts the stack with a Cloudflare quick tunnel, and points the App's webhook at it. Push a workflow with `runs-on: [self-hosted, mayfly]` to a repository the App is installed on, or copy the demo repository's smoke workflow and run `make smoke DEMO_REPO=you/your-repo` ([docs/demo-repo.md](docs/demo-repo.md)). Stop with `make compose-down`. Grafana is at <http://127.0.0.1:3000>. The step-by-step guide, with troubleshooting, is [docs/local-dev.md](docs/local-dev.md).

### On Azure

Needs Terraform and the Azure CLI. A one-time bootstrap creates the Terraform state storage and a Key Vault for the two secrets; after that:

```bash
cd infra/terraform
cp terraform.tfvars.example terraform.tfvars   # your address for SSH, the App ID
terraform apply
```

About 3 minutes, then cloud-init needs 3-5 more. The webhook URL is stable, so the App points at it once (`terraform output -raw webhook_url`). `terraform destroy` removes the host when done. The full guide, with costs, is [infra/README.md](infra/README.md).

## Documentation

| Read | For |
|---|---|
| [docs/design-overview.md](docs/design-overview.md) | Why Go, JIT runners, Docker first, the cache design, and what was left out |
| [docs/architecture.md](docs/architecture.md) | How a job flows through the code, package by package |
| [docs/threat-model.md](docs/threat-model.md) | What an attacker could do and what stops them |
| [docs/design-decisions.md](docs/design-decisions.md) | Every decision with its options and consequences |
| [docs/benchmarks.md](docs/benchmarks.md) | How the benchmarks run and every result |
| [docs/versioning.md](docs/versioning.md) | What 1.x keeps stable, and when a release is made |
| [docs/metrics.md](docs/metrics.md) | Prometheus metrics and the Grafana dashboard |
| [docs/local-dev.md](docs/local-dev.md), [infra/README.md](infra/README.md) | Running it locally and on Azure |
| [brief.md](brief.md) | The original goals and scope |

## Repository layout

```
cmd/
  mayfly/          entrypoint: receiver + provisioner in one process
  reaper/          entrypoint: cleans up leaked or stuck workers
  bench/           benchmark harness: runs the demo workflows, summarizes timings, serves the live UI
  setwebhook/      points the App's webhook at a URL
internal/
  config/          settings from MAYFLY_* environment variables
  receiver/        webhook handling, signature verification, dedupe
  provisioner/     job queue, warm pool and repository policy
  github/          GitHub App client (JWT, installation tokens, JIT config)
  worker/          worker interface
  worker/docker/   Docker backend over the Engine API, limits and capabilities
  reaper/          orphan detection and cleanup
  metrics/         Prometheus metrics
  bench/           benchmark schedule, timings, statistics and reports
  benchui/         live benchmark UI: run manager, job catalog, Mayfly version switch, SSE, htmx page
images/worker/     worker image: the official runner plus pre-installed toolchains
infra/             Terraform for the Azure host, Prometheus and Grafana config
bench/
  demo/            canonical copy of the demo repo the benchmarks run on
  results/         benchmark CSVs and summaries
  runners.json     runner types the benchmarks compare, and their labels
docs/              design, architecture, security, benchmarks and guides
```

Build and test with Go 1.23 or later: `go build ./...` and `make test`.

## Status

Milestones M0 to M5 are done: the core loop, reliability and the one-command deploy, observability and the baseline, startup optimizations, and caching. The latest release is [v0.5.0](https://github.com/TeddyBertrand/Mayfly/releases/tag/v0.5.0). M6 (hardening, docs and demo) is in progress: the threat model, worker limits and fork pull request protection are done.
