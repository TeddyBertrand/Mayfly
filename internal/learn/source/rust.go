// Finds rustup-init and the release behind a Rust version on static.rust-lang.org.

package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// RustDownloadBase serves rustup and the release manifests; a Rust download must start with it.
	RustDownloadBase = "https://static.rust-lang.org/"
	// RustStable is the moving version name of the latest stable release.
	RustStable = "stable"

	rustArchX64   = "x86_64"
	rustArchARM64 = "aarch64"
	// rustcSection and rustcVersionKey locate the compiler's version in a channel manifest.
	rustcSection    = "[pkg.rustc]"
	rustcVersionKey = `version = "`
)

// Rust resolves Rust versions. The download is rustup-init, which then installs the toolchain and verifies it.
type Rust struct {
	fetcher
	base string
}

// NewRust returns a source that reads static.rust-lang.org.
func NewRust() *Rust {
	return &Rust{fetcher: newFetcher(), base: RustDownloadBase}
}

// Resolve returns rustup-init for arch with its checksum, and as Release the exact version behind version,
// which is "stable" or X.Y.Z. It wraps ErrNotListed when that release was never published.
func (r *Rust) Resolve(ctx context.Context, version, arch string) (Download, error) {
	release, err := r.release(ctx, version)
	if errors.Is(err, errNotFound) {
		return Download{}, fmt.Errorf("rust %s/%s: %w", version, arch, ErrNotListed)
	}
	if err != nil {
		return Download{}, err
	}
	url := r.base + "rustup/dist/" + rustArch(arch) + "-unknown-linux-gnu/rustup-init"
	sum, err := r.get(ctx, url+".sha256")
	if err != nil {
		return Download{}, err
	}
	fields := strings.Fields(string(sum))
	if len(fields) == 0 {
		return Download{}, fmt.Errorf("rust %s/%s: %s.sha256 is empty", version, arch, url)
	}
	return Download{URL: url, SHA256: fields[0], Release: release}, nil
}

// release returns the exact version of the channel version, read from its manifest.
func (r *Rust) release(ctx context.Context, version string) (string, error) {
	url := r.base + "dist/channel-rust-" + version + ".toml"
	if version != RustStable {
		// The checksum file is enough to know a numbered release exists, without its large manifest.
		_, err := r.get(ctx, url+".sha256")
		return version, err
	}
	body, err := r.get(ctx, url)
	if err != nil {
		return "", err
	}
	_, section, found := strings.Cut(string(body), rustcSection)
	if found {
		if _, value, ok := strings.Cut(section, rustcVersionKey); ok {
			release, _, _ := strings.Cut(value, " ")
			return release, nil
		}
	}
	return "", fmt.Errorf("get %s: no rustc version in the manifest", url)
}

// rustArch converts a tool cache architecture to the name Rust's targets use.
func rustArch(cacheArch string) string {
	if cacheArch == ArchARM64 {
		return rustArchARM64
	}
	return rustArchX64
}
