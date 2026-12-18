# Adding a learned tool

A learned tool is a toolchain that Mayfly sees jobs use and bakes into that repository's worker image ([decision 036](design-decisions.md)). Go, Node, Python, Rust, uv and the Python that uv downloads are supported. Adding another that fits the table below takes new files only.

## Check that it fits

The job-completed hook and the learner are generic, so no other code changes if all of these hold:

| Requirement | Why |
|---|---|
| The tool's setup action installs it in the runner's tool cache, as `<tool>/<version>/<arch>`, with a `<arch>.complete` marker | The marker is how Mayfly learns that a job installed it |
| The setup action adds that folder to `PATH` | The hook reports tools on `PATH`; a baked tool that is never reported is evicted as unused |
| Versions are stable `X.Y.Z` releases | Other version strings are not learned |
| Builds exist for `x64` or `arm64` under those names | These are the only architectures accepted. A tool whose action names its folders differently sets `CacheArch` (`tool/uv.go`: `x86_64`, `aarch64`) |
| The official site publishes a sha256 | The image build verifies it |

A tool that fails one of the first two also needs the job hook to report it. Rust is the example (`tool/rust.go`): it sets `FromReport`, so it is learned from that report, `ValidVersion` to accept `stable`, and `HasRelease` so a new release changes the image. uv's Python (`tool/uvpython.go`, decision 048) is the example of a tool that lives outside the tool cache: the hook lists its folder and reports `uv-python/<version>/<arch>`, and the installer unpacks the official build under the name uv looks for. Python is the one tool without a checksum, because its source publishes none; do not add another without a design decision.

## Steps

1. Copy `internal/learn/source/template.go` to `source/<tool>.go`. It finds the archive URL and checksum of one version.
2. Copy `internal/learn/tool/template.go` to `tool/<tool>.go`. It names the tool and registers it from `init()`.
3. In both copies, delete the `//go:build tooltemplate` line, rename `Template`, and rewrite the comments.
4. If the archive is not a `.tar.gz` with one top folder, write your own `Install` function, as `tool/python.go` does.
5. Add tests in new files: the lookup against a fake server (see `source/node_test.go`), and the rendered instruction.

```sh
go test ./internal/learn/...
```

## Safety rules

The learned image's Dockerfile is a shell script, so:

- An installer may use only the fields of `Download`. They are validated first: the version and architecture are strictly shaped, and the URL must start with `DownloadBase`.
- `DownloadBase` must be an `https://` URL of the official site, ending in `/`.
- Never build a command from anything else a job wrote.

Changing an existing tool's install instruction changes the image's hash, so every learned image that holds the tool is rebuilt.

## Checking the templates

The templates are left out of normal builds by their build tag. This compiles and tests them, so run it after changing `Definition` or the source helpers:

```sh
go test -tags tooltemplate ./internal/learn/tool/ ./internal/learn/source/
```
