# Vendored files

Embedded into `bench serve` with `go:embed`, so the UI loads nothing from a CDN (decision 038). Each file is copied unchanged from its npm tarball, whose sha512 matched the `dist.integrity` the npm registry publishes.

| File | Package | License | sha256 of the file |
|---|---|---|---|
| `htmx.min.js` | `htmx.org` 2.0.11, `dist/htmx.min.js` | 0BSD | `d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717` |
| `sse.min.js` | `htmx-ext-sse` 2.2.4, `dist/sse.min.js` | 0BSD | `98a46496de0c3605fbffdce9167ba427bdd9553184f83f149c261891a92c0136` |

To update: download the new tarball from `https://registry.npmjs.org/<package>/-/<package>-<version>.tgz`, compare its sha512 (base64) with `dist.integrity` from `https://registry.npmjs.org/<package>/<version>`, copy the file, and update this table. `go test ./internal/benchui` checks the hashes above.
