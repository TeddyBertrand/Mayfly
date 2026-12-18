# Design decisions

Each entry records one decision, the options considered and the consequences. Entries are numbered in order. A replaced decision is marked `superseded by NNN`, not deleted.

## 001. Binary layout: one binary, separate packages
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** Mayfly has three components (receiver, provisioner, reaper). The repo layout had to be fixed before any code exists. The brief targets a single-command deploy (`terraform apply`) on one small host, and M1 plans an in-process job queue (a channel) between receiver and provisioner.
- **Options considered:**
  - **A. One binary** (`cmd/mayfly`, logic in `internal/receiver`, `internal/provisioner`, `internal/reaper`): one file and one systemd service to deploy, and components talk through channels. Cannot scale or fail per component.
  - **B. Three binaries** (`cmd/receiver`, `cmd/provisioner`, `cmd/reaper`): independent scaling and failure isolation, but needs IPC or a broker between components and three services to install and supervise.
- **Decision:** A. One binary, with each component in its own `internal/` package behind clear boundaries.
- **Consequences:** Simpler deploy and a cheap, fast queue between receiver and provisioner. A crash in one component takes down the whole process, so shutdown and panic handling must be done carefully. Revisit if the components ever need to run on different hosts or scale independently; the package boundaries keep a later split cheap.

## 002. Develop locally first, cloud host later
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** Issue #5 asks for a cloud account, a cost alert and a dev host. M1 (receiver, provisioner, Docker worker) only needs Docker and a way for GitHub to reach the webhook endpoint, which a tunnel provides (M1 "Local dev guide with a tunnel"). The real host is built in M2 by Terraform, and the brief flags cloud cost overruns as a risk.
- **Options considered:**
  - **A. Develop locally first:** run Mayfly and its Docker workers on the owner's machine, exposed through a tunnel. Costs nothing and keeps iteration fast, but the cloud environment isn't tested until M2.
  - **B. Hetzner dev host now:** a small cloud server set up by hand. Gives a real environment early, but costs a few euros a month and produces a hand-built server that the M2 Terraform work replaces.
- **Decision:** A. Develop locally until the M2 Terraform issues.
- **Consequences:** No cloud spend during M0 and M1. Code must not assume a cloud host (paths, public IP); configuration comes from environment variables. The Hetzner project, cost alert and SSH key are created at the start of M2, before the first `terraform apply`. Revisit if local Docker can't reproduce something M1 needs, for example the network or resource limits of the target host.

## 003. Configuration from environment variables
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** Every component needs settings (listen address, GitHub App ID, secrets, limits). The same binary must run locally (decision 002) and on the Terraform-built host in M2 without code changes.
- **Options considered:**
  - **A. Environment variables, read with the standard library:** one small `config` package reads them once at startup and fails fast on missing or invalid values. No dependency, but parsing and validation are written by hand.
  - **B. A config library (`viper`, `envconfig`):** struct tags, files and flags for free. Adds a dependency and far more features than Mayfly needs.
- **Decision:** A. Environment variables, parsed by a `config` package in `internal/`, prefixed `MAYFLY_`.
- **Consequences:** Config follows the twelve-factor rule and maps directly to systemd `Environment=` lines and Terraform. Secrets are passed as file paths (e.g. `MAYFLY_APP_KEY_FILE`), not values, so they never appear in process listings or crash dumps. Revisit if config grows nested enough to need a file.

## 004. Structured logging with `log/slog`
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** Debugging a job's lifecycle across receiver, provisioner and reaper requires logs that can be filtered by fields such as job ID and delivery ID, and later shipped to the observability stack.
- **Options considered:**
  - **A. `log/slog` (standard library, Go 1.21+) with the JSON handler:** structured key/value output, no dependency. Slightly slower than specialised libraries.
  - **B. `zap` or `zerolog`:** faster and allocation-free, at the cost of a dependency. The speed only matters at volumes far above Mayfly's.
- **Decision:** A. `log/slog`, JSON to stdout, one logger created in `main` and passed to components.
- **Consequences:** Logs are machine-readable and can be correlated by `job_id` and `delivery_id`. Secrets and tokens must never be logged as attributes. Revisit only if logging shows up in a profile.

## 005. HTTP server on `net/http`
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** The receiver exposes a few endpoints (webhook, health check, metrics). Webhook signature verification (HMAC-SHA256) needs the exact raw request body.
- **Options considered:**
  - **A. Standard library `net/http`:** Go 1.22+ routing supports methods and path patterns (`POST /webhook`). No dependency, full control over body reading, but middleware is written by hand.
  - **B. A router or framework (`chi`, `gin`):** route groups and middleware helpers. Adds a dependency, and frameworks that bind or parse bodies make raw-body access easier to get wrong.
- **Decision:** A. `net/http` with `http.ServeMux`, explicit server timeouts and a request body size limit.
- **Consequences:** No dependency and a clear path from request to signature check. Small middleware (logging, panic recovery) is written in-house. Revisit if the API grows beyond a handful of routes.

## 006. GitHub API through raw REST
- **Date:** 2026-11-11
- **Status:** accepted
- **Context:** Mayfly calls about four GitHub endpoints: create an installation access token, `generate-jitconfig`, and list and delete self-hosted runners. It authenticates as a GitHub App: a short-lived JWT signed with the App's private key (RS256) is exchanged for an installation token that expires after one hour.
- **Options considered:**
  - **A. Raw REST on `net/http`:** a small client in `internal/`, JWT signed with `crypto/rsa`. No dependency and a fully explainable auth flow. Request/response types, token caching and refresh are written and tested by hand.
  - **B. `go-github` plus `ghinstallation`:** typed, maintained client with App auth and token refresh handled. Two dependencies, frequent major versions to track, and the auth flow is hidden.
- **Decision:** A. Raw REST with a hand-written App authentication.
- **Consequences:** The client stays small and every request is visible, which suits a project whose owner must explain it. Correctness of the JWT, token expiry and API error handling (rate limits, 4xx/5xx) is ours to test. Revisit if the number of endpoints grows well past a dozen.

## 007. Filter `workflow_job` events by runner label in the receiver
- **Date:** 2026-11-12
- **Status:** accepted
- **Context:** GitHub sends a `workflow_job` event for every job in the repositories where the App is installed, including jobs for GitHub-hosted runners (`runs-on: ubuntu-latest`). Without a filter, Mayfly would request a worker for jobs it must never run, and those workers would register and then sit idle until reaped, wasting money.
- **Options considered:**
  - **A. Filter in the receiver (#9):** accept a queued job only if its `labels` contain every label in `MAYFLY_RUNNER_LABELS` (comma-separated, default `mayfly`), compared case-insensitively as GitHub does. Other jobs get a 2xx and a log line. Decides "is this for us?" at the entry point, before any state or API call, at the cost of a little more logic in #9.
  - **B. Defer to the provisioner (#10/#12):** the receiver treats every queued job as ours, and the provisioner filters when it sets runner labels. Keeps #9 minimal, but puts the decision after dedupe and queueing, and leaves a window where wrong jobs flow through the pipeline.
- **Decision:** A. The receiver filters on `MAYFLY_RUNNER_LABELS`; `self-hosted` is not required, so `runs-on: mayfly` and `runs-on: [self-hosted, mayfly]` both match.
- **Consequences:** Only jobs Mayfly should run reach the deduper and the provisioner. The JIT runners created in #10 must register with at least these labels, or GitHub will not assign them the job. A job that asks for an extra label Mayfly's runners lack (e.g. `gpu`) still passes the filter and would wait unassigned; revisit by also checking that job labels are a subset of the runner's labels if that case appears.

## 008. Docker through the raw Engine API
- **Date:** 2026-11-12
- **Status:** accepted
- **Context:** The provisioner must create, start, wait for and remove one container per job (#11). The Docker daemon exposes a REST API on a Unix socket (`/var/run/docker.sock`); the CLI and the SDK are both clients of it.
- **Options considered:**
  - **A. Raw Engine API with `net/http` over the Unix socket:** no dependency, native contexts and timeouts, HTTP status plus JSON errors. About 150 lines to write and test by hand.
  - **B. Shell out to the `docker` CLI:** least code, but needs the binary installed, errors are stderr text to parse, and cancellation means killing a process.
  - **C. Official Go SDK (`github.com/docker/docker/client`):** typed and maintained, but a large dependency tree for five endpoints, and the flow is hidden.
- **Decision:** A. A small engine client in `internal/worker/docker`, with the API version pinned to `v1.44`.
- **Consequences:** Same approach as decision 006, so both external systems are plain, visible HTTP. The wait is registered with `condition=removed` before start, so a container removed by `AutoRemove` cannot be missed. Error handling and the pull progress stream are ours to test. Revisit if Mayfly needs many more Docker features (networks, volumes, exec).

## 009. Official runner image, pinned
- **Date:** 2026-11-12
- **Status:** accepted
- **Context:** Each worker container needs the GitHub Actions runner. M4 will add a pre-baked image with toolchains, so M1 only needs a working, trustworthy base.
- **Options considered:**
  - **A. `ghcr.io/actions/actions-runner`, pinned to an exact release:** maintained by GitHub, nothing to build. Contains only the runner and minimal tools.
  - **B. Own Dockerfile from `ubuntu` with the runner tarball:** full control over contents, but we track runner releases and checksums ourselves.
- **Decision:** A. `ghcr.io/actions/actions-runner:2.338.2`, overridable for M4. The JIT config is passed as `ACTIONS_RUNNER_INPUT_JITCONFIG`, not `--jitconfig`, so it never appears in the host's process list; this was checked against the real image.
- **Consequences:** No image to build or publish in M1, and M4's pre-baked image builds `FROM` it. The pin must be bumped by hand; GitHub stops accepting very old runner versions, so a stale pin eventually breaks job pickup. The runner exits 0 even when it fails, so the container exit code is logged but not used as a job result.

## 010. Releases from a `VERSION` file on push to `main`
- **Date:** 2026-11-12
- **Status:** accepted
- **Context:** `main` only moves when a milestone is merged from `dev`, so each milestone is a natural release. A release needs a version number, and something has to decide it on each push. Versions follow semver below 1.0: one minor version per milestone (M1 is v0.1.0), patch versions for fixes between milestones.
- **Options considered:**
  - **A. `VERSION` file:** the version is a line in the repo, bumped in the milestone PR. On each push to `main`, a workflow releases `v<VERSION>` if that tag does not exist yet. Automatic, reviewable, idempotent, no dependency.
  - **B. Tag-driven:** the owner pushes `v0.1.0` by hand and the workflow releases on the tag. Simple, but one manual step per release and easy to forget.
  - **C. release-please:** computes the version from commit types and opens a release PR. Fully derived, but adds a third-party action and bot commits typed `chore`, which the commit rules do not allow, and does not know the `refacto` type.
- **Decision:** A. A `VERSION` file and a release workflow on push to `main`, with a manual dry run.
- **Consequences:** Releasing a milestone means bumping `VERSION` in the `dev` to `main` PR; forgetting it publishes nothing, which is safe. A push to `main` without a bump is a no-op. The version is stamped into the binary at build time. Release notes come from GitHub's generated list of merged PRs. Revisit if releases need signing or container images.
- **Update (2026-11-30):** M6, the last milestone, ships as 1.0.0 rather than 0.6.0 (#199): the project is complete, and its configuration and Terraform variables are stable from here. Later fixes are patch versions, and a breaking change would need 2.0.0.
- **Update (2026-12-14), the 1.x contract (#212):** the contract, the meaning of each number and the deprecation rule are in [versioning.md](versioning.md). Two choices with the owner. **Default changes:** A, any change is a major release, simple to apply but forces 2.0.0 for a harmless tuning value; **B**, major only when an unchanged setup could break. Chosen: B. **Release rhythm:** A, one per milestone, which left 1.0.0 as the only release while `dev` gained the learned image; **B**, release each user-visible change once checked; C, publish automatically on every merge, which removes the owner's decision that something is ready. Chosen: B, with the same `VERSION` mechanics. Checked against `dev`: nothing covered is removed or renamed since 1.0.0, and tmpfs is off by default again (043). The reaper is stricter about an explicit `MAYFLY_WORKER_MAX_AGE`, which must now cover the worker timeout plus the pool idle time; that is a fix, noted in the release notes. The next release is 1.1.0.

## 011. Worker state kept in memory
- **Date:** 2026-11-13
- **Status:** accepted
- **Context:** #17 tracks each job's worker through `waiting`, `provisioning`, `ready`, `running`, `done` and `dropped` (see `docs/state-machine.md`), so that `in_progress` and `completed` events can update it and a cancelled job can stop its worker. That state has to live somewhere.
- **Options considered:**
  - **A. In memory:** a map from job ID to state, guarded by a mutex, inside the provisioner. No dependency, simple and fast. Lost on restart.
  - **B. SQLite or a state file:** survives a restart. Adds a dependency and on-disk state to manage, and does not help much, since a restarted process cannot reattach to running containers anyway.
- **Decision:** A. In-memory state, matching the in-memory deduper.
- **Consequences:** A restart forgets every job. Containers left behind are found by their `mayfly.job_id` label and removed by the reaper (#14), and stale runner registrations are deleted by #15. Revisit if Mayfly runs as several replicas, which would need shared state.

## 012. Orphaned workers detected by owner instance ID
- **Date:** 2026-11-13
- **Status:** accepted
- **Context:** #14 must remove workers nobody manages any more, including after the provisioner is killed mid-job. In that case the container keeps running and its runner stays online and busy on GitHub, so neither a max age nor a GitHub status check notices it. The reaper is a separate binary and needs a way to tell whether the process that started a worker is still alive.
- **Options considered:**
  - **A. Owner instance ID:** mayfly picks a random ID at boot, labels each container with it (`mayfly.owner`) and reports it on `/healthz`. The reaper removes containers whose owner is not the live instance. A restart is caught in one cycle; an unreachable owner only counts after several missed probes in a row. No dependency.
  - **B. Let it finish:** treat a crash as harmless, since the container ends with its job and `AutoRemove` cleans it up. Kind to the job, but leaves unmanaged workers and fails the acceptance criterion.
  - **C. Startup sweep:** mayfly removes every labelled container when it starts. Simple, but does nothing if mayfly never comes back.
  - **D. Lease file:** mayfly touches a file every few seconds. Ties both processes to a shared path and cannot tell a restarted process from the old one.
- **Decision:** A, combined with a max age (`MAYFLY_WORKER_MAX_AGE`, must exceed the worker timeout) and a GitHub check (registration gone, or runner offline after a grace period).
- **Consequences:** A job running when mayfly restarts is killed and fails on GitHub, so it must be rerun; that is the price of never leaving unmanaged workers. The reaper only removes on positive evidence: a GitHub error or a single missed probe keeps the worker for the next cycle. The reaper needs the GitHub App key, with the same permissions as the provisioner. Containers from versions before this decision have no owner label and are removed as orphans.

## 013. Stuck jobs are logged, not retried
- **Date:** 2026-11-13
- **Status:** accepted
- **Context:** #15 must handle a mayfly job stuck in `queued` with no worker, for example one that was in mayfly's in-memory queue when it crashed. The reaper is a separate process: it can see the job on GitHub, but it cannot put it back in mayfly's queue.
- **Options considered:**
  - **A. Log with a reason:** log the job ID, URL, age and a reason (`mayfly unreachable`, or `not picked up` when mayfly is up), once per job. No new moving parts.
  - **B. Redeliver the webhook:** ask GitHub to resend the original `queued` delivery, which then goes through the normal signed path. Needs a search through recent deliveries for the job, and the receiver's dedupe drops it if mayfly still remembers that delivery ID, so it only helps after a restart.
  - **C. Internal enqueue endpoint:** the reaper calls a mayfly endpoint to re-enqueue the job. Most direct, but adds an attack surface and a shared secret between the two processes.
- **Decision:** A. Retrying can be added once real runs show how often jobs get stuck and why.
- **Consequences:** A stuck job needs a human to rerun or redeliver it. The log line gives everything needed to do that. Detecting stuck jobs costs one listing of queued runs, plus one call per queued run, per repository and sweep.

## 014. Azure for Students host, created on demand
- **Date:** 2026-11-13
- **Status:** accepted (replaces the Hetzner assumption in decision 002 and the brief)
- **Context:** M2 needs a real host built by `terraform apply`. The owner has an Azure for Students subscription: $100 of credit for 12 months, no card, and a hard spending limit that disables resources when the credit runs out. Hetzner would cost real money (about €5 per month for the server, about €5 more for an S3 bucket to hold remote state). The host is only needed for benchmarks and CI-heavy sprints.
- **Options considered:**
  - **A. Hetzner, local state:** simplest resource model (server, firewall, SSH key), but paid and state lives on one laptop.
  - **B. Azure, always on:** free to the owner, but a 4 GB VM (about $30 per month) uses up the yearly credit in about three months.
  - **C. Azure, on demand:** the host exists only while in use. `terraform destroy` after each session, and `apply` rebuilds it in minutes. Default size is the free-tier `Standard_B2ats_v2`, with a bigger size passed as a variable on benchmark days.
- **Decision:** C. Terraform state lives in Azure Blob Storage (`azurerm` backend, with locking) in a storage account created once by an idempotent `az` script (`infra/bootstrap/bootstrap.sh`), so the state has no state of its own to lose. Locally, Terraform authenticates through the Azure CLI login; no service principal until CI runs Terraform.
- **Consequences:** More resources to manage than Hetzner (resource group, VNet, subnet, NSG, public IP, NIC, VM). The deploy must be fully reproducible, because the host is rebuilt often. Docker Compose is the deploy unit used locally day to day; Terraform only builds the host, and cloud-init runs the same Compose file there. The webhook URL changes with each new public IP unless it gets a DNS name. The Azure metadata service at 169.254.169.254 must be blocked for workers, like every internal range. Firecracker (stretch goal) needs nested virtualization, which B-series sizes lack. Revisit if the credit runs out or the subscription type changes.

## 015. Container packaging for the Compose deploy
- **Date:** 2026-11-13
- **Status:** accepted
- **Context:** #80 runs mayfly and the reaper with Docker Compose, locally and on the cloud host. Both are static Go binaries that need the host Docker socket, and the images must run as non-root and be published from the release workflow.
- **Options considered:**
  - **Base image:** `distroless/static` (CA certs, tzdata, a nonroot user, no shell), `scratch` (empty, certs and user added by hand), or `alpine` (shell for debugging, more attack surface).
  - **Image count:** one image holding both binaries, or one image per binary.
  - **Socket access:** add the container user to the host's docker group by GID, run as root, or put a socket proxy in front of the daemon.
  - **Publishing:** Docker's official GitHub Actions, or plain `docker buildx` commands in `run:` steps.
- **Decision:** `distroless/static`, one image with both binaries (Compose picks the command), `group_add` with the host docker GID from a `DOCKER_GID` variable, and Docker's official actions to push multi-arch images to GHCR.
- **Consequences:** No shell in the image, so debugging uses `docker debug` or the logs. mayfly and the reaper always ship at the same version. `DOCKER_GID` must be set per host (`getent group docker`), and cloud-init computes it. Socket access is still root-equivalent on the host: non-root limits what a bug in mayfly can do outside the API, not through it. Revisit with a socket proxy if mayfly ever runs untrusted input closer to the daemon.

## 016. Cloud host region, webhook TLS and worker egress
- **Date:** 2026-11-13
- **Status:** accepted
- **Context:** #19 builds the Azure host. The subscription policy allows five regions, but only `denmarkeast` offers B-series sizes to this subscription, with quota for `Basv2` (10 vCPU) and `BS` (4 vCPU) under a 6 vCPU regional cap; D v5 sizes have 0 quota. GitHub must reach the webhook from the internet, and workers run untrusted job code next to the host and Azure's internal endpoints.
- **Options considered:**
  - **Region:** `denmarkeast`, or `belgiumcentral` (only D v4, no free tier).
  - **Webhook transport:** HTTPS through Caddy with an automatic Let's Encrypt certificate for the public IP's Azure DNS name (ports 80 and 443), plain HTTP on 8080, or a cloudflared tunnel with no inbound port.
  - **Egress enforcement:** host `iptables` rules on the worker bridge, installed by a minimal cloud-init in #19, or deferred to #20. An NSG cannot tell container traffic from host traffic and never sees traffic to 169.254.169.254 or 168.63.129.16.
  - **SSH source address:** a `ssh_allowed_cidr` variable, or auto-detection through an external "what is my IP" service.
- **Decision:** `denmarkeast`; HTTPS through Caddy (added to the Compose deploy in #20); `iptables` rules in the `DOCKER-USER` and `INPUT` chains for the `mayfly-workers` bridge, applied by a systemd unit from cloud-init in #19; SSH allowed only from `ssh_allowed_cidr`.
- **Consequences:** The NSG opens 22 (one address), 80 and 443. The HMAC signature still authenticates deliveries; TLS adds confidentiality. Workers can reach the internet but not the host, the VNet, private ranges, link-local addresses (instance metadata) or the Azure wire server (168.63.129.16); DNS keeps working because Docker's embedded resolver forwards from the host namespace. The DNS name stays the same across rebuilds, so the App webhook URL is set once. Firecracker needs a D v5 quota request first. The SSH rule must be updated when the owner's IP changes.

## 017. Deploy secrets in Key Vault, read by the VM's managed identity
- **Date:** 2026-11-14
- **Status:** accepted
- **Context:** #20 starts the Compose deploy from cloud-init, which needs the webhook secret and the GitHub App private key on the host. The host is destroyed and rebuilt often (decision 014), and the secrets must never be committed, stored in Terraform state, or need re-entering for each rebuild.
- **Options considered:**
  - **A. Key Vault and managed identity:** a vault created once by `bootstrap.sh` next to the state storage; the owner uploads the secrets with `az keyvault secret set`; Terraform gives the VM a system-assigned identity and the `Key Vault Secrets User` role; cloud-init reads them with a token from the instance metadata service.
  - **B. Inline in custom_data:** Terraform reads local files into the cloud-init payload. Simplest, but the secrets land in the state and in the VM model, readable by anyone with read access to the VM.
  - **C. SSH push after apply:** a second command copies the files and starts Compose. Nothing extra in Azure, but `apply` alone no longer yields a working system.
- **Decision:** A. The vault uses Azure RBAC, 7-day soft delete and no purge protection, and lives in `mayfly-tfstate-rg`, outside the Terraform state, so `destroy` never deletes it.
- **Consequences:** No secret value passes through Terraform, the state or custom_data. The identity and its role assignment die with the VM. Cloud-init retries for up to 10 minutes because a new role assignment takes minutes to apply. The metadata service hands out tokens for that identity, so blocking 169.254.0.0/16 for workers (decision 016) is now required, not just good practice. Rotating a secret means updating the vault and restarting `mayfly.service` or rebuilding the host. The vault costs a few cents a month.

## 018. Ops endpoints on a separate listener
- **Date:** 2026-11-14
- **Status:** accepted
- **Context:** #93. One listener on `:8080` serves `POST /webhook`, which must be reachable from the internet, and `GET /healthz`, which hands out the instance ID the reaper relies on (decision 012). M3 adds `/metrics`, which reveals queue sizes, failure counts and timings. On the cloud host `:8080` sits behind Caddy (decision 016), so anything on that listener is public. `/healthz` also serves as the external reachability check in `scripts/dev.sh`, `scripts/compose-dev.sh` and `infra/README.md`.
- **Options considered:**
  - **A. Full split:** the webhook listener serves only `POST /webhook`; an ops listener (`MAYFLY_OPS_ADDR`) serves `/healthz` and later `/metrics`, and is never published. External checks send `GET /webhook` and expect 405 from mayfly, since Caddy and cloudflared answer 502 or 530 when mayfly is unreachable. The 405 check is less obvious than a 200 and needs a comment.
  - **B. Ops listener plus a public ping:** the ops listener as in A, and a bare public `GET /healthz` answering `ok` for external checks. Intuitive checks, but the public listener serves more than the webhook, and two endpoints share one name.
  - **C. One listener, filtered by the proxies:** Caddy and the tunnel forward only `/webhook`. No new port, but `:8080` is also published on the host, so keeping `/metrics` private would rest on proxy config instead of on what listens.
- **Decision:** A. `MAYFLY_OPS_ADDR` defaults to `127.0.0.1:8081`; Compose sets `:8081` so the reaper can reach it, and never publishes it. Port 9090 is avoided because it is Prometheus's own port.
- **Consequences:** The internet-facing port does one job, and the instance ID is no longer public. The container healthcheck and the reaper's `MAYFLY_HEALTH_URL` move to port 8081. Prometheus scrapes 8081 over the Compose network in M3, with nothing new opened. Local runs outside Docker keep ops endpoints on loopback by default. External checks read "405 from `GET /webhook`" as "mayfly answered", which the scripts and docs must explain.

## 019. Unit tests beside the code, end-to-end tests in `tests/`
- **Date:** 2026-11-14
- **Status:** accepted
- **Context:** #95. The owner wanted tests out of the source folders, as in a C++ `tests/` tree, to make the code easier to read. In Go, visibility is per package and a package is a directory: only a `_test.go` file in the same directory can declare the same package and reach unexported code. All test files in the repo were white-box tests of unexported code (the tracker, the payload parser, the Docker engine client).
- **Options considered:**
  - **A. Tests beside the code, readability in the editor:** `foo_test.go` next to `foo.go`, as every Go project does; the editor hides or folds test files (Zed `hidden_files`, VS Code file nesting). No code change, and the tree only looks clean in a configured editor.
  - **B. A `tests/` folder for end-to-end tests only:** tests that drive the system from outside, through exported APIs or the built binary, live in `tests/` behind an `e2e` build tag. Fits new black-box tests, not the existing unit tests.
  - **C. Every test in `tests/`:** matches the C++ habit, but every white-box test would have to be deleted or the code would have to export internals just for tests, which makes it harder to read, not easier. It also breaks the convention Go reviewers expect.
- **Decision:** A and B together. Unit tests stay beside the code; end-to-end tests go in `tests/` with `//go:build e2e`.
- **Consequences:** `go test ./...` stays fast and never runs e2e tests; they run with `go test -tags e2e ./tests/...`. A `make e2e` target and the `tests/` folder arrive with the first e2e test, since `go test ./tests/...` fails while the folder does not exist. Tests that need a real external system but test internals (`internal/github/live_test.go`, `internal/worker/docker/docker_test.go`) stay beside their code and skip themselves unless enabled. `internal/provisioner/handoff_test.go`, which wires the real receiver to the provisioner, is the first candidate to move to `tests/`. Rules in `docs/go-conventions.md`.

## 020. Prometheus metrics with `client_golang`, one ops listener per process
- **Date:** 2026-11-15
- **Status:** accepted
- **Context:** #21. M3 needs queue time, boot time, job duration, workers alive, jobs by result, retries and reaped workers, scraped by Prometheus and graphed in Grafana. These numbers back the baseline benchmark. Until now `go.mod` had no third-party dependencies. Mayfly and the reaper are separate processes in separate containers (decision 001 and `docs/components.md`), and only mayfly has an ops listener (decision 018).
- **Options considered (library):**
  - **A. `prometheus/client_golang`:** the reference Go client. Correct histograms, label escaping and thread safety, plus Go runtime and process metrics for free. Brings about eight indirect dependencies (protobuf, procfs, ...).
  - **B. Hand-written text exposition format:** no dependency and teaches the format, but histograms, escaping and concurrency would have to be right by hand, which reinvents a solved problem.
  - **C. OpenTelemetry SDK with a Prometheus exporter:** vendor-neutral and ready for traces, but far heavier, with more concepts (meter providers, readers, exporters) than one host needs.
- **Options considered (reaper metrics):**
  - **A. Its own ops listener:** the reaper serves `/metrics` and `/healthz` on `MAYFLY_REAPER_OPS_ADDR`, scraped like mayfly.
  - **B. Pushgateway:** made for short batch jobs; for a long-running process it keeps stale values after a crash and adds a service.
  - **C. Report through mayfly:** breaks the rule that the cleaner must not depend on the process that may have failed.
- **Decision:** A and A. `client_golang`, and a separate ops listener for the reaper.
- **Consequences:**
  - Metric names, units and buckets live in one package, `internal/metrics`, so they are defined once and documented in one table (`docs/metrics.md`). Each process builds its own registry (no global `prometheus.DefaultRegisterer`) and hands the metrics to its components, so tests use a fresh registry.
  - Queue time and job duration come from GitHub's timestamps (`created_at`, `started_at`, `completed_at`), so they match what the benchmark harness reads through the API and do not depend on the host clock. Boot time is measured on mayfly's own clock, from accepting the `queued` event to the `in_progress` event of its runner: the part of queue time Mayfly controls, which M4 sets out to shrink.
  - The reaper's ops listener defaults to `127.0.0.1:8082`, because `make dev` and `make reaper` run both processes on one host and mayfly already holds 8081. Compose sets `:8082`, and neither port is published.

## 021. Prometheus and Grafana in the Compose deploy, config shipped by cloud-init, anonymous read-only Grafana
- **Date:** 2026-11-15
- **Status:** accepted
- **Context:** #22. Prometheus and Grafana must start with the system and load their dashboard from the repo. Terraform ships only `compose.yaml` to the VM, embedded in cloud-init, and Azure caps cloud-init data at 64 KB; a Grafana dashboard is often 20-50 KB of JSON. Grafana needs some login model, and the default VM has 1 GB of RAM (decision 014).
- **Options considered (config delivery):**
  - **A. cloud-init writes the files, gzipped:** each file under `infra/observability/` lands at the same path under `/opt/mayfly`, compressed with Terraform's `base64gzip()`. `compose.yaml` bind-mounts them with the same relative paths locally and on the VM.
  - **B. Custom images with the config baked in:** a simple VM, but two more images to build and publish in the release workflow.
  - **C. Compose `configs:` with inline content:** no Terraform change, but a dashboard embedded in YAML is unreadable and hard to review.
- **Options considered (Grafana login):**
  - **A. Anonymous read-only, loopback only:** Grafana is published on `127.0.0.1:3000` only and reached on the VM through an SSH tunnel. Anonymous users are Viewers; no password to manage. Locally `.env` can raise the role to Editor to build dashboards.
  - **B. Admin password as a secret:** conventional, but a new secret across `bootstrap.sh`, Key Vault, cloud-init and `.env`, for a page nobody outside the host can reach.
- **Options considered (memory):**
  - **A. Always on:** what "come up with the system" asks. Prometheus is capped by retention and a memory limit; benchmarks already use the 4 GB size.
  - **B. An `observability` profile:** can be left off on 1 GB, but one more switch to explain.
- **Decision:** A, A and A.
- **Consequences:** Prometheus is never published; it scrapes `mayfly:8081` and `reaper:8082` over the Compose network (decisions 018 and 020). The Grafana login form is disabled, so the dashboard is changed in the repo, not in the UI; anyone with shell or SSH access to the host can see it, which is the same trust boundary as `docker compose logs`. Metrics live in a named volume and are lost when the VM is destroyed (decision 014), so screenshots and benchmark numbers must be captured before `terraform destroy`. A changed file under `infra/observability/` reaches the VM only on a new `terraform apply` that recreates it, as `compose.yaml` already does.

## 022. Pre-baked worker image: toolchains in the runner tool cache
- **Date:** 2026-11-25
- **Status:** accepted; the fixed toolchain list is superseded by 036
- **Context:** #27. Workers run the stock `actions-runner` image (decision 009, overridable with `MAYFLY_WORKER_IMAGE`) and start with an empty `_work/_tool`, so `setup-go` and `setup-node` download their toolchain on every job. The Azure baseline (`bench/results/2026-11-25-azure-*`) shows Mayfly's first step already near 10 s, but `go-build` totals 85 s against 46.5 s hosted, so the gap is in the steps and not in startup. The image must keep one job per worker with nothing shared between jobs, and must be reproducible with versioned tags.
- **Options considered:**
  - **A. Custom image `FROM` the runner image, toolchains and tools baked in:** pinned toolchains go into the tool cache and common tools are installed. Each worker gets a fresh copy of a read-only layer, so nothing is shared. A job that asks for a version that is not baked downloads it as before.
  - **B. Stock image plus a shared read-only tool-cache volume:** no image to build, but it is shared state between jobs and is populated outside the image, so it is less reproducible.
  - **C. Clone of the hosted `ubuntu-24.04` image:** any workflow works unchanged, but it is tens of GB, slow to build and pull, and far beyond what this project's jobs use.
- **Decision:** A, with a broad but bounded list chosen from the languages in the owner's repositories (TypeScript, Rust, Go, C++, C) and checked against GitHub's hosted-image software list. Starting list, to be adjusted: Go, Node (LTS and current), Rust stable with `clippy` and `rustfmt`, Python 3; `gcc`, `g++`, `clang`, `make`, `cmake`, `ninja`, `pkg-config`; `npm`, `pnpm`, `yarn`, `cargo`, `pip`; `git`, `curl`, `wget`, `jq`, `zip`, `unzip`, `tar`, `openssl`.
- **Consequences:**
  - Jobs that use a baked version skip the toolchain download. The image is a bet on common toolchains, not a promise that every job is faster; the long tail is left to the M5 cache and mirrors. Project packages (npm, Go modules, pip) and actions are not baked: they differ per repo and change with every lockfile.
  - Cost: the image is large (Rust and C++ toolchains), so size, build time and first-pull time are part of the result and are recorded in the benchmark next to the gain. The first pull on a fresh host is slower; the harness warm-up runs absorb it. Every baked toolchain must also be rebuilt and re-pinned when it ages.
  - The demo workloads only use Go and Node, so they cannot show a gain for Rust or C/C++. Proving that needs a Rust or C++ workload in `bench/demo`, which is a separate change.
  - Revisit if the image grows past what the host disk or pull time tolerates, or if the benchmark shows the download was not the main cost of the slow steps.
- **Update (2026-12-12), C compiler added (#244):** `build-essential`, `pkg-config` and `zstd` were in the starting list or on hosted runners but never installed, so `go test -race`, cgo and Rust linking failed on a worker while they passed hosted. The local image grows from 2.83 GB to 3.2 GB.

## 023. Worker image released with Mayfly, same version, contents in labels
- **Date:** 2026-11-25
- **Status:** accepted
- **Context:** #27. The worker image of decision 022 must be published with versioned tags. Decision 010 already releases `v<VERSION>` on push to `main` and publishes the Mayfly image once per tag. The worker image is much larger (about 2.8 GB) and its default name must not drift from what a release ships.
- **Options considered:**
  - **A. Same version as Mayfly, built by the release workflow:** `ghcr.io/teddybertrand/mayfly-worker:<VERSION>` and `:latest`, as a job next to the Mayfly image, under the same tag-exists check. One version to bump and one idempotent release. The tag does not show what is inside, and every release rebuilds and pushes the image.
  - **B. Its own tag from its contents** (for example `2.338.2-go1.27.4-node24.22.3`): self-describing, and it only changes with its contents. It needs a second release path and tag-exists check, a tag cannot capture the whole tool list without a revision suffix, and Mayfly still has to be told which tag to use.
  - **C. Immutable digest only:** exact and tamper-proof, but unreadable and copied into every config by hand or by tooling.
- **Decision:** A. The base runner version, the Go version and the Node version are recorded as image labels, so `docker inspect` shows what is inside without a second version scheme.
- **Consequences:**
  - The release workflow gets a worker image job for linux/amd64 and linux/arm64, with the same push condition as the Mayfly image (push to `main`, tag not yet existing), and Terraform's `mayfly_version` default keeps following `VERSION` as before. The default worker image can be derived from the binary's own version, as `main.version` is, so `DefaultWorkerImage` no longer needs a hand-synced tag; `MAYFLY_WORKER_IMAGE` still overrides it.
  - Costs: each release rebuilds and pushes about 2.8 GB (layer caching with `type=gha` softens it), and a toolchain bump needs a Mayfly release. The label values are build arguments, so they must stay equal to the pins in the Dockerfile.
  - Images are only pushed from `main`, so an Azure benchmark of the image alone has to wait for a release or for a manual publish path, such as a `workflow_dispatch` that pushes a pre-release tag. Decided later in decision 046.
  - Revisit if releases become frequent enough that the image size slows them down, or if toolchain bumps need to ship between Mayfly releases.

## 024. Default worker image derived from the binary's version
- **Date:** 2026-11-25
- **Status:** accepted
- **Context:** #27. Decision 023 publishes `mayfly-worker:<VERSION>` with each release, but `DefaultWorkerImage` was a hard-coded constant, so a release would keep using the stock runner image unless someone remembered to change it. The binary already knows its release version (`main.version`, stamped at build time, `dev` otherwise), and the registry has no `mayfly-worker:dev`.
- **Options considered:**
  - **A. Derive from the version, `dev` falls back to the stock runner:** a release defaults to `ghcr.io/teddybertrand/mayfly-worker:<version>`, a development build keeps `actions-runner`. No tag to sync by hand, and `make dev` needs no image build. A local run differs from production unless `MAYFLY_WORKER_IMAGE` is set.
  - **B. Derive from the version, `dev` uses `mayfly-worker:dev`:** dev and release behave the same, but `make dev` needs a 2.8 GB local build first and fails slowly at the first job when it is missing.
  - **C. Hard-coded constant bumped each release:** the smallest code, but a pin to sync by hand, which decision 023 set out to remove.
  - **D. No default, `MAYFLY_WORKER_IMAGE` required:** nothing implicit, but it breaks `make dev` and moves the same sync problem into Compose and Terraform.
- **Decision:** A. `MAYFLY_WORKER_IMAGE` still overrides everything, and the chosen image is logged at startup.
- **Consequences:**
  - Terraform's `mayfly_version` picks the Mayfly image and, through its binary, the worker image, so the two cannot drift.
  - A local `make dev` runs the stock image, without the baked toolchains, unless `MAYFLY_WORKER_IMAGE=mayfly-worker:dev` is set after `docker build`; the startup log shows which one is in use.
  - The `classic` runner in `compose.yaml` still uses the stock image, so "same image as Mayfly's workers" in `docs/benchmarks.md` no longer holds; whether `classic` moves to the baked image is decided with the benchmark (#31).
  - A new ghcr.io package is private by default, so the deploy host may need access to pull `mayfly-worker` before the first benchmark.

## 025. Warm pool of fully started runners, per configured repository
- **Date:** 2026-11-26
- **Status:** accepted
- **Context:** #28. The image benchmark (#31) left startup unchanged: queue 6-7 s and first step 9-10 s, against 3 s and 5.5 s hosted. About 4 s of boot (JIT call, container start, runner start and connection to GitHub) runs after the `queued` webhook, on the critical path. JIT configs are repository-scoped (`/repos/{repo}/actions/runners/generate-jitconfig`), and the owner is a user account, which has no account-level runners. GitHub, not Mayfly, assigns a queued job to an idle runner with matching labels. Each JIT runner takes one job and is then removed, which must hold for warm workers too.
- **Options considered:**
  - **A. Fully warm runners per repository:** keep N containers per configured repository that are JIT-registered, started and connected, waiting for a job. Takes the whole boot off the critical path. Needs a repository list, and idle runners cost memory and hold a live registration while they wait.
  - **B. Pre-started containers that register on claim:** start containers with no credential and hand them a JIT config on `queued`. Works for any repository with no credential waiting, but still pays the JIT call and the runner's start and connection, and needs a new handoff mechanism in the worker image.
  - **C. Banked JIT configs only:** pre-register runners and start the container on `queued`. Smallest change and no idle memory, but saves only the API call, and the unconnected registrations show as offline runners.
- **Decision:** A. The pooled repositories come from configuration. On `queued`, a repository with an idle warm runner gets no cold worker and its pool is refilled in the background; a repository without one falls back to the cold path, counted as a pool miss.
- **Consequences:**
  - One job per worker still holds by construction: a warm runner is an ordinary JIT runner, so it runs one job and is deregistered.
  - Mayfly cannot claim a runner, only account for GitHub's choice. Refills must count the warm runners actually idle (matched by runner name on `in_progress`, as the tracker already does) rather than trust a counter decremented on `queued`.
  - Costs: a new setting listing repositories, idle memory per warm runner on a small host, and a registration that lives as long as the runner idles. The idle timeout of #29 is therefore a security limit as well as a cost one, and the reaper must treat an idle warm runner as expected rather than stale.
  - Warm runners run outside the `MAYFLY_WORKERS` goroutines, since an idle one holding a slot would starve cold jobs. The host can therefore run up to `MAYFLY_WORKERS` cold workers, plus the idle pool, plus warm runners busy with jobs; a cap on the total is settled in #29.
  - The worker timeout counts from container start, so a warm runner's idle time uses up its `MAYFLY_WORKER_TIMEOUT` until #29 adds an idle timeout.
  - Revisit if the pooled repositories grow past what the host can keep idle, or if the benchmark shows the runner's connection was not the main cost of boot.

## 026. Warm pool sized by a fixed minimum and a total cap, idle runners rotated
- **Date:** 2026-11-26
- **Status:** accepted
- **Context:** #29. The pool of decision 025 refills after every claim and does not count busy warm runners, so a burst of queued jobs on one repository starts about one warm container per job, with no upper bound, on a 4 GB host. Its idle runners also use up `MAYFLY_WORKER_TIMEOUT` and keep a live registration for as long as they wait. The brief asks for little wasted capacity and tracks cost per job.
- **Options considered:**
  - **A. Fixed minimum, total cap, idle runners rotated:** keep `min` runners idle per repository, refill after a claim only while fewer than `max` warm runners (idle and busy) are alive, and retire a runner idle past a timeout, replacing it only to stay at `min`. Smallest change to the pool's accounting; after a burst the pool falls straight back to `min`.
  - **B. Minimum plus a demand-driven burst:** as A, but each pool miss raises the repository's idle target by one up to `max`, and runners above `min` that idle past the timeout are retired, so the target decays; `min` can be 0. Adapts to real use, at the cost of more state per repository and a less predictable pool.
  - **C. One global cap for cold and warm workers:** tightest host protection, but couples both paths, needs a fairness rule between them and a rewrite of the cold path's fixed goroutines.
- **Decision:** A. `MAYFLY_POOL_SIZE` stays the minimum (default 1), `MAYFLY_POOL_MAX` caps warm runners alive per repository (default twice the minimum, never below it), and `MAYFLY_POOL_IDLE_TIMEOUT` (default 30 minutes) retires idle runners. A job that finds the cap reached takes the cold path. A runner is retired by deleting its registration on GitHub first and stopping its container only once that succeeded, so GitHub cannot hand it a job while it is being stopped; a failed delete leaves the runner running.
- **Consequences:**
  - The host runs at most `MAYFLY_WORKERS` cold workers plus `MAYFLY_POOL_MAX` warm runners per pooled repository.
  - Rotation bounds how long an idle registration lives and keeps idle time far below the worker timeout, at the cost of one registration and container start per idle slot per timeout.
  - A burst larger than `max`, such as a wide matrix, still runs partly cold, and the pool keeps no memory of it. The retire path relies on GitHub refusing to delete a busy runner, to be confirmed against the real API.
  - Revisit with option B if the #31 benchmark or the pool-miss metric (#30) shows repeated bursts above the minimum.
- **Update (2026-12-11), M9 scope:** option B is planned without waiting for burst data (#215), since a container start is slow enough that a burst above the idle pool will miss; #220 measures the miss rate before and after. Option C is cut down to a startup check that the worst case fits the host's memory (#214); a runtime budget is built only if #220 shows an OOM.

## 027. Pool metrics: claim time apart from boot time, size read at scrape
- **Date:** 2026-11-26
- **Status:** accepted
- **Context:** #30. The dashboard needs pool size, claim latency and pool misses, and decision 026 relies on the miss metric to judge the pool's sizing. Warm claims were recorded in `mayfly_worker_boot_seconds`, mixed with cold starts, and pool size existed only in the pool's memory.
- **Options considered:**
  - **Claim latency, A. Its own histogram, boot time kept for cold starts:** buckets can go below 1 s, and each name means one thing. Boot time changes meaning, so older data is not directly comparable.
  - **Claim latency, B. A `path=warm|cold` label on boot time:** easy to compare and existing queries keep working, but both paths share buckets starting at 1, 2 and 5 s, and nothing boots on the warm path.
  - **Pool size, A. A custom collector reading the pool at each scrape:** the gauges cannot drift from the pool's state, at the cost of a little more code and a short lock of the pool per scrape.
  - **Pool size, B. Gauges updated at each state change:** the more familiar pattern, but registration, claim, retirement and exit all change the state, and one missed update leaves a wrong value until restart.
- **Decision:** A for both. Misses are counted by reason (`miss_empty`, `miss_max`, `miss_unresolved`), in the same counter as hits so the hit rate is one division.
- **Consequences:**
  - From this version, `mayfly_worker_boot_seconds` covers cold starts only, so its values before and after are not comparable when a pool is configured.
  - A hit is a reservation, not proof that a warm runner ran the job: GitHub chooses the runner, and a reservation can expire.
  - A job that missed and was then taken by a warm runner has no claim time, since nothing recorded when it started waiting for one.
  - `miss_max` points at the cap (`MAYFLY_POOL_MAX`). `miss_empty` points at refills slower than the arrival of jobs, which a higher `MAYFLY_POOL_SIZE` would absorb.

## 028. Existing cache server for `actions/cache`, with a patched runner
- **Date:** 2026-11-27
- **Status:** accepted
- **Context:** #32. `actions/cache` v4 speaks the v2 cache protocol (Twirp over HTTP) and finds its server through `ACTIONS_RESULTS_URL`. The runner sets that variable from the job message and overwrites any value set on the worker, so no option works through configuration alone. The brief wants workflows to run unchanged and caches isolated per repo and branch (#33).
- **Options considered:**
  - **A. An existing self-hosted server (falcondev `github-actions-cache-server`) and a runner patch in the worker image:** mature, speaks v1 and v2, workflows unchanged, little code to own. Adds a non-Go service, depends on a binary patch of the runner, and its isolation model must be checked for #33.
  - **B. A minimal v2 server written in Go inside Mayfly, with the same patch:** full ownership and isolation built in, but the most work, on a protocol GitHub does not document.
  - **C. A drop-in replacement action backed by S3 or MinIO:** no patch, but users must edit their workflows, and the caching built into `setup-*` actions still goes to GitHub.
  - **D. A shared cache volume mounted on the workers:** simplest and fastest, but does not serve `actions/cache`, and a shared writable volume lets any job poison the cache for all others.
- **Decision:** A, for its maturity. The runner patch lives in the worker image, pinned to the runner version the image ships.
- **Consequences:**
  - Workflows keep using `actions/cache` and `setup-*` caching unchanged.
  - Each runner upgrade must re-check the patch. The image build fails if the patch no longer applies, instead of silently caching on GitHub.
  - A new service joins the compose stack, with its storage on the host disk.
  - #33 depends on what the server can scope by. If it cannot isolate by repo and branch, wrap it or revisit B.
  - B stays an option for a later Mayfly version if the server limits isolation or the protocol changes faster than it follows.

## 029. Worker scratch directories on tmpfs, under one memory budget
- **Date:** 2026-11-27
- **Status:** accepted; the off-by-default choice is superseded by 043
- **Context:** #36. A worker lives for one job, so nothing it writes needs to reach the disk, yet the checkout, `node_modules`, build outputs and restored caches all go through overlayfs to the VM's small managed disk. The host has 4 GB of RAM, about 1.3 GB of it already used by the other services, and tmpfs pages count as memory.
- **Options considered:**
  - **Directories, A. `_work` and `/tmp` only:** what the issue names, the smallest memory cost, but the Go and npm caches that `actions/cache` restores into stay on disk.
  - **Directories, B. A plus `~/.cache/go-build`, `~/go/pkg/mod` and `~/.npm`:** covers where the cache restore, the compile and `npm ci` write, so the larger expected gain, at more memory per job.
  - **Size, A. One budget split across the mounts:** a job can never hold more than the budget in tmpfs, whatever directory fills up.
  - **Size, B. One limit per mount:** simpler to reason about per directory, but the sum can exceed what the host can spare.
- **Decision:** B for the directories, for the larger expected gain, and A for the size. Off unless a budget is configured (`MAYFLY_WORKER_TMPFS_SIZE`). The caches are mounted at `/mayfly/go-build`, `/mayfly/go-mod` and `/mayfly/npm`, with `GOCACHE`, `GOMODCACHE` and `npm_config_cache` pointing at them: mounting under `$HOME` would make Docker create root-owned parents such as `~/.cache` and `~/go` that the runner could no longer write to. `_work` gets two shares of the budget and each other mount one. `/opt/hostedtoolcache` is never mounted over, since a mount hides the toolchains baked into the image (decision 022).
- **Consequences:**
  - Disk I/O leaves the job's hot path; the gain must be measured, since the page cache already absorbs many writes.
  - Each job can hold up to the budget in RAM. A job that fills a mount fails with "no space left on device" instead of pushing the host out of memory.
  - Splitting the budget caps each directory at its share, so one directory can fill up while others are empty. Revisit the split if a workload hits it.
  - Idle warm runners cost nothing extra, since an empty tmpfs uses no memory.

## 030. Athens and Verdaccio as package proxies for workers
- **Date:** 2026-11-28
- **Status:** accepted
- **Context:** #35. A job whose `actions/cache` entry misses (new branch, changed lockfile, evicted entry) downloads every Go module and npm package from the internet again. A proxy on the host keeps everything it has served, across repositories and branches. #34 (registry mirror) was closed as not planned at the same time: workers have no Docker daemon (decision 015), so jobs never pull images.
- **Options considered:**
  - **A. Athens for Go and Verdaccio for npm, two Compose services:** standard tools, reached through the variables Go and npm already read (`GOPROXY`, `npm_config_registry`, and `pnpm_config_registry` because pnpm 12 ignores the npm one). Two more services: Athens used 18 MB and Verdaccio 144 MB in a local test.
  - **B. Athens only:** one service where most of the download time is, but npm stays on the internet, against what #35 asks.
  - **C. A generic HTTP caching proxy (Squid, nginx):** one service, but registries use HTTPS, so caching means intercepting TLS with a CA every worker trusts.
- **Decision:** A, behind one switch, like the cache server (decision 028). Athens also proxies the Go checksum database, so module verification keeps working.
- **Consequences:**
  - Cache misses and uncached workflows fetch modules and packages from the host after their first download.
  - Two more services hold memory (about 160 MB) and disk on the 4 GB host, and must be kept up to date.
  - Verdaccio's limit rose to 2g, with a 1536 MB Node heap, after pnpm 12's lockfile check (627 metadata documents at once) exhausted 512m (#281). The figures come from the issue's proposal, not a measured peak, and under that burst Verdaccio can take half of the host's RAM.
  - If a proxy is down, Go and npm fail instead of falling back to the internet, so jobs depend on it while the switch is on.
  - Workflows that set their own `GOPROXY` or registry bypass the proxies.

## 031. Host tag in runner names, checked by the benchmark
- **Date:** 2026-11-29
- **Status:** accepted
- **Context:** #177. In the first #37 run, the local dev Mayfly (stock runner image, warm pool on the demo repo) took about 70% of the Mayfly jobs meant for the Azure host. GitHub gives a job to any idle runner with matching labels, and both instances named runners `mayfly-warm-<hex>`, so the harness recorded a mix of two setups and nothing flagged it. The jobs API reports only the runner's name, so any check needs the name to say which host made it.
- **Options considered:**
  - **A. A host tag in runner names (`MAYFLY_HOST_TAG`), checked per row by `bench -host-tag`:** exact for every job, including an instance started mid-run. Small change in the provisioner and the harness; detects contamination instead of preventing it.
  - **B. A preflight list of the repo's online runners:** no Mayfly change, but still needs a naming rule to know which runners are expected, and misses an instance started after the check.
  - **C. A distinct label per host, used by the dispatch:** GitHub never routes to another host, but every demo workflow and bench command must carry the host's label, and the default labels stop working for benchmarks.
- **Decision:** A. The tag sits after the `mayfly-` prefix (`mayfly-azure-warm-a3f9c1`), which the reaper keeps matching. A Mayfly row from another runner is recorded as `foreign`, left out of the summary, and two in a row stop the run, as two timeouts do. Terraform sets `azure` by default; local stacks stay untagged.
- **Consequences:**
  - A benchmark run with `-host-tag` cannot silently mix two instances; the CSV keeps the foreign rows as evidence.
  - Without `-host-tag`, or with no tag on the host, nothing changes.
  - Contamination still costs time: the run stops, and the other instance has to be stopped before it is redone.
  - The reaper still matches every `mayfly-` runner, so one instance can remove another's offline registrations, as before.

## 032. Worker resource limits and a reduced capability set
- **Date:** 2026-11-29
- **Status:** accepted
- **Context:** #188 and #189, both found by the threat model (#38, boundary ③). The workflow's code runs as root inside the worker through passwordless `sudo`, as on GitHub-hosted runners. Workers had no memory, CPU or process limit, so one job could starve mayfly and the other services on the host, and they kept Docker's 14 default capabilities, so only the container runtime stood between a job and the host. Measured on the demo jobs: a peak of 417 MiB locally and 689 MB on Azure, and 68 processes. The host has 4 GB and 2 vCPUs for everything.
- **Options considered:**
  - **Memory:** 2g by default, 1g by default, or opt-in only.
  - **Processes:** 4096 or 1024 by default.
  - **CPU:** opt-in only, or a default of the host's CPUs minus half a core.
  - **Capabilities:** a fixed reduced set, the same set with a setting to add capabilities back, or `no-new-privileges` on top. `no-new-privileges` stops setuid binaries, so it breaks `sudo`.
- **Decision:** 2g of memory with swap turned off (`MemorySwap` equal to `Memory`), 4096 processes, CPU uncapped unless `MAYFLY_WORKER_CPUS` is set, each settable through `MAYFLY_WORKER_MEMORY` and `MAYFLY_WORKER_PIDS`. Capabilities: drop all, add back `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `SETUID`, `SETGID`, `KILL` and `AUDIT_WRITE`, fixed in code. That is the smallest set tested to keep `sudo`, `apt-get install`, Go and npm builds and tests working; without `KILL`, `sudo kill` fails, and without `AUDIT_WRITE`, `sudo` warns on every call.
- **Consequences:**
  - A runaway job is OOM-killed at 2g or gets `fork` errors at 4096 processes, and the host stays up: both were checked against the Docker API with the exact request Mayfly sends.
  - tmpfs pages count against the memory limit, so the config rejects a `MAYFLY_WORKER_TMPFS_SIZE` at or above `MAYFLY_WORKER_MEMORY`.
  - Jobs lose `NET_RAW`: `ping` fails, and so does raw-socket or ARP traffic toward other workers on the bridge. `MKNOD`, `SYS_CHROOT`, `SETFCAP`, `SETPCAP`, `FSETID` and `NET_BIND_SERVICE` are gone too, so a job cannot listen on a port below 1024.
  - A repository whose builds need more than 2g must raise `MAYFLY_WORKER_MEMORY`, within what the host can give.
  - Without a CPU cap, one job can still slow mayfly down, but not stop it; CPU starvation does not crash a process the way memory does.

## 033. Serve only private repositories that do not run fork pull request workflows
- **Date:** 2026-11-29
- **Status:** accepted
- **Context:** #39, boundary ④ of the threat model. A fork pull request lets someone outside the repository choose the code a worker runs. GitHub hands a queued job to any idle runner with matching labels, not to the runner created for it: a warm runner, or a JIT runner registered for another job, can take a fork's job. So refusing one job does not stop it from running; only refusing the whole repository does. In private repositories, GitHub runs no workflow from a fork pull request unless the owner turns on "Run workflows from fork pull requests".
- **Options considered:**
  - **A. Private repositories, plus a check of that setting:** read the repository's visibility and the setting through the API, cache the answer, and register no runner while either fails. Two calls per repository per minute; the App's Administration permission already covers the setting.
  - **B. Private repositories only, from the webhook:** no API call, but trusts that the setting stays at GitHub's default.
  - **C. A per-job check of the run's head repository:** works for public repositories, but leaks whenever any Mayfly runner is idle, so it is no protection on its own.
- **Decision:** A. The check runs before every runner registration, cold or warm, and every pool sweep refreshes it for pooled repositories. A refused repository gets no new runner, and its idle warm runners are retired at once. The verdict is cached for one minute. If the policy cannot be read, the repository is refused: Mayfly fails closed.
- **Consequences:**
  - Public and internal repositories are never served, whoever opens the pull requests.
  - Turning on fork pull request workflows in a private repository stops Mayfly within about 90 seconds (the one-minute cache plus a 30s pool sweep). In that window, an idle warm runner registered before the change can still take a fork's job.
  - A refused job stays queued on GitHub until another runner takes it or GitHub cancels it after 24h. It is logged as `job refused` and counted under `stage="policy"` in `mayfly_provision_failures_total`.
  - A GitHub outage on the policy endpoints delays jobs instead of letting them through.

## 034. Host price as a metric, cost per job summed over the host's up time
- **Date:** 2026-11-29
- **Status:** accepted
- **Context:** #41 asks for infrastructure cost divided by jobs run, on the dashboard, with a configurable hourly price. The host exists only while it is in use (decision 014), so the cost has to count the hours it was up, not the hours on the dashboard's clock. A `Standard_B2als_v2` on Linux costs about $0.039-0.043 per hour pay as you go in nearby European regions on 2026-11-29; Denmark East is not listed in Azure's public price API for it.
- **Options considered:**
  - **A. An environment variable exported as a gauge:** `MAYFLY_HOST_HOURLY_PRICE`, set by Terraform next to the VM size. Prometheus keeps it over time, so a changed price leaves past costs right.
  - **B. A Grafana dashboard variable:** no code, but the price lives in the dashboard instead of the deploy and has no history.
- **Decision:** A. mayfly exports `mayfly_host_hourly_price_dollars` when the price is set. The Cost row computes the host cost as `sum_over_time` of the price times the 15s scrape interval over 3600, which multiplies each sample's price by the time it covers, and divides it by `increase(mayfly_jobs_total)` for the cost per job. Terraform's `host_hourly_price` defaults to 0.04.
- **Consequences:**
  - The cost counts only time when mayfly was up and scraped: a destroyed host costs nothing in the panel, as in the bill.
  - The panel covers the VM only. The disk, the public IP and the bandwidth are left out unless the price is raised to include them.
  - Prometheus keeps its data on the host, so the history goes with it when the host is destroyed.
  - The 15s in the queries must follow `scrape_interval` in `prometheus.yml` if it changes.
  - With no completed job in the range, the cost per job shows no data instead of an infinite or zero figure.

## 035. Serve a listed public repository only while it holds every outside contributor's workflow
- **Date:** 2026-11-30
- **Status:** accepted
- **Context:** #43 runs this project's own CI on Mayfly, but the Mayfly repository is public, and decision 033 refuses public repositories: a fork pull request runs its own copy of the workflow, so a stranger could set `runs-on: [self-hosted, mayfly]` and get code onto the host. A public repository has a setting that holds workflows from forks until a maintainer approves them; at its strictest, `all_external_contributors`, every outside contributor waits. The host also exists only on demand, so CI pointed at it would wait whenever it is down.
- **Options considered:**
  - **A. An allowlist of public repositories, checked against that setting:** a listed repository is served only while its approval policy is `all_external_contributors`, read with the rest of the repository policy and failing closed. CI picks its runner from a repository variable, so it falls back to a hosted runner when the variable is unset.
  - **B. Drop #43:** self-hosting a public repository's CI contradicts the threat model, so leave it out. The cleanest security story, and no CI on Mayfly.
  - **C. A private mirror repository:** pushes of `main` and `dev` run the same CI on Mayfly in a private copy. Decision 033 stays as it is, but pull requests on the real repository do not run there.
- **Decision:** A, with `MAYFLY_TRUSTED_PUBLIC_REPOS` (Terraform `trusted_public_repos`, empty by default). An unlisted public repository is refused as before. `ci.yml` runs on `fromJSON(vars.CI_RUNNER || '"ubuntu-24.04"')`; `release.yml` stays on hosted runners, since it builds images with Docker and workers have no daemon. The worker image gains `make`, which the CI runs.
- **Consequences:**
  - No fork's code runs on Mayfly before a maintainer clicks "Approve and run". An approval given by mistake runs that code on the host, within the limits of decisions 016 and 032: an accepted risk.
  - Loosening the setting refuses the repository within the policy cache's minute, and idle warm runners are retired, as in decision 033.
  - The GitHub App must be installed on the public repository, which gives Mayfly's key Administration access there too ([github-app.md](github-app.md)).
  - Setting `CI_RUNNER` while no host is up leaves CI queued; unset, CI runs on hosted runners as before.

## 036. Learned worker image: toolchains, apt packages and actions observed in jobs, rebaked on the host
- **Date:** 2026-12-04
- **Status:** accepted; the source of action names is superseded by 039, and the scope (one image per host) by 042. With tmpfs on by default (043), the line "with `_work` on tmpfs no action is learned" below no longer applies
- **Context:** Decision 022 planned a broad toolchain list, but the worker image ships only Go and Node, the two languages the benchmark workloads use. A job on any other toolchain (Python, Java, Rust...) downloads it in every job, about 30 s as `setup-go` did in the baseline, so Mayfly's speed advantage holds only for the workloads it was tuned for. Jobs also install apt packages through `sudo` (decision 032) and download every action they use, which accounts for part of `Set up job` (2 s on Mayfly against 1 s hosted). Runner 2.338.2 reads action archives from `ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE` (`<owner>_<repo>/<sha>.tar.gz`), keyed by the SHA GitHub resolves for the job, as hosted runners do. Baking everything, as hosted runners do, makes the image tens of GB. Workers run with `AutoRemove`, so today nothing about a finished job's filesystem can be read. Workers must stay isolated: nothing a job writes may reach a later job.
- **Options considered:**
  - **Detection.** A: turn off `AutoRemove`, wait for the container to stop, read `GET /containers/{id}/changes` and keep the tool cache's `<tool>/<version>/<arch>.complete` markers, then remove it; exact and outside the job, but changes the container lifecycle. B: a runner job-completed hook lists the tool cache; runs inside the job and has no channel back to Mayfly. C: parse `setup-*` inputs in workflow files; could learn before the first job, but fragile with matrices, version files and ranges, and needs `contents:read`.
  - **Scope.** A: one image per host, the union of all repositories' toolchains, one pool; a repository pays for the others' toolchains in size. B: one image per repository; smaller, but one image and one pool per repository and no shared learning.
  - **Persistence across host rebuilds.** A: a seed list in configuration, baked at deploy, plus learning stored on a host volume; a rebuild loses what was not copied into the seed. B: the learned list in an Azure Storage blob through the managed identity; nothing lost, one more resource and storage code. C: nothing; relearn after every deploy.
  - **Action names.** A: the `_work/_actions/<owner>/<repo>/<ref>.completed` markers of the stopped container, with the ref resolved to a SHA at bake time; independent of log formats, but `_work` is gone when it is on tmpfs (decision 029). B: the runner's `_diag` logs, which carry the SHA and survive tmpfs, but tie Mayfly to the runner's log format.
  - **Action scope.** The image is shared by every repository on the host, so a baked private action is readable by all their jobs. A: public actions only. B: public and private by default. C: public by default, private behind an operator setting.
  - **apt packages.** A: packages installed explicitly, read from `/var/lib/dpkg/status` minus those marked auto-installed in `/var/lib/apt/extended_states`; dependencies follow at bake time. B: every new package, dependencies included; a longer list that pins dependencies which may change.
  - **Rebake trigger.** A: debounced, once no entry was added for a quiet period and no job runs, one build at a time, with toolchains unused for some days dropped. B: right after each new entry; fastest gain, but competes with jobs for the host's CPUs. C: nightly; predictable, but the first day of a new toolchain stays slow.
- **Decision:** Detection A, scope A, persistence A, action names A, action scope C, apt A, trigger A. The current image (Go and Node) stays the base, and the learned image is built `FROM` it through the Engine API (`POST /build`), with no new dependency. Mayfly learns names only, never bytes: no file written by a job goes into the image. A learned entry is accepted only for an allowlisted tool and a version listed in that tool's official manifest. The bake downloads each toolchain from its official source and verifies its checksum where the source publishes one (Go, Node); for Python, `actions/python-versions` publishes none, so trust rests on the same HTTPS source `setup-python` uses. apt packages are installed at bake time from the base image's own sources only, so a package from a source a job added (a PPA, a vendor repository) does not resolve and is dropped; the Ubuntu archive is GPG-signed. Actions are fetched by SHA from GitHub into the archive cache, and the runner uses an entry only when its SHA is the one GitHub resolved for the job. Private actions were to be learned only when the operator turns on a setting; that setting was dropped, so only public actions are baked (see the update of decision 042).
- **Consequences:**
  - Only the first job on a new toolchain, package or action pays the download, plus the wait until the next bake; later jobs find it in the tool cache, and the image holds only what jobs use.
  - Workers are no longer auto-removed: Mayfly waits for the stop, reads the changes, then removes the container. A crash in between leaves a stopped container, which the reaper removes by owner instance ID (decision 012).
  - The learned image is local to the host and differs from the released `mayfly-worker:<VERSION>` (decision 023), so its tag records the base version and a hash of the toolchain list, and the list is kept as an image label.
  - Warm runners on the previous image are retired and replaced through the pool's rotation (decision 026).
  - Costs: build time and disk on the host, an allowlist and manifest lookups to maintain per tool, and a learned list lost on rebuild unless copied into the seed. The quiet period, the eviction age and the allowlist are settled in implementation.
  - A moved tag (`v4` pointing to a new commit) is a miss until the next bake, never a wrong action. With `_work` on tmpfs no action is learned, an accepted limit since tmpfs is off by default.
  - Jobs still run `apt-get update`, which downloads the package indexes every time, so a learned package saves the install, not the update; the gain is to be measured.
  - Only names with a verifiable source are learned. Project packages stay with `actions/cache` and the proxies (decisions 028, 030), and downloads in scripts (`curl | sh`, installers into the home directory) are not covered, since only their bytes could be copied. Docker images are out of reach while workers have no daemon.
  - Revisit with persistence B if redeploys keep losing learned entries, and with detection C if first-job latency matters more than accuracy.
- **Update (2026-12-10), the toolchain list:** choices made with the owner while building it:
  - **Go, Node and Python, stable versions only.** GitHub publishes one `versions-manifest.json` format for all three, so one lookup covers them. Other tools in the tool cache are logged, which shows what to add next. Copying any tool's files behind an opt-in "trust all" setting was the other option: no code per tool, but one compromised dependency in one job could tamper with every later job. Left for later, with its own decision.
  - **The manifest is checked at bake time, not when learning.** Learning checks the tool and a strict version format without any network call; the bake needs the manifest anyway to find the download, and skips a version it does not list.
  - **A JSON file on a named volume, at most 20 toolchains,** since each takes a few hundred MB on a 32 GB disk.
  - **Open:** a toolchain already in the image leaves no change behind when a job uses it, so `last_seen` is the last install, not the last use. Dropping unused entries needs another signal, to settle with the bake.
- **Update (2026-12-10), the image build (#228):** choices made with the owner while building it:
  - **Download inside the build.** Mayfly looks up the official URL and checksum, then generates a Dockerfile (`FROM` the base, one `RUN` per toolchain with `curl`, `sha256sum -c` and `tar`) and sends it to `POST /build` as a one-file context. No archive passes through Mayfly, and an older toolchain's layer is reused from the build cache. The alternative, downloading and verifying in Go and sending the bytes in the context, builds offline and tests easier, but Mayfly would hold hundreds of MB per toolchain. A build needs internet access.
  - **Official sites for Go and Node, which supersedes the one-manifest lookup above.** GitHub's `versions-manifest.json` carries no checksum for any tool, and its Go and Node archives are GitHub's repackaged builds. Go is read from the feed at `go.dev` and Node from `SHASUMS256.txt` at `nodejs.org`, both with sha256, as `images/worker/Dockerfile` already does. Only Python uses the manifest (its `setup.sh` lays out the tool cache and writes the marker), with no checksum, so its trust is HTTPS to GitHub, as for `setup-python`. One source file per tool in `internal/learn/source`.
  - **Only validated values reach the Dockerfile.** The tool allowlist and strict version format of learning, a sha256 pattern, a plain-reference check on the base image, and a download URL that must be `https` and start with the tool's official base. A value that fails is an error, never a quoted string.
  - **The tag is the base version plus a hash of the whole Dockerfile** (`mayfly-worker-learned:<base tag>-<12 hex>`), so it changes with the base, the list, a URL or a checksum, and building the same list again finds the image and builds nothing. The list and base are also image labels.
  - **A lookup failure aborts the build; a version the source does not list is skipped** and logged, so an outage never produces an image missing a toolchain. Entries of another architecture than the host's are ignored.
  - **Not in this step:** the rebake trigger, the pool moving to the new image, apt packages and actions.
- **Update (2026-12-10), the rebake trigger (#230):** choices made with the owner, which refine the trigger of the decision above:
  - **Quiet period, no "no job runs" condition.** The loop builds once at startup (a restart must not leave workers on the base image), then after `MAYFLY_LEARNED_QUIET` (default 5 minutes, `0` turns rebuilding off) without a newly learned toolchain. Waiting for an empty host would need a busy-job count from the provisioner, and a busy host could postpone the build for long. The cost is that a build can overlap jobs and compete for CPU and disk.
  - **Only a changed list rebuilds.** The store signals only when a toolchain is new, and the tag is a hash of the Dockerfile, so seeing a known toolchain again, or a rebuild with the same list, builds nothing.
  - **New workers switch at once; warm runners rotate.** `Backend.SetImage` changes the image of workers created afterwards, and runners already on the previous image leave through the idle timeout (decision 026). If the learned image is missing (removed by hand or pruned), workers fall back to the configured image instead of failing on a pull of a local-only tag.
  - **Superseded images are removed, not aged out.** After each build, and hourly, every `mayfly-worker-learned` image except the current one is removed; one a container still uses answers 409 and is kept for the next pass. This is stateless, so it also cleans up after a restart. Two Mayfly instances sharing one Docker daemon would remove each other's images, which is not supported.
  - **A failed build keeps the previous image** and is retried after 10 minutes, or earlier when a new toolchain is learned.
  - **Dropping unused toolchains is deferred.** A baked toolchain used by a job leaves no change behind, so `last_seen` is the last install, not the last use. Evicting after a few days would drop toolchains still in use, relearn them and rebuild in a loop. It needs a real "last used" signal first, for example from the job-completed hook of decision 039.
- **Update (2026-12-10), apt packages and actions (#232):** choices made with the owner while building them:
  - **apt packages come from `/var/log/apt/history.log`, not from `dpkg/status` minus a baseline.** The status file lists everything installed, including what the base image already holds, so reading it would need a second read of the base image to subtract it. Each block of the history log has a start time and an `Install:` line where dependencies carry `automatic`, so Mayfly keeps the explicit packages of blocks that started after the worker did and needs no baseline. A plain `dpkg -i` never appears there, which is fine: only the signed archive is a source Mayfly accepts. `dpkg.log` was the other option, but it cannot tell explicit packages from dependencies.
  - **A package name must match the Debian format**, at most 100 are kept and one job teaches at most 50, since the job writes the log. The build installs them in one layer, after `apt-get update`, keeping only those `apt-cache show` finds in the base image's own sources, so a package from a repository a job added is skipped with a log line. Versions are not pinned: the tag hashes the package names, not their versions, so an upstream update is picked up at the next build that changes the list.
  - **Action names come from the job-completed hook of decision 039**, a script in the worker image that lists `_work/_actions/<owner>/<repo>/<ref>.completed` into `/var/lib/mayfly/actions`. Mayfly reads that file from the stopped container and parses each line strictly (owner, repository and ref formats, no `..`, at most 50 per job, 100 kept). Only a worker image built from this version has the hook, so a host on an older worker image learns toolchains and packages but no actions.
  - **Public actions only, found without a credential.** At build time the ref is resolved to a commit through the GitHub API with no token (a private repository answers 404 and is left out), then the archive is downloaded from `codeload.github.com` into `/opt/actionarchivecache/<owner>_<repo>/<sha>.tar.gz`, which the worker image points `ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE` at. The private-action operator setting of this decision is not built yet. A ref that already is a commit SHA needs no lookup, and other lookups are kept for 6 hours because the anonymous API allows 60 calls an hour. A rate limit or outage aborts the build like any failed lookup; a failed download of one archive only leaves that action out.
  - **No checksum exists for an action archive**, so trust rests on HTTPS to GitHub and on the runner using an entry only when its SHA is the one GitHub resolved for the job. A moved tag is a miss until the next build, never a wrong action.
  - **Not verified against a live job yet:** that runner 2.338.2 reads these archives, and the hook's extra step. The image content is tested on a real daemon; the runner side is checked by the benchmark (#220).
- **Update (2026-12-10), the seed list is dropped:** persistence A planned a seed list in configuration, baked on a fresh host. The learned list lives on a named volume that survives restarts and upgrades, so a seed only helps after a host is recreated, which this project rarely does. A recreated host relearns, as in option C. Revisit if redeploys keep losing the list (persistence B) or a benchmark needs a warm fresh host.
- **Update (2026-12-10), eviction by last use (#233):** settles the "dropping unused toolchains is deferred" point above. Options for the use signal: **A.** the job-completed hook of decision 039 also reports the toolchains a job used; **B.** evict on `last_seen` as it is, which drops a toolchain used daily after its last install, relearns it and rebakes in a loop; **C.** file access times on the tool cache, which `stat` and `relatime` mounts do not keep reliably; **D.** age out actions only, which leaves the largest disk cost unbounded. Chosen with the owner: A.
  - **Toolchains.** The runner runs the hook through its script handler, which prepends every directory a step added with `core.addPath` to the hook's `PATH` (checked in runner 2.338.2's source). `setup-go`, `setup-node` and `setup-python` add the tool cache entry they selected, and the image's own `PATH` holds none, so a `/opt/hostedtoolcache/<tool>/<version>/<arch>` entry in the hook's `PATH` means the job used it, baked or not. The hook writes these to a second file; Mayfly parses each line with the same strict format and allowlist as the markers, so a job forging a `PATH` can at worst keep a real toolchain alive. `GITHUB_PATH` files were rejected as a source: the runner deletes each step's file when the next step starts.
  - **Actions** already refresh `last_seen` on every use, because the hook lists them every job. **apt packages** have no use signal (apt logs nothing when a package is already installed), so they are never evicted by age; the existing cap still drops the least recently installed.
  - **The eviction pass** runs at startup and then hourly, drops toolchains and actions whose `last_seen` is older than `MAYFLY_LEARNED_EVICT_AFTER` (default 72h, `0` turns eviction off), and wakes the rebaker, so the next bake omits them after the usual quiet period.
  - **Old worker images.** A worker image without the toolchain report would make every toolchain look unused. The toolchain clock therefore starts only once a report has been seen, and entries get `last_seen = now` at that moment.
  - **Not verified against a live job yet:** that the hook's `PATH` holds the tool cache entries on a real run; the runner side is checked by the benchmark (#220).
- **Update (2026-12-17), Rust toolchains (#246):** Rust is installed by `rustup` outside the tool cache, so it leaves no marker. Options for how to learn it: **A.** from the hook's report of `rustup`'s default toolchain, which also keeps it from eviction; **B.** from new toolchain folders in the finished container, which would also catch a project that only has `rust-toolchain.toml`, but such a job leaves no default, so the toolchain would be evicted and learned again in a loop. Chosen with the owner: A. Tested with `rustup` 1.29.3 first:
  - **The channel is baked under the name the job asks for.** A toolchain installed as `1.100.1` is downloaded again by a job asking for `stable`, and the reverse. `stable` and `X.Y.Z` are learned; nightly and beta are not.
  - **A new stable release changes the image.** The build looks up the current version and asserts it in the Dockerfile, so the text, and the tag, change with a release. It is picked up at the next rebuild of that repository, not on the day of the release.
  - **A default is set in the image** (changed by #275): `stable` if baked, else the newest. The image first set none, so that a default after a job meant the job selected it, but then `cargo` was on `PATH` and unusable: a job building Rust with no setup step, which passed before Rust was learned, failed. The options were: keep Rust off `PATH` (jobs see it only when they ask); set a default, as hosted runners do (the owner's choice); or stop learning Rust for 1.2.0.
  - **Use is what keeps a toolchain** (#275): the hook reports the default only if the job changed it or `cargo` did real work, which leaves `~/.cargo/.package-cache` (checked: `cargo --version` leaves nothing). Unused toolchains are still evicted. A job that calls only `rustc`, or moves `CARGO_HOME`, is not counted; one using another toolchain through `rust-toolchain.toml` counts for the default.
  - **`rustup` runs as the runner user** in the build, so no `chown` copies the files into a second layer.
  - **Limits:** a toolchain chosen only by `rust-toolchain.toml` or a directory override is not learned, components and extra targets are still downloaded by the job, and each toolchain takes several hundred MB.

## 037. Draw the benchmark page's charts as SVG from Go templates
- **Date:** 2026-12-07
- **Status:** superseded by 038, then removed with it when the benchmark website moved to the MayflyBench repository (#256)
- **Context:** #210 adds `bench report`, which turns the CSVs in `bench/results` into one static HTML page published with GitHub Pages. The page shows, for each run, the median and range of job time per workflow and runner, and the history from the baseline to the latest stack: a few dozen numbers in small groups. The issue rules out a framework and another repository, and every part must stay explainable.
- **Options considered:**
  - **A. Hand-written SVG from `html/template`:** Go computes each bar and whisker position and writes the SVG elements into the page. No dependency and no JavaScript, and the scale math is tested in Go, but axes, labels and whiskers are code to write and tooltips are limited to SVG `<title>`.
  - **B. A JS chart library such as Chart.js:** Go embeds the numbers as JSON and the library draws them. The least drawing code, with tooltips and legends, but a third-party script, from a CDN or vendored, on a static page, and charts that Go tests cannot check.
  - **C. Tables with CSS bars:** each median cell holds a bar sized by its value. The least code and every number readable, but no good way to show the range.
- **Decision:** A. Each run gets horizontal bars, one per workflow and runner, with a min-max whisker and the median as a label. The history stays a table, with CSS bars as in C. The words the CSVs lack (each run's section, setup, name and history column, and the CSVs left out) come from a hand-written `bench/results/runs.json`, rather than from parsing `docs/benchmarks.md` or from file names, and `bench report` refuses a CSV listed in neither part.
- **Consequences:**
  - The page has no dependency and no script, so it keeps working as long as the CSVs exist.
  - The scale and layout code is ours to maintain; a new chart kind, such as a time series for #207's burst runs, means writing it too.
  - Revisit if a later benchmark needs interactive charts, for example zooming into hundreds of points.

## 038. A local live benchmark UI: Server-Sent Events, htmx and Go-drawn SVG
- **Date:** 2026-12-08
- **Status:** superseded: the benchmark website moved to the MayflyBench repository and `bench serve` was removed (#256)
- **Context:** #210 was first built as a static results page (decision 037), but the goal is a tool: start a benchmark from a browser and watch each job land as it finishes, instead of reading log lines for up to 1h30. The harness already calls an `emit` callback after every job, so the server only has to forward those records to the browser and redraw the charts. The server holds a GitHub token that can dispatch workflows.
- **Options considered:**
  - **Push: Server-Sent Events (SSE).** One long HTTP response the server writes an event into per job; one-way, standard library only, the browser reconnects by itself. **WebSocket:** two-way, but needs a library for what SSE plus ordinary form posts already cover. **Polling:** simplest, but late updates and wasted requests.
  - **UI: htmx with SVG drawn by Go.** The server renders each update as an HTML fragment, reusing the chart code of 037, and htmx swaps it into the page. **Vanilla JS with Chart.js:** smoother charts, but the chart logic moves to JavaScript that Go tests cannot reach. **A React/Vite app:** the most flexible, and a second toolchain to build and explain.
- **Decision:** SSE and htmx with Go-drawn SVG, as `bench serve`. htmx and its SSE extension are vendored into the binary with `go:embed`, so the page loads nothing from a CDN. One run at a time; stopping a run cancels its context and the workflow run in flight on GitHub, and the CSV keeps what was measured. Past runs are read from `bench/results`, named from `runs.json` when listed there. The static page, its Pages workflow and `bench report` are dropped; the `runs.json` check stays as a test.
- **Consequences:**
  - The server listens on `127.0.0.1` only and refuses a request whose `Host` is not its own address or whose `Origin` is another site's. Without that, any page open in the browser could post to the local port and spend the token (cross-site request forgery), or reach it through a domain that resolves to 127.0.0.1 (DNS rebinding).
  - It can also run always on, as the Compose `bench` profile on `127.0.0.1:3004`, like Grafana (decision 021). In the container it listens on all interfaces, which Docker's port forwarding needs, so the loopback rule moves to the published port, and `-hosts` names the `Host` values to accept; a non-loopback address is refused without it. The token is a Compose secret read through `GH_TOKEN_FILE`, as the App key is, so it never shows in `docker inspect`. The service belongs on a dev machine, not on the host under test.
  - Each browser tab holds one SSE connection; a slow tab gets the latest state rather than every intermediate one, since updates are coalesced.
  - Two vendored JavaScript files to update by hand, with their versions and checksums recorded next to them.
  - The tool is local only: nobody else can watch a run. #209 covers runs that outlive a session.
- **Update (2026-12-09), the page is for people who do not write CI:** the first version took comma-separated names in text boxes. It now asks three questions with cards: which computers, which jobs, how careful. Choices made with the owner:
  - **Runner types live in a catalog**, `bench/runners.json` (name, title, description, labels, kind), and the harness sends each type's labels as a `runs_on` JSON input that the workflows pass to `fromJSON`. The other option, keeping the name-to-labels table inside every workflow, would mean editing each workflow for a new runner. The page adds self-hosted runners to the catalog, saved through a temporary file and a rename so a crash never leaves half a file.
  - **Jobs are the marked workflows of the demo repository**, listed through the contents API. New ones come from built-in templates or pasted steps only; the page wraps them in the standard header and commits the file. Pasting a whole workflow was the other option: more freedom, but any `runs-on` or trigger mistake breaks the comparison. An existing file is never overwritten.
  - **The page can run any released Mayfly image (0.2.0 and later).** It copies the usual Mayfly container's settings, secrets and network alias, changes only the image, starts the tunnel, re-points the App webhook with `setwebhook`, and waits until GitHub can reach the copy; afterwards, even after Stop, a failure or a crash found at the next start, it removes the copy and starts the usual one. This needs the Docker socket, which is root-equivalent on the host, as the `mayfly` service already has. Building a separate stack per version was the other option: isolated, but it needs a second App and webhook per version.
  - **A full benchmark of real projects:** the eleven Docker-free workloads of vitko-inc/runner-benchmark (Apache-2.0) are copied into the demo repo with the fewest possible changes, so runs stay comparable with their published GitHub-hosted times, and grouped on the page behind one "pick only these" button. They are not run until the final M9 benchmark. Writing our own real-project jobs (#211's first plan) was the other option: fully ours, but slower to build and comparable with nothing.
  - Results are read back as sentences ("Mayfly 0.4.6 ran … in 13 s, 3 s faster than GitHub's computers (16 s)"), with a check list (GitHub token, which Mayfly gets jobs, self-hosted runners online) and an estimate of jobs, time and GitHub minutes before Start.
  - **Bursts and a CPU sweep (#207, #208), built now, run once in the final benchmark (#220).** The owner chose to measure everything in one run at the end of M9 rather than a benchmark per issue. A CPU sweep runs several `MAYFLY_WORKER_CPUS` values in one run, each shown as its own computer (`mayfly-cpu2`): the run is split into stages, one per value, and Mayfly restarts once per stage. Interleaving the values job by job, as runner types are, was the other option: fairer against drift over time, but it would restart Mayfly before every Mayfly job. A burst records each job's times plus what Mayfly did, as metric deltas from its ops `/metrics` (pool hits and misses, cold boots) and peak worker memory from Docker; times alone was the other option, simpler but unable to say why a burst waited. The memory comes from Docker because Mayfly has no memory metric, and adding one would not help older releases.
- **Update (2026-12-15), removed in #256:** MayflyBench, a separate repository, now holds the benchmark website and its own runner, with bursts, the CPU sweep and Mayfly version switching. Mayfly dropped `internal/benchui`, `bench serve`, the Compose `bench` profile and `bench_token` secret, `docker.Control` (only the UI used it) and `make bench-phases`. It kept `bench run`, `summary` and `compare`, the runner catalog `bench/runners.json` that `bench run` reads, the demo workflows and `bench/results`, which MayflyBench's `pnpm convert` reads.

## 039. Learn action names from a job-completed hook, so learning survives tmpfs
- **Date:** 2026-12-09
- **Status:** accepted
- **Context:** Decision 036 reads action names from the `_work/_actions` markers of the stopped container, and accepted that nothing is learned with `_work` on tmpfs because tmpfs was off by default (decision 029). #204 turns tmpfs on by default, so action learning would never run on a default host. Toolchains (`/opt/hostedtoolcache`, never on tmpfs) and apt packages (`/var/lib/dpkg`) are not affected. Actions are the smallest gain of 036, part of `Set up job` (2 s on Mayfly against 1 s hosted).
- **Options considered:**
  - **A. Keep `_work/_actions` on disk:** a volume nested inside the `_work` tmpfs; 036 unchanged, but `/changes` does not list volume contents, every worker gets a volume to remove, and nested mounts bring back the ownership traps of decision 029.
  - **B. The runner's `_diag` logs:** outside `_work`, and they carry the SHA GitHub resolved, but tie learning to an undocumented log format that can change in any runner release and stop learning silently.
  - **C. A job-completed hook:** a script baked into the worker image, run by the runner through `ACTIONS_RUNNER_HOOK_JOB_COMPLETED`, lists `_work/_actions` before the tmpfs goes away and writes the names to a file on the container's disk, which Mayfly reads from the stopped container like the other markers. Works with tmpfs on or off and depends on no log format, at the cost of one more script in the image.
  - **D. No action learning:** the simplest, but with tmpfs on by default it drops the action part of 036 entirely.
- **Decision:** C. The hook writes `owner/repo@ref` lines to a fixed file outside every tmpfs mount, in a directory the image creates for the runner user, and always exits 0 so it can never fail a job. Mayfly treats the file as untrusted input from the job, exactly as it treated the markers: each line is parsed strictly, private actions are not baked (update of 042), and the bake resolves the ref to a SHA and fetches the archive from GitHub. Detection B of 036 was rejected because a hook had no channel back to Mayfly; the stopped container's disk is that channel here.
- **Consequences:**
  - Action learning works on the default host, with or without tmpfs, and #204 no longer conflicts with 036.
  - The worker image gains a hook script and an environment variable, and every job log shows the hook as an extra step at the end of the job.
  - A job can write any name it likes into the file, as it could into `_work/_actions` before; the result is at worst a wasted fetch of a public action, never a file from the job in the image.
  - A job that ends before the hook runs (runner crash, host loss) teaches no actions, which only delays learning to a later job.
  - Revisit if the runner stops supporting job hooks, or if #220 shows the action cache gains too little to justify the hook.

## 040. A code map for coding agents, from an external tool pinned by version
- **Date:** 2026-12-10
- **Status:** accepted
- **Context:** Coding agents spend many tool calls finding the right files in a repository of about 270 files. A generated `CODEMAP.md` (path, line count, one-line purpose per file) lets them pick files first. The generator is not specific to Mayfly, and the owner wants to reuse it in other projects.
- **Options considered:**
  - **A. A Go package inside Mayfly** (`cmd/codemap`): no second repository, but it ships in Mayfly's module, lint and Docker build, and other projects would have to copy it.
  - **B. A separate repository, pinned by version:** reusable and versioned on its own, at the cost of a second repository to release.
  - **C. A shell or Node script:** no build step, but awkward quoting for odd file names, a Node dependency Mayfly does not have, and no Windows story.
  - **D. Ask an LLM for the descriptions:** richer text, but not free, not deterministic, and a CI check could never compare it.
- **Decision:** B. The tool is `github.com/TeddyBertrand/codemap` (Go, standard library only), run through `go run ...@v0.2.0` from the Makefile, so nothing is installed. It reads the Git index, so the map matches what is staged and not the working tree. Descriptions are the first sentence of a leading comment or Markdown heading; a Go file with neither lists the names it defines. Nothing is generated by a model.
- **Consequences:**
  - Mayfly holds only the integration: `.codemapignore`, `.githooks/pre-commit` (installed by `make hooks`, once per clone), `make codemap` and `make codemap-check`, a CI step, `CODEMAP.md` and a short section in `CLAUDE.md`.
  - CI fails when the committed map is stale and never writes to the repository. The hook is opt-in per clone, so CI is what enforces freshness.
  - Line counts change on most edits, so two parallel branches often conflict on `CODEMAP.md`. The fix is to rebase and run `make codemap`.
  - `git commit <path>` uses a temporary index, where the hook's `git add` may not reach the real one; CI catches it.
  - Upgrading the tool means changing `CODEMAP_VERSION` and regenerating the map in the same PR.

## 041. Require a one-line description in every file that is committed
- **Date:** 2026-12-10
- **Status:** accepted
- **Context:** Decision 040 builds `CODEMAP.md` from the first sentence of each file's leading comment. Only 22 of 138 Go files have one, so the map falls back to `defines A, B, C`, which says what a file holds but not what it is for. A model could write the missing text, but its output changes between runs, so the CI comparison of decision 040 could never pass reliably.
- **Options considered:**
  - **A. Require a header on every file that is added or modified (codemap's `-require`), in the pre-commit hook:** the description lives in the source, where humans see it too, and the map stays deterministic and free. Existing files are not blocked, but the first edit to a file forces its header, so the repository backfills itself over time.
  - **B. Require it on every file now:** complete at once, but needs a backfill of about 116 Go files plus YAML and scripts before the hook can be turned on.
  - **C. No enforcement:** no friction, but most Go entries stay `defines ...` and new files drift back to no description.
  - **D. A model writes the descriptions at generation time:** richer text, but not reproducible, costs an API call and a key in the hook, and can be confidently wrong.
- **Decision:** A. The hook runs `codemap -require` (limit 100 characters), through `make codemap CODEMAP_FLAGS=-require`. `CLAUDE.md` section 8 states the rule, including the blank line between a Go header and `package`.
- **Consequences:**
  - Any edit to a file without a header fails the commit until one line is added. Small edits cost a little more, and headers can still be low quality ("Helpers."): the tool checks that a description exists and is short, not that it is good, so review still matters.
  - CI does not enforce it. `-require` compares against `HEAD`, which in CI is the merge commit with nothing staged, so only the local hook enforces it, and `--no-verify` skips it.
  - A model may draft headers for a reviewed one-off backfill PR later; it never runs in the generation path.
  - Revisit if the headers turn out to be noise, or if the friction on small edits outweighs the better map.

## 042. One learned image per repository, replacing the host-wide image of 036
- **Date:** 2026-12-10
- **Status:** accepted; supersedes the scope choice (A, one image per host) of decision 036
- **Context:** Decision 036 builds one learned image from the union of what every repository's jobs used, and every worker starts from it. Private actions were the last open part of #203, and they exposed the cost of that scope: a baked private action is readable by every job on the host, whatever repository it runs in. The shared list also lets a job in one repository write names that shape every other repository's image. The learned image is in no release yet (the last tag, v1.0.0, predates it), so nothing has to be migrated.
- **Options considered:**
  - **Scope.** A: keep one image per host and add a private-actions switch or allowlist; simplest, but a baked private action stays readable by all jobs. B: one image per repository; real isolation and no cross-repository influence, but more builds and disk and no shared learning. C: a shared image plus a small extra image only for repositories that use private actions; isolation where it matters, but two kinds of image and routing for both.
  - **Which repositories get an image.** A: any repository that learned something, capped, least recently used removed. B: an explicit list. C: only the pool repositories (`MAYFLY_POOL_REPOS`), which ties two unrelated settings together.
  - **Private actions.** A: an allowlist of private action repositories that may be baked. B: one global switch. C: no private actions.
- **Decision:** B, with A for the repositories and a global switch for private actions (the owner's choice).
  - **Routing.** The backend picks the image from the job's repository. A repository with no learned image, or whose image is gone, runs on the configured base image. There is no host-wide union image any more.
  - **Which repositories.** Any repository that learned something, up to `MAYFLY_LEARNED_MAX_REPOS` (default 10). Beyond that the least recently used repository's entries and image are dropped. A repository whose entries are all evicted (decision 036, eviction update) has no image.
  - **Layout.** One JSON file keyed by `owner/name`; the old single-list file is ignored and relearned. Tags are `mayfly-worker-learned:<repository hash>-<base tag>-<content hash>`, with the repository in an image label, because Docker names are lowercase only and GitHub's are not. Toolchains are rendered in a fixed order, so repositories that share leading layers share them on disk.
  - **Scheduling.** Each repository has its own quiet period; ready repositories join one queue, and one build runs at a time, as before, so builds do not pile onto the CPUs jobs use.
  - **Private actions.** Planned as `MAYFLY_LEARNED_PRIVATE_ACTIONS`, off by default; dropped before it was built (see the update below).
- **Consequences:**
  - A job can no longer read, change or influence another repository's learned list or image, and a private action only ever reaches the image of the repository whose job used it.
  - Costs: one derived image per repository (the base layers are shared, the rest only where instruction prefixes match), more builds, and no shared learning, so every repository pays its own first download. The store, builder, rebaker, eviction and backend all become keyed by repository, and a cap with removal of whole repository images is needed.
  - **Exposure that would have existed.** The hook's names are written by the job. With a switch on, a job could name a private action that Mayfly's App can read but the job's repository could not, and Mayfly would bake it into that repository's image with its own credential. This is one of the reasons the switch was dropped.
  - Revisit the allowlist if a host serves repositories with different trust, the cap if disks fill, and the cost of per-repository first jobs once #220 measures it.
- **Update (2026-12-10), private actions are not built (#237 dropped):** the owner chose to keep them off by design rather than ship the global switch. Options weighed when asked for a per-repository control: **A.** `MAYFLY_LEARNED_PRIVATE_REPOS`, a list of repositories allowed to bake private actions; **B.** an opt-in file in each repository, rejected because a job controls it and could grant itself access; **C.** the global switch as a master gate plus the list; **D.** an allowlist of private action repositories, which limits what is fetched rather than who may ask. The App's `contents: read` permission is only a ceiling, so per-repository control would live in a Mayfly setting. Chosen: none of them. The build resolves actions with no credential, so a private action answers 404 and is left out, no job can make Mayfly use its installation token, and the learned image keeps its public-only trust story. Revisit with option A if a real private action ever needs baking.

## 043. Worker tmpfs on by default, at the benchmarked 1500m
- **Date:** 2026-12-10
- **Status:** superseded by the update below: tmpfs is off by default, as in 029
- **Context:** The tmpfs benchmark of 2026-11-27/28 (96 jobs, none failed once `exec` was added) moved every cell down by up to about 1 s on 12-14 s jobs, part of it in `Set up job` where the runner extracts actions into `_work`. 029 kept it off because the gain was at the timestamps' resolution. The conflict that made 036 lose action learning on tmpfs is gone: 039 reads action names from a hook that writes to disk.
- **Options considered:**
  - **Size.** A: 1500m, the size measured (up to 247 MB pinned per job); leaves 500 MB of the 2g worker limit for the job's processes. B: 1g, which leaves more for the job but was never measured and gives `_work` about 340 MB.
  - **Off switch.** A: `0` keeps workers on disk and an empty value means the default. B: an empty value keeps workers on disk, as before, and the default needs an explicit size; this would keep the old meaning of empty but make the default depend on every deployment setting a value.
  - **Lowered memory limit.** A: an unset budget is capped at 75% of `MAYFLY_WORKER_MEMORY`, so a host that lowered the limit still starts. B: fail at startup, like an explicit budget at or above the limit; stricter, but an upgrade would break such a host.
- **Decision:** 1500m (owner's choice), off switch A, lowered limit A. `MAYFLY_WORKER_TMPFS_SIZE` and Terraform `worker_tmpfs_size` empty mean the default, `0` keeps workers on disk, and an explicit size must still be below the memory limit.
- **Consequences:**
  - Each job can pin up to 1500m of its 2g, so a job that needs more than about 500 MB of process memory beside a full tmpfs is OOM-killed sooner than on disk; set `0` or a smaller size for such hosts.
  - Turning it on by default is a behaviour change for existing hosts: they get tmpfs after upgrading. A hosted-runner-like gain of about 1 s per job, not measured again with the learned image.
  - Action learning keeps working because of 039, but only on a worker image that has the hook; the image released with this version has it, 1.0.0 does not.
  - Revisit the size if a workload hits "no space left on device" or the host's memory is tight.
- **Update (2026-12-13), off by default again (#249):** `cli/cli`, run for #211, broke it: at 1500m `go mod download` fills its 250 MB share, and at 8 GB a job succeeded while the Go build cache folder was full, so `actions/cache` saved an incomplete cache that was never replaced. Options weighed with the owner: **A.** off by default; **B.** Go cache folders on disk and the rest in memory, keeping part of the gain while other tools could still overflow; **C.** one shared budget, which a large project can still exceed. Chosen: A, since the gain was about 1 s per demo job. An empty `MAYFLY_WORKER_TMPFS_SIZE` means off again, and the 75% cap on an unset budget is gone. No release shipped the on-by-default behaviour.

## 044. proxpi as the PyPI proxy for workers, behind its own switch
- **Date:** 2026-12-10
- **Status:** accepted
- **Context:** #206. The learned image (036) removes the `setup-python` download, but `pip install` still downloads every package in every job whose `actions/cache` entry misses. Decision 030 gave Go and npm a proxy on the host; Python has none. The host has 4 GB of RAM, and Verdaccio was OOM-killed at 256m (#176), so the memory limit must come from a measured cold install.
- **Options considered:**
  - **Proxy.** A: proxpi, a small caching-only PyPI proxy with a cache size cap; does only what is needed, but has one maintainer and no private index. B: devpi, a mature package server whose `root/pypi` mirror caches PyPI; heavier, with a state database and init step, no first-party image, and far more than a read-through cache. C: Nexus or Artifactory, one tool for every ecosystem; needs about 2 GB of RAM, which the host cannot spare.
  - **Switch.** A: its own Compose profile (`pypi`) and Terraform variable, off by default. B: add it to the `proxy` profile and `package_proxy_enabled` of 030, one switch for all proxies, but a host upgrading with the proxies on would gain a service before its memory is measured.
  - **Worker variables.** A: `PIP_INDEX_URL` (and `PIP_TRUSTED_HOST`, since pip ignores a plain-HTTP index otherwise) only. B: also `UV_DEFAULT_INDEX`, so `uv` workflows use the proxy.
- **Decision:** proxpi, its own switch, and pip plus uv (the owner's choices). Same shape as 030: an optional Compose profile on the `workers` network, a Terraform switch, and worker environment variables set by Mayfly from a `MAYFLY_PYPI_INDEX_URL` setting, empty keeping the public index. The memory limit and cache size cap are settled in implementation from a measured cold install.
- **Consequences:**
  - Cache misses and uncached workflows fetch Python packages from the host after their first download.
  - One more service on the 4 GB host, and one more image to keep up to date. proxpi is a small project with a single maintainer, so the image is pinned and the choice is revisited if it stops being maintained.
  - If the proxy is down, `pip` and `uv` fail instead of falling back to the internet, as with 030.
  - Workflows that set their own index, Poetry, and tools with their own index settings bypass the proxy.
  - Revisit with devpi if a private index or replication is ever needed.
- **Update (2026-12-10), the measured sizing (#206):** a local cold install of nine packages (`docs/benchmarks.md`) settled what implementation was to decide.
  - **Memory 256m, cache cap 2 GiB.** Process memory stayed at about 55 MB with a 590 MB wheel cached, since proxpi writes files to disk rather than buffering them; the container's 585 MiB peak was page cache, which the kernel reclaims. The 2 GiB cap (`PROXPI_CACHE_SIZE`, evicting the oldest files) keeps the cache from filling the host's 32 GB disk next to the learned images.
  - **Variables confirmed.** pip ignores a plain-HTTP index without `PIP_TRUSTED_HOST` and then finds no package, so Mayfly sets both. The index URL is `http://pypi-proxy:5000/index/`.
  - **A cold proxy is slower than no proxy** (106-111 s against 60-75 s), because proxpi fetches a whole file into its cache before serving it; a warm one takes 19 s. The gain exists only for packages a previous job already pulled, so it is off by default, and the switch should wait for a host that runs the same Python dependencies repeatedly.
  - **Hardening.** The container runs read-only with every capability dropped, as the other proxies do, and still starts and serves. It runs as root inside the container, as the image provides.

## 045. nginx as the Rust crate proxy, with Cargo's config written into each worker
- **Date:** 2026-12-17
- **Status:** accepted
- **Context:** #247. Go, npm and PyPI have a proxy on the host; Rust has none, so every job downloads its crates from crates.io. Cargo 1.100.1 was tested first: it ignores environment variables that replace the crates.io source, and obeys the same settings in a config file.
- **Options considered:**
  - **Proxy.** A: nginx with a short config, caching the sparse index and crate files; a few dozen lines to own, and it can only fetch. B: `crates-io-proxy`, a 5 MB image that used 4 MB of memory in a test against nginx's 50 MB; its cache has no size limit, it writes files straight to their final path, it refuses crates of 16 MiB or more, and its last release is from 2025-02. C: Kellnr, a maintained private registry with a crates.io proxy, which also brings publishing and more to secure.
  - **Pointing Cargo at it.** A: the Docker backend writes `~/.cargo/config.toml` into each worker before it starts, which works with any worker image. B: the worker image writes it at startup, which only works with Mayfly's own image.
  - **Switch.** Its own Compose profile (`cargo`) and Terraform variable, off by default, as in 044.
- **Decision:** nginx (the unprivileged image) and A, the owner's choices. The setting is `MAYFLY_CARGO_INDEX_URL`.
- **Consequences:**
  - A job cannot shape what others download: only `GET` is served, the job's request headers are not forwarded, crates.io's certificates are checked, and Cargo checks each crate against its checksum.
  - If the proxy is down, Cargo fails instead of falling back to crates.io.
  - `cargo publish` in a job then needs `--registry crates-io`, as Cargo requires with a replaced source (from its documentation, not tested).
  - A workflow that writes its own `~/.cargo/config.toml` replaces Mayfly's and bypasses the proxy.
  - The cache is capped at 2 GiB and the container at 128 MB.
- **Measured (2026-12-17), locally, not on Azure:** `cargo fetch` of fd's 129 crates took 22.1 s from crates.io, 21.8 s through an empty proxy (three runs) and 1.2 s through a warm one. An earlier direct run took 61.5 s, so the network here varies a lot, and the gain on a cloud host is expected to be much smaller.

## 046. Release candidates are images published from dev by the release workflow
- **Date:** 2026-12-17
- **Status:** accepted
- **Context:** #213, the point decision 023 left open. Images were only published from `main`, so the next version could not be tried on the Azure host before it was tagged.
- **Options considered:**
  - **A. A manual input on the release workflow:** candidates are built by the same jobs as releases. The release path gains conditions, and a mistake there could affect a real release.
  - **B. A separate `prerelease.yml`:** the release path is untouched and each file is easier to read, but the two image jobs are duplicated and can drift apart.
- **Decision:** A, the owner's choice. `rc_version` publishes `X.Y.Z-rc.N` images of mayfly and the worker, from `dev` only, without moving `latest` or creating a tag or a release. It refuses a released `X.Y.Z` and an image that already exists. Terraform's `mayfly_version` accepts `-rc.N`; alpha and beta are not used.
- **Consequences:**
  - The binary reports the candidate version, so its default worker image is the matching candidate (decision 024).
  - A candidate that failed halfway is finished with "Re-run failed jobs"; a new run needs the next `N`.
  - Candidate images stay in the registry until deleted by hand.

## 047. The package proxies are a Compose project of their own
- **Date:** 2026-12-18
- **Status:** accepted
- **Context:** #277. `compose.yaml` was one project with a dozen services, and Docker Desktop shows one group per Compose project, so the proxies, Prometheus and the classic runner were mixed in one list.
- **Options considered:**
  - **A. Several projects:** one file per role. Docker Desktop shows one group each, but volumes are prefixed with the project name, and services in different projects do not share a network, so Prometheus could not scrape `mayfly:8081`.
  - **B. One project:** nothing to migrate, but the list stays mixed.
  - **C. Override the `com.docker.compose.project` label to group the containers:** rejected, because Compose finds a project's containers by that label, so `down` and `ps` would no longer see them.
- **Decision:** A, for the proxies only, the owner's choice. `proxies.compose.yaml` (project `mayfly-proxies`) holds the four proxies on the external `mayfly-workers` network. Prometheus and Grafana stay with Mayfly, since Prometheus scrapes it over the Compose network and Grafana waits for Prometheus. The classic runner was removed, because the benchmark no longer compares against it.
- **Consequences:**
  - Volumes keep their old names (`name: mayfly_goproxy_data`...), so cached packages survive.
  - Workers still reach a proxy by its service name on `mayfly-workers`, so the `MAYFLY_*` settings, profiles and Terraform variables do not change.
  - On a host that already ran the proxies, `docker compose up -d --remove-orphans` removes the old proxy containers, then `docker compose -f proxies.compose.yaml --profile <name> up -d` starts the new ones. The cloud deploy does both and stops both on shutdown. It was checked with `terraform validate` and a rendered template, not applied to Azure.
  - Container names change (`mayfly-proxies-npm-proxy-1`).

## 048. Learned uv and its managed Python, with the Python downloaded and verified by Mayfly
- **Date:** 2026-12-18
- **Status:** accepted; extends decision 036
- **Context:** #282. Every job using `astral-sh/setup-uv` downloads uv, and `uv sync` downloads a managed CPython (about 30 MB), together about 33 s of a 70 s setup on a slow host link. Neither is in the learned image, and the PyPI proxy does not cover them. uv fits the tool cache (`setup-uv` calls `tc.find("uv", version, arch)`), but names its architecture folders `x86_64` and `aarch64`, where the learner accepts only `x64` and `arm64`. The Python is not in the tool cache: on a self-hosted runner `setup-uv` sets `UV_PYTHON_INSTALL_DIR` to `/home/runner/.local/share/uv/python` and adds it to `PATH`, even when empty. `uv python install 3.13` there leaves `cpython-3.13.18-linux-x86_64-gnu/` (97 MB) and an absolute symlink `cpython-3.13-linux-x86_64-gnu` to it.
- **Options considered:**
  - **Architecture names.** A: a per-tool alias, `Definition.CacheArch`, converted when a marker or report is read and again when the image is built. B: accept `x86_64` and `aarch64` for every tool; shorter, but every tool then accepts them.
  - **Reporting the Python.** A1: the job hook lists the install folder and reports `uv-python/<X.Y.Z>/<arch>`; it learns the exact patch. A2: read `python-version` from the workflow, which is detection C of decision 036, rejected as fragile, and shows only `3.13`, not the patch.
  - **Installing it.** B1: run `uv python install <patch>` in the image build; uv writes its own layout, but the bake depends on uv being in the image first and on uv's behaviour. B2: download the Python archive from its official source and unpack it into uv's folder layout; independent of uv, but Mayfly must reproduce that layout.
  - **Trust.** C1: rely on uv's own verification of its downloads and set `Checksummed: false`; not verified by Mayfly, and not tested here. C2: verify the archive's published sha256 in the Dockerfile, as for Go and Node.
- **Decision:** architecture A; the Python is reported by the hook (A1), downloaded by Mayfly (B2) and checksummed (C2), the owner's choice, because every step is one Mayfly can explain and check without trusting how uv behaves. uv itself is a normal learned tool: `uv/<version>/<arch>` under uv's architecture names, installed from its GitHub release with the published `.sha256`.
- **Consequences:**
  - The Python and uv are independent, so a Python learned without uv still bakes.
  - Mayfly owns the folder layout (the exact directory name, the minor-version symlink, uv's housekeeping files). If a uv release changes it, a job on a learned image downloads the Python again, which costs time but fails nothing. Not yet verified: which archive variant and layout `uv sync` accepts without downloading; it is checked in a job on a built image during #282.
  - The Python is a second tool in the image, with its own source and its own eviction entry, so a learned image gains about 100 MB per Python version.
  - Revisit if uv changes its layout often, or publishes a stable way to install from a local archive.
