# Demo repo

The benchmark target is [`TeddyBertrand/mayfly-demo`](https://github.com/TeddyBertrand/mayfly-demo), the only repository the GitHub App is installed on ([github-app.md](github-app.md)). It is private, so its canonical copy lives here in [`bench/demo/`](../bench/demo/) and is pushed to it.

## Workflows

| Workflow | Work | Runner types |
|---|---|---|
| `go-build` | Toolchain setup, `go mod download` (chi, uuid, testify), build, vet, test | hosted, mayfly, classic |
| `npm-test` | Toolchain setup, `npm ci` (vitest, 67 packages), test | hosted, mayfly, classic |
| `go-build-cached` | Same as `go-build`, with `setup-go` caching modules and build cache | hosted, mayfly, classic |
| `npm-test-cached` | Same as `npm-test`, with `setup-node` caching the npm download cache | hosted, mayfly, classic |
| `mayfly-smoke` | One echo step | mayfly |
| `mayfly-long` | Sleeps 10 minutes, for reaper and shutdown tests | mayfly |
| `cibench-*` (11) | Real CI jobs of open-source projects at pinned commits: black, cli, codex-lint, fd, flask, guava, monorepo, pydantic, ts, vite, vue | any; first run planned for the final M9 benchmark |

### The full benchmark (`cibench-*`)

The eleven `cibench-*` workflows come from [vitko-inc/runner-benchmark](https://github.com/vitko-inc/runner-benchmark) at commit `c324412` (the source of cibench.com), under the Apache License 2.0; its text is in [`bench/demo/LICENSE-runner-benchmark`](../bench/demo/LICENSE-runner-benchmark). Each checks out a real project at a pinned commit and runs one of its upstream CI jobs, with the project's own changes for portability marked `PORTABILITY`. Mayfly changes three things only, listed in each file's header: the `# mayfly-bench-*` lines, `runs-on` reading a JSON label list through `fromJSON`, and the `tag` input made optional. `cibench-cli` also has a "Compile tests" step (`go test -run '^$'`) that builds the test binaries before running them, so compile time can be read apart from test time (#211); the tests then reuse Go's build cache, but link their binaries a second time. Their optional steps (warm starts, test splitting, provider caches) stay in, off by default, so a run is the same job they measured and their published GitHub-hosted times (CC BY 4.0) can be compared with ours. Their twelfth workload, a Mastodon image build, needs a Docker daemon in the job and is left out. The `# mayfly-bench-group: Full benchmark` line makes `bench serve` show them as one set with a button that picks them all. The project publishing them sells one of the runner services it ranks, so their workloads are reused, their claims are not.

The benchmark workflows are `workflow_dispatch` only and take a `runs_on` input: the runner labels as a JSON string. It drives the one line that differs between runner types:

```yaml
run-name: go-build on ${{ inputs.runs_on }}
runs-on: ${{ fromJSON(inputs.runs_on) }}
```

`fromJSON` turns the string into a label list. `bench` sends the labels of each runner type from [`bench/runners.json`](../bench/runners.json), so a new runner type needs a catalog entry and no workflow change. Until M8 the workflows took a `runner` name and held the name-to-labels table themselves; that table moved to the catalog so the UI can add runners (decision 038). `classic` is the stock long-lived self-hosted runner from [benchmarks.md](benchmarks.md#runner-types). `run-name` puts the labels in the run title, so runs are easy to tell apart in the UI. Mayfly ignores the `workflow_job` events of hosted and classic runs, because their labels do not include `mayfly` (`MAYFLY_RUNNER_LABELS`).

A workflow is listed by `bench serve` when its first lines are `# mayfly-bench-title:` and `# mayfly-bench-description:` comments. Jobs added from the page are committed here under `.github/workflows/` with the same header around the pasted steps.

```bash
gh workflow run go-build -R TeddyBertrand/mayfly-demo -f runs_on='["self-hosted","mayfly"]'
gh run list -R TeddyBertrand/mayfly-demo --workflow go-build
```

## Keeping the comparison fair

All runner types do exactly the same work:

- **Same OS.** `ubuntu-24.04` on the hosted side; the worker image (`actions-runner`), which the classic runner also uses, is Ubuntu 24.04 too.
- **Pinned toolchains.** Go `1.27.4` and Node `24.22.3`, so a new release between runs does not change the work.
- **No caching.** `setup-go` has `cache: false` and `setup-node` gets no `cache` input, so every run downloads modules and packages. This is the unoptimized baseline. Caching is measured with the `-cached` variants (M5, decision 028), which differ only by their cache inputs, so the baseline stays comparable: hosted runs use GitHub's cache, Mayfly runs the local cache server. The classic runner is the one exception by nature: it keeps its tool cache (`_work/_tool`) between jobs, so `setup-go` and `setup-node` download only once. That persistent state is what it stands for in the comparison.
- **No cgo, no `-race`.** The demo workloads set `CGO_ENABLED=0` on both sides, as the published results come from a worker image with no C compiler. The image has one since #244.
- **Private repo.** Hosted runners for private repositories have 2 vCPU and 7 GB, close to the 2 vCPU `Standard_B2als_v2` benchmark host. Public repositories get 4 vCPU, and a public repo would also let outside contributors aim workflows at the self-hosted runners.

## Not covered yet

A Docker build workload. Workers have no Docker daemon: the socket is root-equivalent on the host (decision 015), so a `docker build` job would only pass on hosted runners. It needs a sandboxed builder in the worker first.

## Syncing to the demo repo

Change the files in `bench/demo/` first, then copy them over a clone of the demo repo. `--delete` makes the clone match exactly, so a workflow removed here is removed there.

```bash
git clone git@github.com:TeddyBertrand/mayfly-demo.git /tmp/mayfly-demo
rsync -a --delete --exclude .git bench/demo/ /tmp/mayfly-demo/
git -C /tmp/mayfly-demo status
```

Then commit and push in the clone. To check the workloads locally before pushing:

```bash
(cd bench/demo/go && CGO_ENABLED=0 go test ./...)
(cd bench/demo/node && npm ci && npm test)
```

`bench/demo/go` is its own Go module, so Mayfly's `go build ./...`, tests and lint never include it.
