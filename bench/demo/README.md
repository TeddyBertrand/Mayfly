# mayfly-demo

Benchmark target for [Mayfly](https://github.com/TeddyBertrand/Mayfly). The canonical copy lives in Mayfly's `bench/demo/`; see `docs/demo-repo.md` there.

Every benchmark workflow is started by hand and takes a `runs_on` input: the runner labels as JSON, which `bench` sets from Mayfly's `bench/runners.json`. `["ubuntu-24.04"]` runs on GitHub's computers, `["self-hosted","mayfly"]` on Mayfly, `["self-hosted","classic"]` on the stock long-lived runner.

```bash
gh workflow run go-build -f runs_on='["self-hosted","mayfly"]'
gh workflow run npm-test -f runs_on='["ubuntu-24.04"]'
```

The `cibench-*` workflows are real CI jobs of open-source projects, copied from [vitko-inc/runner-benchmark](https://github.com/vitko-inc/runner-benchmark) under the Apache License 2.0 ([`LICENSE-runner-benchmark`](LICENSE-runner-benchmark)); each file's header lists what was changed.

Each workflow starts with a `# mayfly-bench-title:` line, a short description of the job. It was read by the removed `bench serve` page and nothing reads it now.

| Workflow | Work |
|---|---|
| `go-build` | `go mod download`, build, vet and test of a small HTTP API (`go/`) |
| `npm-test` | `npm ci` and vitest tests of a cart pricing module (`node/`) |
| `mayfly-smoke` | One echo step, Mayfly only |
| `mayfly-long` | Sleeps 10 minutes, Mayfly only (reaper and shutdown tests) |
