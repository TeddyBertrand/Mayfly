# Threat model

What an attacker could do to a Mayfly deployment, and what stops them. Each threat ends in a mitigation that exists in the code or the deploy, or in a risk accepted on purpose. Written for release 0.5.0 on the Azure host of decision 014; checked against the code on 2026-11-29.

The method is STRIDE per trust boundary: every place where data crosses from a less trusted zone into a more trusted one is walked through the six categories (Spoofing, Tampering, Repudiation, Information disclosure, Denial of service, Elevation of privilege). Cells that do not apply are left out.

## Scope and assumptions

- One host runs everything: Caddy, mayfly, the reaper, Prometheus, Grafana, the cache server and the package proxies, and the workers.
- **A CI runner runs code that Mayfly did not write, by design.** Whoever controls a job's steps controls a process inside a worker. Most of this model is about keeping that process inside its container.
- The repositories that use Mayfly are private or only run trusted pull requests. Fork pull requests are boundary ④, and the protection itself is #39.
- The owner's GitHub account, the GitHub App's settings and the Azure subscription are trusted. Their compromise is out of scope.

## Assets

| Asset | Why it matters |
|---|---|
| GitHub App private key | Registers runners on every repository the App is installed on, so whoever holds it can take those jobs and their secrets |
| Webhook secret | Lets a sender pass as GitHub and make Mayfly start workers |
| VM managed identity | Reads the secrets in Key Vault (decision 017); reachable through the instance metadata service |
| The host | Root on it means the Docker socket, both secrets and the identity |
| Cache and proxy contents | A tampered entry runs inside a later build of the same or another repository |
| Job integrity and secrets | A job's repository secrets and its output must not leak to, or be changed by, another job |
| The Azure bill | A host that runs flat out, or runs longer, costs money |

## Trust boundaries

```
  GitHub                               Azure VM
 ┌──────────────────┐  ① webhook     ┌───────────────────────────────────────────┐
 │ webhooks          │──HTTPS+HMAC──►│ Caddy :443 ──► mayfly (receiver, provisioner)
 │ REST API          │◄──App key─────│                  │ Docker socket           │
 └──────────────────┘  ② API calls   │                  ▼                         │
          ▲                          │  ┌──────────── ③ ──────────────────────┐   │
          │ ④ the job's steps        │  │ worker: runs the workflow's code     │   │
 repo or PR author ──────────────────┼─►│ → cache, Athens, Verdaccio (same net)│   │
                                     │  │ → internet, through egress rules     │   │
                                     │  └──────────────────────────────────────┘   │
                                     └───────────────────────────────────────────┘
```

1. **Internet to the receiver.** Anyone can reach port 443.
2. **Mayfly to GitHub and Azure.** Mayfly holds the App key and reaches Key Vault through the VM's identity.
3. **Worker to the host and the network.** The workflow's code runs here, with root inside the container.
4. **Job author to the job.** Whoever can make a workflow run on Mayfly chooses the code that boundary ③ has to contain.

## ① Internet to the receiver

| | Threat | Mitigation or accepted risk |
|---|---|---|
| S | A forged `workflow_job` event makes Mayfly start workers | Every delivery is checked with HMAC-SHA256 of the body and the webhook secret, compared in constant time (`internal/receiver/signature.go`); a bad signature gets 401 |
| T | A delivery is changed in transit | HTTPS through Caddy with a Let's Encrypt certificate (decision 016), and the HMAC covers the whole body |
| T | A captured delivery is replayed | The delivery ID is deduplicated for 72h, GitHub's redelivery window, and the provisioner refuses a job ID it already tracks (`internal/receiver/dedupe.go`). **Accepted:** after a restart the deduper is empty, so a replayed `queued` event for a job that GitHub already gave to another runner can start a worker that registers and then idles until the pool or worker timeout removes it. It cannot run anything without a job |
| I | The ops endpoints (metrics, health) or Grafana leak internal state | Mayfly's 8080 and Grafana's 3000 bind to `127.0.0.1`; the ops listeners (8081, 8082) are not published (decision 018, 021). The NSG opens only 22 from the owner's address, 80 and 443 (decision 016) |
| D | A flood of requests or large bodies | Bodies over 1 MiB get 413 (`maxWebhookBody`); unsigned requests stop at the HMAC check before any work. **Accepted:** there is no rate limit in front of the receiver, so a large flood can still use the host's CPU and bandwidth |
| D | A flood of valid jobs (from a trusted repo) queues up | The queue holds 100 jobs and answers 503 beyond that (`MAYFLY_QUEUE_SIZE`). At most `MAYFLY_WORKERS` cold workers plus `MAYFLY_POOL_MAX` warm runners per pooled repository run at once (decision 026) |

## ② Mayfly to GitHub and Azure

| | Threat | Mitigation or accepted risk |
|---|---|---|
| S | Someone registers runners as the App | Only the holder of the App key can; it lives in Key Vault (decision 017) and reaches mayfly as a Compose secret file in `/run/secrets`, never in the environment, the image or the Terraform state |
| T | Mayfly's own binary or image is changed | Images are pinned by version (decisions 009, 023) and built by the release workflow from `main`. **Accepted:** images are not signed, and the deploy trusts GHCR and the tag |
| R | No record of which job ran where | Each worker carries labels for job ID, runner name, repository and owner instance (`internal/worker/docker/backend.go`), and every log line has the job ID and runner name (`internal/logkey`). **Accepted:** logs stay on the host and are lost with it |
| I | The App key or JIT config leaks through logs | `JITConfig` redacts itself in `String` and `LogValue`; the JIT config goes to the worker in its environment, not on its command line, so it is not in the host's process list |
| E | Mayfly's container is used to take the host | It runs read-only, with `cap_drop: ALL` and a non-root user. **Accepted:** it has the Docker socket to start workers, which is root-equivalent on the host (decision 015). Anyone who controls mayfly controls the host |

## ③ Worker to the host and the network

The workflow's code runs as `runner`, which has passwordless `sudo` in the worker image (as on GitHub-hosted runners, which jobs expect). So inside the container a job is root, and the container boundary is the only wall.

| | Threat | Mitigation or accepted risk |
|---|---|---|
| S | A job calls GitHub as the App | The App key is never mounted in a worker; a worker gets only its own single-use JIT config |
| T | A job poisons the cache for another repository or branch | The cache server (decision 028) checks each job's runtime token and scopes entries per repository and branch, according to its documentation, as noted in `compose.yaml`. **Accepted:** not verified by a test. #33, which was to test it, was closed as not planned, so this rests on the vendor's description |
| T | A job poisons the package proxies | Athens and Verdaccio only cache what the public registries serve, and Go checks every module against the checksum database, which Athens proxies (decision 030). **Accepted:** an npm package is checked against the lockfile's integrity hash only when the repository has a lockfile |
| T | A job leaves something behind for the next job | Every worker is a new container, removed when its job ends (`AutoRemove`), and a warm runner serves one job. Nothing on the worker's disk survives the job |
| I | A job reads the VM identity's token from the instance metadata service, then Key Vault | iptables drops worker traffic to `169.254.0.0/16` and to the Azure wire server `168.63.129.16` (decision 016, `mayfly-egress` in `cloud-init.yaml`) |
| I | A job reaches the host or the private network | The same rules drop new connections from the worker bridge to the host (INPUT) and forwarded traffic to the VNet, 10/8, 172.16/12, 192.168/16 and 100.64/10. mayfly, Prometheus and Grafana are on other networks |
| I | A job reads another job's secrets | Each job runs in its own container with its own JIT config and token. **Accepted:** workers share one bridge, so a job can open connections to another worker, such as an idle warm runner. Workers listen on no port, so there is nothing to connect to |
| D | A job exhausts the host: memory, processes, disk, CPU | Only time is bounded: `MAYFLY_WORKER_TIMEOUT` stops a job. **Gap, planned in #188:** the worker container has no memory, CPU or process limit, so one job (a fork bomb, a runaway test) can starve mayfly and the other services. See [gaps](#gaps-and-follow-ups) |
| E | A job escapes its container to the host | Workers are not privileged, get no host path and no Docker socket, and the egress rules hold even for root in the container. **Gap, planned in #189:** workers keep Docker's default capabilities, so a kernel or runtime flaw is the only thing between a job and root on the host. See [gaps](#gaps-and-follow-ups) |

## ④ Job author to the job

| | Threat | Mitigation or accepted risk |
|---|---|---|
| S, E | A stranger opens a pull request from a fork and its workflow runs on Mayfly, with everything boundary ③ allows | Today, only by scope: Mayfly is meant for private repositories, where forks need the owner's access, or for repositories whose settings require approval for fork workflows. **Open:** #39 makes Mayfly refuse such jobs itself |
| I | A workflow from a fork reads the repository's secrets | GitHub does not give repository secrets to `pull_request` workflows from forks. A `pull_request_target` workflow does, and checking out the PR's code in it is the repository owner's mistake to avoid; Mayfly cannot tell |
| D | Anyone who can trigger workflows runs many long jobs on the owner's bill | The queue and worker caps of boundary ①, and the worker timeout. **Accepted:** there is no per-repository quota |

## Gaps and follow-ups

| Gap | Boundary | Answer |
|---|---|---|
| No memory, CPU or process limit on workers | ③ D | **Planned:** #188 sets `Memory`, `NanoCpus` and `PidsLimit` in the worker's `HostConfig`, sized from the host and `MAYFLY_WORKERS` |
| Default capabilities on workers | ③ E | **Planned:** #189 drops the capabilities jobs do not need. `sudo` stays, since jobs expect it, so `no-new-privileges`, which breaks setuid, is not set |
| Cache scoping not tested | ③ T | **Accepted:** scoping rests on the cache server's documented behaviour, as decided when #33 was closed as not planned |
| Fork pull requests | ④ | **Planned:** #39 |

## Not covered

- A compromised GitHub account, GitHub App configuration or Azure subscription.
- The supply chain of base images and dependencies beyond pinned versions: images are not signed or scanned.
- Physical or hypervisor-level attacks on Azure.
- Several hosts: everything here assumes one.
