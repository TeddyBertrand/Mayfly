# Versions and releases: what 1.x keeps stable

Mayfly follows [Semantic Versioning](https://semver.org): `MAJOR.MINOR.PATCH`. This page says what an upgrade within 1.x will not break, and when a release is made.

## The public contract

| Covered | What is stable |
|---|---|
| `MAYFLY_*` settings | Names, accepted values and defaults |
| Terraform | Variable and output names, accepted values and defaults |
| Metrics | `mayfly_*` names, types and label names |
| Containers | The `mayfly.*` labels and the `mayfly-` runner name prefix |
| HTTP | `POST /webhook`, `GET /healthz`, `GET /metrics` |
| Images | `ghcr.io/teddybertrand/mayfly` and `mayfly-worker` |

**Not covered:** Go packages (all internal), the bench tool, log messages, the Grafana dashboard, the files Mayfly writes for itself, and the tools baked into the worker image beyond those the docs list.

## Which number changes

| Release | Holds |
|---|---|
| Patch, `1.1.1` | Fixes only |
| Minor, `1.2.0` | New features and settings that are off unless turned on, or changes that cannot break a working setup |
| Major, `2.0.0` | A covered name removed or renamed, or a default changed in a way that can break a working setup |

A default change can break a working setup when an unchanged configuration could then fail to start, fail jobs that passed, need more memory or disk, or cost more.

A fix may refuse a configuration that could never have worked correctly. It stays a patch or minor release, and the release notes say so.

## Deprecation

A renamed or removed setting, variable or metric keeps working under its old name for at least one minor release, with a warning in the logs or the Terraform description. It is removed only in the next major release.

## When a release is made

A release is made once a change that users would notice is merged into `dev` and checked, without waiting for a milestone to finish. Documentation and benchmark-only changes do not trigger one.

The owner releases by merging `dev` into `main` with the new number in `VERSION`; CI publishes it ([decision 010](design-decisions.md)).

## Release candidates

A candidate, `X.Y.Z-rc.N`, is a `mayfly` and `mayfly-worker` image built from `dev` before `X.Y.Z` is released ([decision 046](design-decisions.md)). Cut one when a change needs trying on a real host, or a benchmark needs the next version, before it is tagged. It is not needed for every release.

```bash
gh workflow run release.yml --ref dev -f rc_version=1.2.0-rc.1
```

- It publishes the two images only: no git tag, no GitHub Release, no archives, and `latest` does not move.
- To run it, set `mayfly_version` (Terraform) or `MAYFLY_VERSION` (Compose) to the candidate. Compose and Terraform files come from your checkout, so check out the same commit.
- A published candidate is never overwritten: after a fix, use the next `N`.
- Candidates are outside the 1.x contract.
