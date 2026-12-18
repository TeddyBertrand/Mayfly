# Adding a package proxy

A package proxy keeps what workers download, so the next job gets it from the host ([decisions 030 and 044](design-decisions.md)). Go, npm, PyPI and Rust crates have one. Every proxy is optional and off by default.

## Check that it fits

The package manager takes the proxy URL from environment variables (`WorkerEnv`) or, if it cannot, from a config file under the runner's home (`WorkerFiles`, as `proxy/cargo.go` does for Cargo). Mayfly writes that file into each worker before it starts, so no image changes.

A job must not be able to change what another job downloads through the proxy. Choosing the proxy software is a new dependency, so record that decision first.

## Steps

1. Copy `internal/proxy/template.go` to `proxy/<tool>.go`. Delete its `//go:build proxytemplate` line, then set the setting name and the worker variables. No other Go file changes.
2. Add the service to `proxies.compose.yaml` (its own Compose project, decision 047), in its own profile, on the `workers` network, hardened like the others (read-only, no capabilities, a memory limit, a bounded cache volume).
3. Pass the `MAYFLY_*` setting through to the `mayfly` service in `compose.yaml`.
4. In Terraform, add a switch that defaults to `false` in `variables.tf`, then add the profile and the setting in `main.tf`. The cloud deploy starts `proxies.compose.yaml` itself, so `cloud-init.yaml` needs no change.
5. Add the exact worker variables to a test in `internal/proxy`.

A new setting is part of the public contract ([versioning](versioning.md)): adding one needs a minor release.

## Checking the template

The template is left out of normal builds by its build tag. This compiles and tests it:

```sh
go test -tags proxytemplate ./internal/proxy/
```
