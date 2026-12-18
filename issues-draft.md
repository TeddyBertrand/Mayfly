# Mayfly: issue drafts

Format: `## Milestone`, then one `###` per issue as `### [labels] Title`, followed by the body.
All issues are on GitHub. Finished ones are marked **done** with their issue number.

## M0 - Foundations

### **done** [ci] Initialise Go module and repo layout (#1)
Set up `go mod init`, a `cmd/` + `internal/` layout (receiver, provisioner, reaper as packages or binaries), `.gitignore`, LICENSE and a README stub.
- [x] `go build ./...` passes
- [x] Layout documented in the README stub

### **done** [ci] Add linting and formatting (#2)
`golangci-lint` config, `gofmt` check, and a Makefile (or Taskfile) with `build`, `test`, `lint`.
- [x] `make lint test build` runs locally
- [x] Config committed

### **done** [ci] CI skeleton on GitHub-hosted runners (#3)
Workflow that runs lint, test and build on push and PR. It stays on hosted runners until Mayfly can host its own CI (M6).
- [ ] Workflow green on `main`
- [x] Go version pinned

### **done** [security] Create the GitHub App with least-privilege permissions (#4)
Create the app and subscribe it to `workflow_job` events. Grant the minimum permissions needed to generate JIT configs (repository "Administration: write" or the org self-hosted runners permission). Generate the private key and webhook secret.
- [x] App created and installed on the demo repo only
- [x] Permissions and the reason for each documented in `docs/github-app.md`
- [x] Private key and secret kept out of git

### [infra] Cloud account, budget alerts and dev host
Create the Hetzner project, add a budget/cost alert, pick a small instance size for development, and set up an SSH key.
- [ ] Budget alert active
- [x] Dev host reachable (or a documented decision to develop locally first)

Decided to develop locally first (design decision 002). The Hetzner project, budget alert and SSH key move to the start of M2, before the first `terraform apply`.

### **done** [docs] Decide and record the Go conventions (#6)
Short `docs/design-decisions.md` start: config via env vars, structured logging (`log/slog`), HTTP stack (`net/http`), the GitHub client library choice (`go-github` or raw REST).
- [x] First entries written

## M1 - Core loop

### **done** [receiver] Webhook HTTP server skeleton (#7)
`net/http` server with `/healthz` and `/webhook`, graceful shutdown, config from env.
- [x] Starts, serves `/healthz`, shuts down cleanly on SIGTERM

### **done** [receiver][security] Verify webhook signatures (#8)
Validate `X-Hub-Signature-256` using HMAC-SHA256 with a constant-time compare. Reject missing or invalid signatures with 401 before parsing the body.
- [x] Table-driven tests: valid, invalid, missing, tampered body
- [x] Body size limit applied

### **done** [receiver] Parse `workflow_job` events and dedupe deliveries (#9)
Parse the event types and handle only `queued` (others logged). Deduplicate on `X-GitHub-Delivery` (in-memory first, interface for a store later) so retries do not start two workers.
- [x] Same delivery twice starts one worker
- [x] Unknown events return 2xx and are ignored

### **done** [provisioner] GitHub API client with JIT config generation (#10)
Authenticate as the GitHub App (JWT then installation token) and call `generate-jitconfig` with a unique runner name and the right labels.
- [x] Returns an encoded JIT config for a test repo
- [x] Token caching and expiry handled
- [x] Runner name includes the job ID for traceability

### **done** [worker] Ephemeral Docker worker running `actions/runner` (#11)
Container image with the official runner. The provisioner starts it with the JIT config, it runs one job, then exits. The provisioner removes the container (`--rm` plus explicit cleanup).
- [x] Container is gone after the job finishes
- [x] Failed container start is logged with the job ID

### **done** [provisioner] Wire receiver to provisioner end to end (#12)
On `queued`, call the provisioner and start the worker. Use a job queue (channel) between them so the webhook returns quickly (under 1s).
- [x] A `workflow_job` on the demo repo runs on a Mayfly worker
- [x] Webhook response does not wait on provisioning

### **done** [docs] Local dev guide with a tunnel (#13)
Document how to run locally and receive webhooks (smee.io, cloudflared or ngrok).
- [x] Steps verified from a clean checkout

### **done** [infra] Set the App webhook URL automatically in local dev (#67)
A cloudflared quick tunnel gets a new random URL on every run, so the App webhook URL had to be pasted by hand each time. Use `PATCH /app/hook/config` with the App JWT to set it once the tunnel is up.
- [x] `make dev` sets the App webhook URL to the tunnel URL without manual steps
- [x] The previous URL is logged, and a failed update stops the script with a clear error
- [x] Covered by tests against a fake GitHub API

### **done** [ci] Release automatically on push to main from a VERSION file (#70)
Publish a GitHub Release whenever `main` is pushed with a version that has no tag yet. The version comes from a `VERSION` file bumped in the milestone PR (decision 010). M1 ships as v0.1.0.
- [x] Push to `main` with a new `VERSION` creates tag `v<VERSION>` and a GitHub Release with notes
- [x] Release has `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [ ] Push to `main` without a version change publishes nothing
- [x] `mayfly --version` prints the release version
- [x] Dry run on a branch builds everything and publishes nothing

## M2 - Reliability and one-command deploy

### **done** [reaper] Reaper for orphaned workers (#14)
Periodic loop that lists workers (by label) and removes any that exceed a max age, or whose runner is offline on GitHub's side.
- [x] Killing the provisioner mid-job leaves no worker after one reaper cycle
- [x] Max age configurable

### **done** [reaper] Reaper for stuck jobs and stale runner registrations (#15)
Detect jobs stuck in `queued` with no worker, and delete stale runner registrations through the API.
- [x] Stale registrations are removed
- [x] Stuck job triggers a retry or is logged with a reason

### **done** [provisioner] Retries and backoff (#16)
Retry JIT config and container start with exponential backoff and jitter. Respect GitHub rate limits (`Retry-After`).
- [x] Injected failures in tests are retried and finally given up with a clear error

### **done** [provisioner] State handling for all `workflow_job` actions (#17)
Handle `in_progress`, `completed` and cancelled: mark worker state, clean up on `completed`, and drop the pending worker if the job is cancelled before it starts.
- [x] A worker state machine is documented and tested

### **done** [provisioner] Concurrency cap and queueing (#18)
Max concurrent workers from config. Excess jobs wait in a queue with a bounded size.
- [x] Cap enforced under a burst of 20 jobs

### **done** [infra] Docker Compose deploy (#80)
Package mayfly and the reaper as container images and run them with one `compose.yaml`, the single deploy unit used both locally and on the cloud host (decision 014). Secrets are Compose secrets mounted as files, matching the `*_FILE` settings. Both services reach the host Docker daemon through the socket, and workers attach to a dedicated `mayfly-workers` network. A `tunnel` profile adds cloudflared for local use. Images are published to GHCR by the release workflow.
- [x] `docker compose up` runs mayfly and the reaper, and a demo job runs on a worker
- [x] `docker compose down` leaves no worker containers or runner registrations behind
- [x] Secrets never appear in the image, the Compose file or `docker inspect` environment
- [x] Images are multi-stage, run as a non-root user, and have a `/healthz` healthcheck
- [x] A release pushes `ghcr.io/teddybertrand/mayfly:<version>` for amd64 and arm64
- [x] Local dev guide covers the Compose path next to `make dev`

### **done** [infra] Terraform: host, network and firewall (#19)
Provision the server, a firewall allowing only the webhook port and SSH from the user's IP, and a Docker network for workers with no route to internal resources.
- [x] `terraform apply` creates the host
- [x] Worker egress limited as documented

### **done** [ci] Release v0.2.0 (#83)
Publish v0.2.0 (decision 010) so the cloud host can pull a pinned image for #20. Contains the M2 work so far: reaper, retries, worker state machine, concurrency cap, Docker Compose deploy (#80) and the Azure host (#19). #20 follows as v0.2.1.
- [x] `VERSION` is `0.2.0` on `dev` and merged into `main`
- [x] GitHub Release `v0.2.0` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.2.0` published for amd64 and arm64, and pullable by the host
- [x] `mayfly --version` in the image prints `0.2.0`

### **done** [infra] Terraform: bootstrap and secrets (#20)
Cloud-init installs Docker, applies the worker egress rules, and starts the Compose deploy with a pinned image version. Secrets (webhook secret, App key) are injected without being committed.
- [x] From a clean account, `terraform apply` yields a working system
- [x] `terraform destroy` removes everything

### **done** [ci] Release v0.2.1 (#87)
Publish v0.2.1 (decision 010) so `main` ships the one-command Azure deploy from #20 (Key Vault secrets, Caddy, cloud-init Compose deploy). Closes M2. Also marks the v0.2.0 release (#83) and the multi-arch image box of #80 done in the draft, and moves the Terraform default `mayfly_version` to `0.2.1`.
- [x] `VERSION` is `0.2.1` on `dev` and merged into `main`
- [x] GitHub Release `v0.2.1` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.2.1` published for amd64 and arm64
- [x] Terraform default `mayfly_version` is `0.2.1`

## M2.5 - Refactor

Clean up package boundaries before M3 instruments them, so metrics code is written once against the final layout. No behaviour change unless stated: `go test ./...` passes without changing test assertions.

### **done** [refacto] Move `Job` and the `workflow_job` actions into a shared `job` package (#90)
`provisioner` and `reaper` import `receiver` only for `receiver.Job`, and the reaper builds a fake `receiver.Job` to call `MatchesLabels`. Move `Job` and `MatchesLabels` to `internal/workflow`, and make the actions (`queued`, `in_progress`, `completed`) typed constants instead of raw strings. The package is named `workflow`, not `job`, because a package named `job` is shadowed by the `job` variables that use it.
- [x] No package imports `receiver` except `cmd/mayfly`
- [x] No raw action strings outside `internal/workflow`

### **done** [refacto] Decouple the reaper from the Docker backend (#91)
`reaper.Workers` returns `docker.Worker`, so the reaper depends on one concrete backend. Move the worker inventory type and its list/remove interface into `internal/worker`, implemented by `worker/docker`, so a Firecracker backend (M7) plugs in without touching the reaper. The type is `worker.Info` and the interface `worker.Inventory`, next to `worker.Backend`.
- [x] `internal/reaper` does not import `internal/worker/docker`

### **done** [refacto] Split config into shared GitHub App and Docker settings (#92)
`ReaperConfig` embeds the whole `ProvisionerConfig`, so the reaper loads settings it never uses, and `config` imports `github` and `worker/docker` for defaults. Introduce shared `GitHubApp` and `Docker` sub-structs that each process composes, and give `provisioner.New` and `docker.New` option structs instead of long positional arguments. The shared defaults now live in `config`, and `setwebhook` loads only `LoadGitHubApp`.
- [x] The reaper only loads the settings it uses
- [x] `internal/config` imports no other internal package
- [x] No constructor takes two adjacent arguments of the same type

### **done** [refacto] Serve `/healthz` from a separate ops server (#93)
`/healthz` shares the public webhook router, and `receiver.Handoff` and `receiver.Webhook` repeat the same fields. Move `/healthz` to a small ops server on its own listener, which M3 reuses for `/metrics`. Behaviour change: new port, Compose healthcheck and reaper `HealthURL` updated. Record the choice in `docs/design-decisions.md`. Done as decision 018: `MAYFLY_OPS_ADDR` (default `127.0.0.1:8081`), and external checks expect 405 from `GET /webhook`.
- [x] Decision recorded
- [x] The webhook listener serves only `/webhook`
- [ ] Compose stack and Terraform deploy healthy with the new port (Compose checked locally with throwaway credentials; Terraform not run)

### **done** [refacto] No magic values, enforced by linters (#94)
Every number or string with a meaning gets a name, defined once: defaults, timeouts, limits, the `mayfly-` runner prefix, runner statuses, the GitHub API version, and duplicated helpers such as `shortID`. Go `const` covers scalars only, so fixed slices and maps stay unexported `var`s or functions returning copies. Enable `mnd` and `goconst` in `.golangci.yml`. Literals that stay: `0`, `1`, `""` in their usual roles, stdlib idioms such as `strconv.ParseInt(v, 10, 64)`, log and error messages, struct tags, test fixtures. Whether log attribute keys become constants is decided first. Log keys became constants in `internal/logkey`; the rules live in the new `docs/go-conventions.md`.
- [x] Convention documented in the Go conventions doc
- [x] `mnd` and `goconst` enabled, `golangci-lint run` clean

### **done** [docs] Test layout convention (#95)
Go visibility is per package and a package is a directory, so unit tests stay next to the code they test (`foo_test.go` beside `foo.go`) to reach unexported code. End-to-end tests that drive the system from outside, through its exported API or binary, go in a top-level `tests/` directory behind an `e2e` build tag so `go test ./...` stays fast. Readability of the source tree is handled in the editor (e.g. Zed `hidden_files`), not by moving tests. Recorded as decision 019; `tests/` and a `make e2e` target arrive with the first e2e test.
- [x] Decision recorded in `docs/design-decisions.md`
- [x] Convention documented in the Go conventions doc, including the build tag and how to run e2e tests

### **done** [docs] Link PRs to their milestone and issue (#98)
Every PR should carry the milestone of the issue it implements and show under that issue's "Development". Closing keywords only fill "Development" for PRs into the default branch (`main`), and GitHub has no API to link an existing PR, so PRs into `dev` stay unlinked. Checked on #99: a branch from `gh issue develop` is listed under "Development" but is not promoted to a PR link, and the sidebar does not offer PRs into `dev` either. So create each branch from its issue with `gh issue develop` so the issue lists the branch, set the milestone when opening the PR, and let the PR point to the issue through `Closes #<number>`. `dev` stays a non-default branch so the repo's front page shows the released `main`. Document all of it in `CLAUDE.md` sections 6 and 7.
- [x] `CLAUDE.md` section 6 creates branches with `gh issue develop`
- [x] `CLAUDE.md` section 7 requires the milestone, explains what "Development" shows, and lists the checks to run after opening
- [x] The PR for this issue shows the milestone, and the issue lists its branch under "Development"

### **done** [ci] Release v0.2.5 (#105)
Publish v0.2.5 (decision 010) so `main` ships the M2.5 refactor: shared `workflow` package, reaper decoupled from Docker, config split, the ops listener on port 8081 (decision 018), no magic values, and the test layout (decision 019). Moves the Terraform default `mayfly_version` to `0.2.5` in the same change, because Terraform deploys the working-tree `compose.yaml`, which now points the reaper at port 8081, a port only the 0.2.5 image opens. Also marks the v0.2.1 release (#87) done in the draft, checked against the published release, the image manifest and `mayfly --version`.
- [x] `VERSION` is `0.2.5` on `dev` and merged into `main`
- [x] GitHub Release `v0.2.5` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.2.5` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.2.5`
- [x] Terraform default `mayfly_version` is `0.2.5`

## M3 - Observability and baseline

### **done** [observability] Prometheus metrics in the receiver, provisioner and reaper (#21)
Expose `/metrics`: queue time, boot time, job duration, workers alive, jobs by result, retries, reaped workers.
- [x] Metrics documented with names and units

### **done** [observability] Prometheus and Grafana deployment (#22)
Run both with Docker Compose or Terraform-managed config on the host.
- [x] Both come up with the system
- [x] Dashboard JSON provisioned from the repo

### **done** [observability] Grafana dashboard (#23)
Panels: queue time, boot time, job duration, workers alive, failure rate. A cost-per-job panel is added in M6.
- [x] Dashboard shows live data from a test run

### **done** [ci] Release v0.2.6 (#111)
Publish v0.2.6 (decision 010) so `main` ships the observability half of M3: Prometheus metrics in mayfly and the reaper (#21, decision 020), Prometheus and Grafana in the Compose deploy (#22, decision 021) and the Mayfly dashboard (#23). Moves the Terraform default `mayfly_version` to `0.2.6` in the same change, because Terraform deploys the working-tree `compose.yaml`, which now runs Prometheus against `/metrics` endpoints only the 0.2.6 image serves. Also marks the v0.2.5 release (#105) done in the draft, checked against the published release, the image manifest and `mayfly --version`.
- [x] `VERSION` is `0.2.6` on `dev` and merged into `main`
- [x] GitHub Release `v0.2.6` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.2.6` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.2.6`
- [x] Terraform default `mayfly_version` is `0.2.6`

### **done** [bench] Demo repo with benchmark workflows (#24)
Create a demo repo with realistic workflows (e.g. Go build and test, a Docker build, an npm install and test), all runnable on either hosted runners or Mayfly with one label change.
- [x] Workflows run on both runner types

`go-build` and `npm-test` ship; the canonical copy is in `bench/demo/` (`docs/demo-repo.md`). The Docker build is deferred: workers have no Docker daemon (decision 015), so it would only pass on hosted runners.

### **done** [bench] Benchmark harness and methodology (#25)
Script that triggers N runs, collects timings through the API (queue time, first-step time, total time), and outputs CSV plus a summary. Document warm-up, run count, and how medians are computed.
- [x] Methodology in `docs/benchmarks.md`
- [x] Re-running gives results within a stated variance

### [bench] Baseline results (#26, closed, superseded by #116)
Run the harness on GitHub-hosted runners and on unoptimized Mayfly. Record both in the benchmark table.
The first attempt on the Azure host was stopped after 25 of 48 jobs, too little to publish; the full run moved to #116.
- [ ] Table committed with date, host size and commit SHA

### **done** [bench] Azure baseline on the 2 vCPU host (#116)
Two full runs (`azure-a`, `azure-b`) of `hosted,mayfly` on `Standard_B2als_v2`, about 2 hours on the VM. Compare the runs, check the VM's CPU credits, explain the slow `go-build` on Azure, then record the baseline table.
- [x] Two full runs committed in `bench/results/`
- [x] `bench compare` result between the two runs recorded
- [x] CPU credit metric of the VM checked during the runs and the result noted
- [x] Cause of the slow `go-build` explained, or listed as open
- [x] Baseline table in `docs/benchmarks.md` and the README with date, host size, Mayfly image version and commit SHA

### **done** [ci] Release v0.3.0 (#118)
Publish v0.3.0 (decision 010) so `main` ships the end of M3: the benchmark demo workloads (#24), the `bench` harness and `classic` runner (#25) and the Azure baseline (#116). One minor version per milestone, so M3 gets 0.3.0 and the M3.5 refactor will ship as 0.3.5, as M2.5 did with 0.2.5. The runtime image is functionally the same as 0.2.6 (nothing under `cmd/mayfly`, the reaper, `compose.yaml` or the Dockerfile changed since), so this is a milestone marker. Moves the Terraform default `mayfly_version` to `0.3.0` to keep it aligned. Also marks the v0.2.6 release (#111) done in the draft, checked against the published release, the image manifest and `mayfly --version`.
- [x] `VERSION` is `0.3.0` on `dev` and merged into `main`
- [x] GitHub Release `v0.3.0` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.3.0` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.3.0`
- [x] Terraform default `mayfly_version` is `0.3.0`

## M3.5 - Code Refacto

### **done** [ci] Release v0.3.5 (#127)
Publish v0.3.5 (decision 010) so `main` ships the end of M3.5: the reaper split into one file per job, the startup and metrics helpers moved out of `main.go` and `provisioner.go`, and the file-by-file architecture guide (`docs/architecture.md`). One minor version per milestone, so the M3.5 refactor ships as 0.3.5, as M2.5 did with 0.2.5. No behaviour change since 0.3.0: the Go changes only move code between files, so the runtime image is functionally the same as 0.3.0 and this is a milestone marker. Moves the Terraform default `mayfly_version` to `0.3.5` to keep it aligned. Also marks the v0.3.0 release (#118) done in the draft, checked against the published release, the image manifest and `mayfly --version`.
- [x] `VERSION` is `0.3.5` on `dev` and merged into `main`
- [x] GitHub Release `v0.3.5` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.3.5` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.3.5`
- [x] Terraform default `mayfly_version` is `0.3.5`

## M4 - Optimization: startup

### **done** [worker] Pre-baked worker image (#27)
Image with common toolchains (Go, Node, Python) and frequently used Docker images already pulled. Reproducible build, versioned tags. The before and after measurement is done in the benchmark issue below.
- [x] Image published for amd64 and arm64 with versioned tags
- [x] Mayfly uses it by default

### **done** [worker] Warm pool of pre-started workers (#28)
Keep N idle workers registered and waiting, claim one per job, and refill in the background. Must respect the one-job-per-worker rule and security isolation.
- [x] Pool size configurable
- [x] A claimed worker is never reused

### **done** [provisioner] Pool sizing and scale-down (#29)
Simple policy for pool size (fixed minimum plus burst) and idle timeout so the host is not wasting resources.
- [x] Idle workers are retired after the timeout

### **done** [observability] Pool metrics (#30)
Add pool size, claim latency and pool-miss metrics to the dashboard.
- [x] Panels added

### **done** [provisioner] Handle late events for exited warm runners (#140)
A local run of the warm pool against GitHub showed a 5s job whose `completed` and then `in_progress` webhooks arrived after its runner's container had exited: the pool warned that the runner took no job and recorded no claim time. Idle retirement also logged an `ERROR` for the stop it asked for.
- [x] A warm runner whose events arrive after it exits is still recognised, in either order
- [x] A claim time is recorded once if the job had a reservation and its `in_progress` event arrives within the waiting period
- [x] "Exited without a job" is logged only if no event arrives within that period
- [x] Deliberately stopping a worker logs no `ERROR`
- [x] The docs say claim time includes notification delay, which can be most of it

### **done** [bench] Benchmark: image and warm pool (#31)
Run the harness for each step on its own and combined, and add rows to the table.
- [x] Image alone measured against the baseline (boot-to-first-step and total time), with the image size recorded
- [x] First step starts in under 10s (or the gap is explained)

### **done** [ci] Release v0.3.6 (#132)
Publish v0.3.6 (decision 010) so `main` ships the pre-baked worker image (#27, decisions 022 to 024) and the Azure benchmark of the image alone (#31) can pull it. A patch version, because it lands between milestones: 0.4.0 stays for the end of M4, once the warm pool exists. The release publishes `mayfly-worker:0.3.6` next to the `mayfly` image, and a 0.3.6 binary defaults to it. Moves the Terraform default `mayfly_version` to `0.3.6` to keep it aligned.
- [x] `VERSION` is `0.3.6` on `dev` and merged into `main`
- [x] GitHub Release `v0.3.6` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.3.6` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.3.6` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.3.6`
- [x] The deploy host can pull `mayfly-worker` (package visibility checked)
- [x] Terraform default `mayfly_version` is `0.3.6`

### **done** [ci] Release v0.3.9 (#143)
Publish v0.3.9 (decision 010) so `main` ships the warm pool (#28, #29, decisions 025 and 026), its metrics and dashboard row (#30, decision 027), the fix for late warm runner events (#140) and the Azure settings for the pool and worker image, which the rest of the benchmark (#31) needs. A patch version, because it lands before the end of M4: 0.4.0 stays for that, once the pool is benchmarked. Moves the Terraform default `mayfly_version` to `0.3.9` to keep it aligned.
- [x] `VERSION` is `0.3.9` on `dev` and merged into `main`
- [x] GitHub Release `v0.3.9` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.3.9` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.3.9` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.3.9`
- [x] The deploy host can pull `mayfly-worker` (package visibility checked)
- [x] Terraform default `mayfly_version` is `0.3.9`

### **done** [ci] Release v0.4.0 (#148)
Publish v0.4.0 (decision 010) so `main` ships the end of M4: the pre-baked worker image and the warm pool, benchmarked alone and combined on Azure (#31). With both, the first step starts after 5s at the median against 9.5-10s in the baseline, and the two demo workflows are on par with GitHub-hosted runners. One minor version per milestone, so M4 gets 0.4.0. No code change since 0.3.9, only the benchmark results and docs, so this is a milestone marker. Moves the Terraform default `mayfly_version` to `0.4.0` to keep it aligned.
- [x] `VERSION` is `0.4.0` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.0` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.0` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.0` published for amd64 and arm64
- [x] `mayfly --version` in the image prints `0.4.0`
- [x] The deploy host can pull `mayfly-worker` (package visibility checked)
- [x] Terraform default `mayfly_version` is `0.4.0`

## M5 - Optimization: caching and disk

### **done** [infra] Local cache server for `actions/cache` (#32)
Deploy a cache backend reachable only from workers. Account for the cache protocol version used by the current runner.
- [x] Cache hit demonstrated on the demo repo

### [security] Cache isolation per repo and branch
Scope cache keys by repo and branch (with a restricted fallback to the default branch) to prevent poisoning between repos or from PR branches.
- [ ] A test shows a PR branch cannot write to the default-branch cache

### [infra] Registry mirror
Pull-through mirror for Docker Hub (and ghcr.io if useful) configured on the worker Docker daemon.
- [ ] Image pull time measured before and after

### **done** [infra] Package mirror or proxy (#35)
Go module proxy and npm/pip mirror (e.g. Athens or Verdaccio, or a caching proxy).
- [x] Dependency install time measured before and after

### **done** [worker] tmpfs for hot directories (#36)
Mount `_work`, the Go build cache and `/tmp` on tmpfs, with a memory limit.
- [x] Measured gain and memory cost recorded

### **done** [bench] Benchmark: cache, mirror and tmpfs (#37)
Update the table and compare against the 30-50% target versus hosted runners.
- [x] Final numbers for each optimization step

### **done** [infra] Create the worker network before the deploy starts (#156)
With `cache_enabled = true`, a fresh host failed `compose up`: the `cache` service joins the external `mayfly-workers` network, which only mayfly created, at the first job. The deploy script now creates it first, with the bridge name the egress firewall matches.
- [x] A fresh host with `cache_enabled = true` deploys with no manual step
- [x] The network keeps the `mayfly-workers` bridge name, so the egress firewall still applies

### **done** [infra] Verdaccio is OOM-killed at its 256 MB limit (#176)
Under real npm load (the #37 run of 2026-11-29), Verdaccio went over its `mem_limit: 256m` fetching large tarballs such as `vite`: the kernel OOM killer stopped it 42 times and 11 of 20 Mayfly npm jobs failed with `ECONNRESET`. The limit is now 512m; a cold `npm ci` of the demo peaks at about 350 MiB. Athens stays at 256m (35 MiB for a cold `go mod download`).
- [x] A 10-job `npm-test` run through the proxy passes with no Verdaccio restart (`RestartCount` stays 0)

### **done** [bench] Detect jobs taken by another Mayfly instance (#177)
In the #37 run of 2026-11-29, the local dev Mayfly (stock runner image, warm pool on the demo repo) took about 70% of the Mayfly jobs meant for the Azure host: they reinstalled Go and used no proxies, and nothing flagged it. `MAYFLY_HOST_TAG` now puts a tag in runner names (`mayfly-azure-warm-a3f9c1`, Terraform default `azure`), and `bench run -host-tag` records a Mayfly job on another runner as `foreign` and stops after two in a row (decision 031).
- [x] A run with a second instance pooling the repo stops after two foreign rows

### **done** [ci] Release v0.5.0 (#184)
Publish v0.5.0 (decision 010) so `main` ships the end of M5: the local `actions/cache` server (#32), the off-by-default tmpfs (#36) and package proxies (#35), and the benchmark host tag (#177), with the final benchmark on Azure (#37). Mayfly gave the same medians in two runs, is on par with GitHub-hosted runners and 16-24% faster on the cached Go build, short of the 30-50% target on the demo workflows. One minor version per milestone, so M5 gets 0.5.0. No code change since 0.4.6, only the benchmark results and docs, so this is a milestone marker. Moves the Terraform default `mayfly_version` to `0.5.0` to keep it aligned.
- [x] `VERSION` is `0.5.0` on `dev` and merged into `main`
- [x] GitHub Release `v0.5.0` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.5.0` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.5.0` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.5.0`
- [x] Terraform default `mayfly_version` is `0.5.0`

### **done** [ci] Release v0.4.6 (#180)
Publish v0.4.6 (decision 010) with the Verdaccio memory fix (#176) and the benchmark host tag (#177, decision 031), so the final M5 benchmark (#37) runs on a released version that can spot jobs taken by another instance. Adds `MAYFLY_HOST_TAG`, the Terraform `host_tag` (default `azure`) and `bench run -host-tag`. Moves the Terraform default `mayfly_version` to `0.4.6` to keep it aligned.
- [x] `VERSION` is `0.4.6` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.6` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.6` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.6` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.6`
- [x] Terraform default `mayfly_version` is `0.4.6`

### **done** [ci] Release v0.4.5 (#173)
Publish v0.4.5 (decision 010) with the Go and npm package proxies (#35, decision 030), so the final M5 benchmark (#37) measures the complete stack on a released version. Adds `MAYFLY_GO_PROXY_URL`, `MAYFLY_NPM_REGISTRY_URL`, the `proxy` Compose profile and the Terraform `package_proxy_enabled` switch, off by default. Moves the Terraform default `mayfly_version` to `0.4.5` to keep it aligned.
- [x] `VERSION` is `0.4.5` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.5` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.5` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.5` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.5`
- [x] Terraform default `mayfly_version` is `0.4.5`

### **done** [ci] Release v0.4.4 (#168)
Publish v0.4.4 (decision 010) with the tmpfs fix of #166: the mounts allow exec, so jobs run with `worker_tmpfs_size` set. Moves the Terraform default `mayfly_version` to `0.4.4` to keep it aligned.
- [x] `VERSION` is `0.4.4` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.4` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.4` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.4` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.4`
- [x] Terraform default `mayfly_version` is `0.4.4`

### **done** [worker] tmpfs mounts are noexec, jobs cannot run binaries (#166)
With tmpfs on (v0.4.3), every job failed: Docker mounts tmpfs `noexec` by default, so `node_modules/.bin` scripts and `go test` binaries could not run. The mounts now add `exec`; `nosuid` and `nodev` stay.
- [x] A job that runs a binary from `_work` and from `/tmp` passes with tmpfs on

### **done** [ci] Release v0.4.3 (#163)
Publish v0.4.3 (decision 010) with worker scratch directories on tmpfs (#36, decision 029), so the M5 benchmark measures it on a released version. Adds `MAYFLY_WORKER_TMPFS_SIZE` and the Terraform `worker_tmpfs_size`, off by default. Moves the Terraform default `mayfly_version` to `0.4.3` to keep it aligned.
- [x] `VERSION` is `0.4.3` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.3` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.3` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.3` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.3`
- [x] Terraform default `mayfly_version` is `0.4.3`

### **done** [ci] Release v0.4.2 (#158)
Publish v0.4.2 (decision 010) with the deploy fix of #156: the deploy script creates the `mayfly-workers` network before `compose up`, so a fresh host with `cache_enabled = true` deploys without a manual step. Moves the Terraform default `mayfly_version` to `0.4.2` to keep it aligned.
- [x] `VERSION` is `0.4.2` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.2` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.2` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.2` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.2`
- [x] Terraform default `mayfly_version` is `0.4.2`

### **done** [ci] Release v0.4.1 (#153)
Publish v0.4.1 (decision 010) so the local cache server for `actions/cache` (#32, decision 028) ships as a release, and the M5 benchmark compares two released versions: 0.4.0 caching on GitHub's cloud against 0.4.1 caching locally. Adds `MAYFLY_CACHE_URL`, the runner patch in the worker image, the `cache` Compose profile and the Terraform `cache_enabled` switch, all off by default. Moves the Terraform default `mayfly_version` to `0.4.1` to keep it aligned.
- [x] `VERSION` is `0.4.1` on `dev` and merged into `main`
- [x] GitHub Release `v0.4.1` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [x] `ghcr.io/teddybertrand/mayfly:0.4.1` published for amd64 and arm64
- [x] `ghcr.io/teddybertrand/mayfly-worker:0.4.1` published for amd64 and arm64, with the runner patch applied
- [x] `mayfly --version` in the image prints `0.4.1`
- [x] Terraform default `mayfly_version` is `0.4.1`

## M6 - Hardening, docs and demo

### **done** [security] Threat model document (#38)
`docs/threat-model.md`: assets, trust boundaries, threats (fork PRs, runner escape, cache poisoning, secrets exposure, webhook spoofing) and mitigations.
- [x] Each threat maps to a mitigation or an accepted risk

### **done** [security] Resource limits on worker containers (#188)
Found by the threat model (boundary ③, denial of service): workers have no memory, CPU or process limit, and only `MAYFLY_WORKER_TIMEOUT` bounds a job. Set `Memory`, `NanoCpus` and `PidsLimit` in the worker's `HostConfig`, sized from the host and `MAYFLY_WORKERS`. Done with decision 032: 2g of memory with no swap and 4096 processes by default, CPU capped on request.
- [x] A job that forks or allocates without bound is stopped by its limits, and mayfly stays up

### **done** [security] Drop unneeded capabilities from workers (#189)
Found by the threat model (boundary ③, elevation of privilege): workers keep Docker's default capabilities and jobs are root inside through `sudo`. Drop the capabilities jobs do not need while keeping `sudo` working. Done with decision 032: 7 capabilities kept out of Docker's 14.
- [x] Workers run with a reduced capability set, and the demo workflows still pass

### **done** [security] Fork PR protection (#39)
Enforce private repos or trusted PRs only. Ignore or refuse jobs from untrusted forks. Done with decision 033: Mayfly serves only private repositories whose "run workflows from fork pull requests" setting is off, checked before every runner registration and at every pool sweep.
- [x] Test with a fork PR confirms no worker starts (tested by turning the fork setting on for `mayfly-demo` instead of opening a real fork PR: the idle warm runner was retired after 63s, a dispatched job was refused with no worker, and turning the setting off brought the pool back and ran the queued job)

### **done** [docs] Design decisions document (#40)
Why Go, why JIT, why Docker first, why this cache design, and what was left out. Written as `docs/design-overview.md`, a narrative that links to the numbered entries of `docs/design-decisions.md`.
- [x] Reviewed for accuracy against the code

### **done** [observability] Cost-per-job panel (#41)
Compute infrastructure cost divided by jobs run and show it on the dashboard. Done with decision 034: `MAYFLY_HOST_HOURLY_PRICE` (Terraform `host_hourly_price`, default 0.04) is exported as a gauge, and the dashboard's Cost row shows the cost per job, the host cost and the hours up.
- [x] Hourly price configurable

### [bench] 24h soak test (dropped)
Run a steady stream of jobs for 24h and check for orphans, leaks and memory growth. Dropped on 2026-11-29 as too time-consuming on the cloud host: #42 closed as not planned.
- [ ] Zero orphaned workers at the end

### **done** [ci] Run this project's own CI on Mayfly (#43)
Switch the project workflows to the Mayfly runner (keeping a hosted-runner fallback for the deploy job). Done with decision 035: the repository is public, so Mayfly serves it only as a listed trusted public repository that requires approval for every outside contributor's workflow. `ci.yml` runs on Mayfly while the repository variable `CI_RUNNER` is set and on hosted runners otherwise; `release.yml` stays hosted.
- [x] Recent runs visible on Mayfly runners (#196's `check` job ran on `mayfly-141734995863-60c3d9` and passed in 63s)

### **done** [docs] README with diagram, quick start and benchmark table (#44)
- [x] Quick start verified on a clean machine (a bare `ubuntu:24.04` container with only the listed prerequisites and the host's Docker socket: clone, `.env`, `make compose-dev`, `make smoke` and `make compose-down` passed; it found the port note now in the README)
- [x] Benchmark table with methodology link

### **done** [docs] Portfolio page for Mayfly (#45)
Replaces the demo GIF or video: a Mayfly page in the owner's portfolio with the architecture, dashboard screenshots, benchmark charts and the security model. Published at https://teddy-bertrand.vercel.app/projects/mayfly (French at `/fr/projects/mayfly`), and the README opens with a banner linking to it (#197).
- [x] Page published in the portfolio
- [x] Linked from the README

### [ci] Release v1.0.0 (#199)
Publish v1.0.0 (decision 010) so `main` ships the end of M6 and of the project: worker limits and dropped capabilities (#188, #189), the fork pull request protection and trusted public repos (#39, #43), the cost per job on the dashboard (#41), Mayfly running its own CI (#43), and the design overview, threat model and README (#38, #40, #44). M6 would be 0.6.0 under decision 010; the project is complete and its configuration is now stable, so it ships as 1.0.0 instead. Moves the Terraform default `mayfly_version` to `1.0.0` to keep it aligned.
- [ ] `VERSION` is `1.0.0` on `dev` and merged into `main`
- [ ] GitHub Release `v1.0.0` with `mayfly` binaries for linux/amd64 and linux/arm64 plus `SHA256SUMS`
- [ ] `ghcr.io/teddybertrand/mayfly:1.0.0` published for amd64 and arm64
- [ ] `ghcr.io/teddybertrand/mayfly-worker:1.0.0` published for amd64 and arm64, with the runner patch applied
- [ ] `mayfly --version` in the image prints `1.0.0`
- [ ] Terraform default `mayfly_version` is `1.0.0`

## M7 - Stretch: Firecracker (dropped)

Dropped on 2026-11-29 as not worth the effort for this project: the milestone and #46-#49 were closed as not planned. Kept below as the original plan.

### [stretch] Spike: run a job inside a Firecracker microVM
Feasibility check on the host (KVM available, kernel, rootfs).
- [ ] Go/no-go decision recorded

### [stretch] Firecracker worker backend behind the worker interface
- [ ] Backend selectable by config; jobs run in microVMs

### [stretch] Snapshot and restore for fast boot
- [ ] Restore time measured

### [stretch] Benchmark against the Docker backend
- [ ] Results added to the table and the design-decisions doc

## M8 - Beyond the demo: coverage and real load

After 1.0.0, the benchmarks still flatter Mayfly: two workloads whose toolchains the worker image bakes, one job at a time, one host size. M8 keeps Mayfly fast beyond those workloads and measures it under real load. Suggested order: #209 first, so every later run is visible, then #203 with #204, #206, #208, #207. #210 can come at any point; the earlier it lands, the more of these runs are watched live.

### **dropped** [bench] Python and apt workload in the demo repo (#205)
Closed as not planned: the cibench workloads in `bench/demo` (black, flask, pydantic) already cover Python jobs, and all benchmark runs happen once in #220.

Every benchmark so far uses Go and Node, the two toolchains the worker image bakes. Add a `python-test` workload in `bench/demo/python` that uses neither: `setup-python` on a version not in the image, `sudo apt-get install`, `pip install`, `pytest`, with the usual `runner` input. Measured on hosted and mayfly before #203 lands.
- [ ] Workload and workflow in `bench/demo` and `mayfly-demo`
- [ ] Baseline run recorded in `bench/results` and `docs/benchmarks.md`, before #203
- [ ] Step breakdown shows the cost of `setup-python`, apt and pip on mayfly against hosted

### **done** [worker] Learned worker image: toolchains, apt packages and actions (#203)
A job on a toolchain the image does not bake downloads it in every job, as do its actions and apt packages. Mayfly reads the stopped container (tool cache markers, explicit apt installs, `_work/_actions`), learns names only, and rebakes a derived image on the host from official sources, debounced when idle. One image per repository from #236 (decision 042), public actions only: private actions are deliberately not baked. Decision 036.
- [x] Decision 036 recorded
- [x] A job's toolchains, explicit apt packages and public actions are learned after it ends
- [x] The learned image is rebuilt when the host is idle and the warm pool moves to it
- [x] No file written by a job reaches the learned image
- [ ] A Python + apt workload in the demo repo measures the gain before and after (the after run is part of the final benchmark, #220)

### **done** [worker] Build the learned worker image from the learned toolchains (#228)
Third part of #203. A builder turns the learned toolchains into a worker image `FROM` the released one through `POST /build`: official URL and checksum per tool (one source file each), a generated Dockerfile with only validated values, a tag from the base version and a hash of the Dockerfile so the same list builds once. Not wired yet; the rebake trigger, pool switch, apt packages and actions are their own issues. Decision 036.
- [x] A learned list builds into a tagged image with the toolchains in `/opt/hostedtoolcache`
- [x] The same list gives the same tag and no second build
- [x] A name outside the allowlist or format never reaches the Dockerfile
- [x] A failed build is reported as an error
- [x] Decision 036 updated with the download-in-build choice

### **done** [worker] Rebuild the learned worker image when the learned list changes (#230)
Fourth part of #203. A loop builds the learned image at startup and after a quiet period following a newly learned toolchain, new workers start from it (falling back to the configured image if it vanishes), and superseded learned images are removed once unused. `MAYFLY_LEARNED_QUIET` sets the wait; `0` turns rebuilding off. Dropping toolchains unused for some days is deferred until Mayfly can see that a baked toolchain is used. Decision 036.
- [x] A newly learned toolchain leads to a rebuilt image after the quiet period, and not before
- [x] An unchanged list builds nothing
- [x] Workers started after a build use the learned image; a missing learned image falls back to the base
- [x] The superseded learned image is removed once unused
- [x] A failed build is logged and retried, and never stops jobs
- [x] Decision 036 updated with the trigger choices

### **done** [worker] Learn apt packages and actions (#232)
Fifth part of #203. After a job, Mayfly learns the explicit apt packages (from apt's `history.log`, dependencies marked automatic are skipped) and the public actions it used (names written by a job-completed hook baked in the worker image, decision 039), and the learned image bakes them: apt packages from the base image's own signed sources, actions fetched by SHA into `ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE`. Names only, never job files. Decisions 036 and 039.
- [x] Explicit apt packages of a finished job are learned
- [x] Public actions of a finished job are learned, through the hook of decision 039, with tmpfs on or off
- [x] The learned image installs the packages and holds the action archives; an unresolvable package or ref is skipped and logged
- [x] A job writing odd names into the learned files teaches nothing unsafe
- [x] No file written by a job reaches the learned image

### **done** [worker] Evict learned entries that jobs stopped using (#233)
Sixth part of #203. A learned image only grows. Mayfly notices when a learned entry is used, through the job-completed hook (toolchains from its `PATH`, actions from `_work/_actions`), and drops what is not used for a fixed time (3 days by default), so the image and the host disk stay bounded. apt packages have no use signal and are only capped. Decision 036.
- [x] Mayfly records when each learned toolchain and action is used, even when it is already baked
- [x] Something not used for the configured time (default 3 days) is evicted, and the next bake no longer holds it
- [x] The time is configurable (`MAYFLY_LEARNED_EVICT_AFTER`), and `0` turns eviction off
- [x] Open point settled in a decision update: a baked toolchain, package or action leaves no change when used, so per-entry use needs another signal than the image being started
- [ ] The hook's `PATH` report is seen on a real job (checked in the final benchmark, #220)

### **done** [worker] One learned image per repository (#236)
Part of #203. Reverses scope A of decision 036 (decision 042). The learned image is built from the union of every repository's jobs and shared by all workers, so one repository's jobs can read, and influence, what another's carry. Learn, build and route per repository instead: each repository gets its own learned image, built from its own jobs' toolchains, packages and actions, and a repository without one runs on the base image.
- [x] Decision 042 recorded
- [x] The learned list is kept per repository (`owner/name`); a job only teaches its own repository's list; the old single-list file is ignored and relearned
- [x] Each repository's list builds into its own image (tag with a repository hash, repository in a label), and a worker starts from the image of its job's repository
- [x] A repository without an image, or whose image is gone, runs on the configured base image
- [x] Each repository has its own quiet period; builds queue and run one at a time; at most `MAYFLY_LEARNED_MAX_REPOS` (default 10) repositories keep an image, the least recently used dropped
- [x] Eviction (decision 036) works per repository, and a repository with nothing left has no image
- [x] One repository's jobs cannot change or read another repository's list or image
- [x] Config, local-dev and architecture docs updated

### **done** [worker] Turn worker tmpfs on by default (#204)
The tmpfs benchmark showed every cell about 1 s faster on 12-14 s jobs, so the default of decision 029 is reversed. The default budget stays below `MAYFLY_WORKER_MEMORY`, and `0` keeps workers on disk. Action learning (decision 036) no longer reads `_work/_actions`: the job-completed hook of decision 039 writes to disk.
- [x] tmpfs is on by default in mayfly and Terraform, and can be turned off
- [x] Decision recorded (043), decision 029 marked as superseded for the default
- [x] Action learning (decision 036) still works with the default
- [x] README, `docs/benchmarks.md` and config docs state the new default

### **done** [infra] PyPI proxy for workers (#206)
The learned image removes the `setup-python` download, but `pip install` still downloads every package in every job. Add a Python proxy with the shape of decision 030 (optional Compose profile, off by default, Terraform switch, `PIP_INDEX_URL` set by mayfly), chosen through a design decision and sized from a measured cold install.
- [x] Decision recorded (044)
- [x] Proxy in Compose and Terraform, off by default; workers use it when it is on
- [x] Measured on a cold `pip install`, on and off (local, `docs/benchmarks.md`); the Python workloads of #220 will measure it through real workers

### **done** [bench] Worker CPU sweep in the benchmark page (#208)
Mayfly has only been measured on one Azure size. Let the benchmark page compare Mayfly at several `MAYFLY_WORKER_CPUS` values in one run: "Mayfly at 1, 2, 4 and 8 CPUs" show as separate computers on the same chart, and the page restarts the Mayfly under test with the next value between groups of jobs. This issue builds the tool only; the sweep itself runs in M10 (#272). A Docker CPU limit is not another machine, and the page says so next to the results.
- [x] CPU values picked on the page, under "Put Mayfly under pressure"; each becomes its own computer in the run, chart and CSV (e.g. `mayfly-cpu2`)
- [x] The schedule runs each Mayfly setting's jobs together, restarting Mayfly once per setting, and the usual Mayfly is restored afterwards
- [x] The setting used is recorded with each row, so runs can be compared later
- [x] Tests for the schedule and the restarts, with a fake Docker
- [x] `docs/benchmarks.md` covers the sweep and its limits

### **done** [bench] Burst jobs in the benchmark page (#207)
Every published number comes from one job at a time with `MAYFLY_WORKERS=1`. Add a burst mode to the harness and the page: send N jobs at once (e.g. 5, 10, 20) with a chosen `MAYFLY_WORKERS`, and record each job's queue and total time plus what Mayfly did: pool hits and misses, cold boots, and peak worker memory. This issue builds the tool only; the bursts run in M10 (#272).
- [x] "One at a time" or "N at once" chosen on the page; bursts dispatch together and are polled together
- [x] Pool hits and misses and cold boots read from Mayfly's `/metrics` before and after each burst; peak worker memory sampled through Docker; missing metrics (older releases) leave those columns empty
- [x] Burst results shown live (queue time per job, hits/misses) and written to the CSV or a side file
- [x] Tests for burst dispatch, polling and the metric deltas
- [x] `docs/benchmarks.md` covers burst mode

### **dropped** [ci] Run the benchmark as a GitHub Actions workflow (#209)
A benchmark run lasts up to 1h30 and runs as a local process, so only the person who started it can see its progress, and it stops if that session ends. Add a `workflow_dispatch` workflow in this repository that runs `cmd/bench run` on a GitHub-hosted runner, with the harness inputs (workflows, runners, iterations, host tag) as workflow inputs. The harness only dispatches and polls, so a hosted runner is enough, and minutes are free on a public repository. Progress is visible in the Actions tab, the summary is written to the job summary, and the CSV is kept as a run artifact. The token with Actions write on `mayfly-demo` is a repository secret, chosen through a design decision.
- [ ] Decision recorded: token type and scope, how a run's CSV reaches `bench/results`
- [ ] Workflow dispatchable with the harness inputs, timeout above the longest run
- [ ] The job summary shows progress during the run and the summary table at the end
- [ ] The CSV is uploaded as an artifact, even when the run fails or is cancelled
- [ ] `docs/benchmarks.md` "Running it" covers the workflow next to the local command

### **done** [bench] Live benchmark UI (#210)
A benchmark run lasts up to 1h30 and only shows log lines in a terminal, and setting one up takes knowing the workflows, the runner labels and the flags. Add `bench serve`, a local web UI that someone who does not write CI can use: pick the computers to compare (any Mayfly release among them), the jobs, and how careful to be, press Start, and see each job as it finishes, with median and range charts and plain-sentence findings updating live. New runners and jobs are added from the page. Past runs from `bench/results` open in the same view. Server-Sent Events push each job, htmx swaps in charts rendered by Go, and the server listens on localhost only.
- [x] Decision 038 recorded: SSE, htmx and Go SVG, localhost only with an Origin check, runner catalog, job catalog, version switch
- [x] `bench serve` starts a run from the form, one at a time, and writes its CSV and summary as `bench run` does
- [ ] Progress (jobs done of planned, failures) and charts update as each job finishes, without a reload
- [x] A run can be stopped from the UI, and the CSV keeps what was measured
- [x] Past runs listed in `runs.json` open in the same view
- [x] Runner types come from `bench/runners.json`, sent as a `runs_on` labels input; the page adds self-hosted runners
- [x] Jobs are the marked workflows of the demo repo; the page adds one from a template or pasted steps
- [x] Any Mayfly release from 0.2.0 can be picked; the page swaps it in for the run and restores the usual one
- [x] Readiness checks, a jobs/time/GitHub-minutes estimate, and findings as sentences
- [x] Tests for the event stream, the handlers, the catalogs and the version switch
- [x] `docs/benchmarks.md` "Running it" covers `bench serve`

## M9 - Measured gains on real workloads

M8 measures Mayfly beyond the demo workloads. M9 uses those numbers: it sets the release rules for 1.x, then measures them in one final benchmark. Mayfly stays a focused single-host system: one repository, one version, no test splitting, no core/agent split. Suggested order: #211 first, then #212 and #213; the final benchmark (#220) closes the milestone and is the only full benchmark run. Per-repository environment layers (#217) are already covered by the learned image per repository (#238).

### **done** [bench] Real-repository benchmark with a step breakdown (#211)
The brief sets the 30-50% target "on a real repo", but every published number comes from demo jobs of about 13 s, where only about 8 s of work is left to save. The eleven `cibench-*` real-project jobs (added in #210) are the workloads. Show how long each step takes on hosted and Mayfly, from one Quick look run of a few of them: the breakdown decides whether the Go build cache (#216) is worth building, so it comes early in M9. The publishable numbers come from the final benchmark (#220).
- [x] Step breakdown (setup and toolchains, dependency install, compile, tests) shown for a run, on the page or in its summary
- [x] One Quick look run of a few `cibench-*` jobs on hosted and Mayfly, recorded in `bench/results`
- [x] Recommendation written up from the breakdown: build #216 or not, with the compile share of each workload

### [bench] Final benchmark: every workload (#220)
Benchmark runs are slow and cost GitHub minutes, so M8 and M9 build the tools and this issue runs the main comparison once, at the end of M9, from MayflyBench (#256 removed Mayfly's own `bench serve`): the demo and the eleven real-project jobs at the Publishable preset on hosted and the final Mayfly release (its release candidate counts, when the code is the same), the release before it as a reference. Classic is left out: it keeps state between jobs, so its times are not comparable with runners that start clean. Two runs (A and B) of the main comparison, as before, so the numbers can be repeated. It also holds the measurements of the two Rust changes, on `fd`: the learned Rust toolchain (#246), compared with the release before it, and the crate proxy (#247) on and off. MayflyBench forces the proxies off, so it needs a way to turn one on, and it must wait for the learned image to be rebuilt after the warm-up.
- [ ] Main comparison A and B recorded in `bench/results`, listed in `runs.json`
- [ ] `fd` measured before and after Rust toolchain learning (#246), and a job seen learning it
- [ ] `fd` measured with the crate proxy on and off (#247)
- [ ] Hosted times checked against runner-benchmark's published GitHub-hosted numbers (CC BY 4.0, credited)
- [ ] Go build cache (#216) decided from the compile times: build it or close it as not planned
- [ ] `docs/benchmarks.md` and the README results updated
- [ ] 0 failed jobs, or each failure explained

### **done** [worker] A learned Rust toolchain breaks jobs that set up no toolchain (#275)
Once a repository's learned image holds Rust, `cargo` is on `PATH` with no default toolchain, so a job that builds Rust without a setup step (`pydantic-core` in the 1.2.0-rc.1 benchmark) fails. Set a default, as hosted runners do, and have the job hook report it only when Rust was used, so unused toolchains are still evicted.
- [x] A job with no toolchain setup step builds with the learned image
- [x] A toolchain no job uses is still evicted
- [x] Decision 036 updated
- [x] Verified on a learned image

### **done** [infra] Group containers by role and drop the classic runner (#277)
Docker Desktop groups containers by Compose project, and `compose.yaml` was one project with a dozen services. Move the package proxies to their own project and drop the classic runner, which the benchmark no longer uses. Prometheus and Grafana stay with Mayfly, because Prometheus scrapes it over the Compose network.
- [x] The proxies run as their own project, with their volumes kept
- [x] The cloud deploy starts and stops both projects
- [x] The classic service, script and Make targets removed
- [x] Docs and decision 047 written

### **done** [infra] pnpm does not use the npm registry proxy (#279)
pnpm 12 does not read `npm_config_registry`, so a pnpm job went to registry.npmjs.org even with `MAYFLY_NPM_REGISTRY_URL` set (57 s of the Vue job's `pnpm install` in the 2026-12-18 run). pnpm reads `pnpm_config_registry`; workers now get both variables. A new worker variable changes no setting, so no major release.
- [x] A pnpm job with the proxy on sends its registry requests to the proxy (Verdaccio log shows them)
- [x] The exact variable checked with the pnpm version of the Vue job (12.4.2)
- [x] Test in `internal/proxy` for the worker variables
- [x] `docs/` and decision 030 updated if the behaviour changes
- [ ] Vue `pnpm install` measured with a warm proxy, and the result noted

### **done** [docs] SemVer contract for 1.x (#212)
v1.0.0 promises stable settings, but nothing lists what counts as a breaking change. Write down the public contract: `MAYFLY_*` settings and their defaults, Terraform variables, metric names, `mayfly.*` labels and the `mayfly-` runner name prefix. Add the deprecation rule: keep the old name with a warning for one minor release, then remove it in the next major. Apply it to what is already on `dev`: tmpfs on by default (#240) changes a default, so it is a breaking change under this contract; decide the next version number (2.0.0, or tmpfs behind a setting).
- [x] Decision recorded, decision 010 updated
- [x] Contract and deprecation rule in the docs
- [x] What is on `dev` checked against it, and the next version number decided

### [ci] Release 1.1.0 (#253)
First release under the 1.x contract: learned worker images, the optional PyPI proxy, a C compiler in the worker image and the fixes since 1.0.0.
- [x] `VERSION` and the Terraform default are 1.1.0
- [ ] `dev` merged into `main` and v1.1.0 published
- [ ] Published archives and images checked

### **done** [ci] Pre-release images for testing on Azure (#213)
Images are only published from `main` (decision 023), so testing an unreleased image on Azure, such as the next 1.x candidate before it is tagged, needs a manual workaround. Add a `workflow_dispatch` that publishes `X.Y.Z-rc.N` images from `dev`, never tagged `latest`.
- [ ] Pre-release images published from `dev` on demand, never tagged `latest`
- [x] Release docs explain when to cut one
- [x] Decision 023's open point closed

### **dropped** [worker] Default tmpfs is too small for real projects (#249)
Closed as not planned: #250 already turned tmpfs back off by default (decision 043 updated), and the `cli` job passed with the default settings in 634 s. Sizing tmpfs from what jobs use is #258.

### **done** [worker] Add a C compiler to the worker image (#244)
Jobs that need a C compiler (`go test -race`, cgo, Rust and C/C++ builds) failed on a worker while they passed on hosted runners; #211's real-project jobs need it. Decision 022 listed `gcc` and `g++`, but they were never installed.
- [x] `gcc`, `g++`, `make` and `pkg-config` in the worker image
- [x] `zstd` in the worker image, as on hosted runners, for `actions/cache`
- [x] Decision 022 updated with the image size before and after

### **done** [refacto] One place per learned tool and per proxy (#248)
Adding a learned toolchain means editing three tables (supported tools, download sources, allowed download bases) plus Python special cases in rendering and validating the image. Adding a proxy means wiring it by hand through the Go settings, the worker environment, `compose.yaml` and Terraform. Make each one a single definition before Rust adds another special case (#246, #247). No behaviour change.
- [x] One file per learned tool says how to download, check and install it, registered in one place
- [x] One Go list gives each proxy's setting and worker variables; Compose and Terraform still list their services
- [x] The rendered Dockerfile and worker environment are unchanged, checked by tests
- [x] Done before #246 and #247

### **done** [worker] Learn Rust toolchains (#246)
Rust jobs download the compiler in every job (14 s on `fd` in a #211 run, about 1 s on a GitHub-hosted runner). Mayfly learns only Go, Node and Python (decision 036), and Rust is installed by `rustup` outside the tool cache. Learn which toolchain a repository's jobs use and bake it into that repository's learned image. Names only, downloaded from the official site, as for the other tools. The job-completed hook reports `rustup`'s default toolchain; stable and exact versions, no nightly; components and extra targets stay downloaded by the job. Known limit: a toolchain chosen only by a `rust-toolchain.toml` file is not learned.
- [x] A job using stable or an exact version is learned
- [x] The learned image installs it with `rustup` from the official site, checksum verified
- [x] A baked toolchain that jobs stop using is evicted
- [x] A new stable release is picked up at a later rebuild
- [x] Decision 036 updated (`fd` before and after moved to #220)

### **done** [infra] Rust crate proxy for workers (#247)
Workers have proxies for Go (decision 030), npm and PyPI, but none for Rust, so every job downloads its crates from crates.io. Add an optional one, shaped like the others: a Compose profile on the `workers` network, a Terraform switch, off by default. To decide before building: which proxy software (a new dependency), and whether Cargo can be pointed at it by environment variables alone or needs a config file in the worker. The toolchain download itself is #246.
- [x] Decision recorded: proxy software and how workers are pointed at it
- [x] Off by default, with a Compose profile and a Terraform switch
- [x] A job cannot change what another job downloads through it
- Measured on `fd`, on and off: moved to #220

### **done** [refacto] Link MayflyBench and remove the bench web UI (#256)
[MayflyBench](https://github.com/TeddyBertrand/MayflyBench) now holds the benchmark website, so Mayfly's own web UI (`bench serve`, decision 038) is no longer needed. The bench tool is outside the 1.x contract, so removing it needs no major release. Remove `internal/benchui` with its templates and vendored scripts, the `bench serve` command, the Compose `bench` profile and `bench_token` secret, `bench/runners.json` and the live UI docs. Keep `bench run`, `summary` and `compare`, the demo workflows and `bench/results`. (Done with one change: `bench/runners.json` stays, because `bench run` reads it for each runner type's labels; only its UI-only code went, with `docker.Control` and the chart, history and manifest code.) Before removing: MayflyBench is pushed, #220 is run first or its bursts and CPU sweep have another home, `scripts/bench-phases.sh` is rewritten on `bench run`, and MayflyBench is public or the link is worded for visitors who cannot open it.
- [x] README and docs/benchmarks.md point to MayflyBench
- [x] The web UI, its command, Compose service and secret are gone
- [x] Decisions 037 and 038 marked superseded
- [ ] CI passes and the code map is up to date

### **dropped** [worker] Per-repository environment layers (#217)
Closed as already done: #238 (decisions 036 and 042) builds one learned image per repository, which is what this issue planned. The remaining idea, an optional recipe file declared on the default branch, would be a new trust decision rather than a layer, and is not planned.

## M10 - Adaptive worker sizing

M9 ends with tmpfs off by default because a fixed size either wastes memory or fails real projects. M10 sizes workers from what a repository's finished jobs used, after measuring that it pays off. It also holds what keeps the host safe under load: the memory guard (#214), the pool sized from demand (#215) and the burst and CPU measurements (#272). The Go build cache (#216) waits here until the final benchmark (#220) says whether to build it.

### [worker] Size tmpfs from what a repository's jobs used (#258)
`MAYFLY_WORKER_TMPFS_SIZE=auto`: record what each repository's finished jobs used and turn tmpfs on, sized to fit, only when it fits with a margin. Step 1 is to measure: run the same release with tmpfs off and on (same memory, cache and 3 tries) on Rust, web and Python, then Go with enough memory. If tmpfs gains about 1 s per job, as on the demo jobs, stop and record it; build the rest only if the gain is about 10% or more. The profile is per repository, like learned images (decision 042), and records each folder's size and the container's peak memory, with a margin. A repository whose folders end nearly full goes back to disk. The host's memory must fit the sum of its workers (#214). It is opt-in, so a minor release.
- [ ] tmpfs gain measured on Go, Rust, web and Python, and the numbers in docs/benchmarks.md
- [ ] Decision recorded, build or stop
- [ ] If built: `auto` sizes from measured use and falls back to disk when a folder ends nearly full
- [ ] If built: the `cli` job passes with `auto` and no manual sizes

### [provisioner] Startup guard for the host's memory (#214)
The host can run `MAYFLY_WORKERS` cold workers plus up to `MAYFLY_POOL_MAX` warm runners per repository, each capped at 2g (decision 032), and nothing checks that the total fits the host. This is the small version of option C of decision 026: at startup, compare the worst case with the host's memory and refuse to start or warn clearly. No change to scheduling and no new metric; a runtime budget stays out unless the burst benchmark (#272) shows an OOM.
- [ ] The check refuses or warns on a configuration that cannot fit, with tests
- [ ] The message names the setting to lower
- [ ] One line in decision 026 and in the configuration docs

### [provisioner] Pool sized from demand (#215)
Starting a Docker container takes seconds, so a burst above the idle pool will miss it; `MAYFLY_POOL_SIZE` and `MAYFLY_POOL_MAX` are fixed numbers, and this lets the pool adapt to the traffic it sees. Option B of decision 026: each miss raises a repository's idle target by one, up to `MAYFLY_POOL_MAX`, and runners above the minimum that stay idle are retired. A small planner sets the pool's targets from above, so `pool.go` keeps its current job. Built before the burst benchmark (#272), which shows the miss rate before and after.
- [ ] Decision 026 updated
- [ ] Target rises on misses and decays when idle, with tests
- [ ] A small burst run shows the miss rate before and after

### [bench] Bursts and worker CPU sweep (#272)
Split from #220. Every published number comes from one job at a time, on one worker size. Run the two tools built in M8 once, from MayflyBench: bursts of 5, 10 and 20 jobs (#207) and the worker CPU sweep (#208), with the limit that a Docker CPU limit is not another machine. The bursts run with a fixed pool, then with the pool sized from demand (#215), and show whether an out-of-memory failure calls for more than the startup guard (#214).
- [ ] Bursts and CPU sweep recorded in `bench/results`, with their limits stated
- [ ] Decision 026 updated with the miss rate before and after (#215)
- [ ] 0 failed jobs, or each failure explained

### [infra] Go build cache through `GOCACHEPROG` (#216)
Decide after the final benchmark (#220): build it if compilation is still a main cost with a working cache, otherwise close it as not planned. The first breakdown (#211) did not show it, on too few runs to close the question. Go can send its compile and test cache to an external program. Mayfly sets it through a worker environment variable, as it sets `GOPROXY`, so workflows do not change. Results are shared per compile step, not as whole tarballs, and across branches. Only default-branch runs may write; any job in the same repository may read.
- [ ] Decision recorded: Go version required, existing tool or a small server in a third `cmd/`, how writes are scoped
- [ ] Off by default, with a Compose profile and a Terraform switch
- [ ] A job on a feature branch cannot write entries the default branch reads
- [ ] Measured on the real repository and on `go-build`, on and off
