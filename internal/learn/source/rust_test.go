// Tests the Rust source against a fake static.rust-lang.org.

package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRustResolve checks stable and numbered releases, and a release that does not exist.
func TestRustResolve(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dist/channel-rust-stable.toml":
			_, _ = w.Write([]byte("[pkg.cargo]\nversion = \"0.101.0 (a)\"\n[pkg.rustc]\nversion = \"1.100.1 (b 2026-11-25)\"\n"))
		case "/dist/channel-rust-1.90.0.toml.sha256":
			_, _ = w.Write([]byte("abc  channel\n"))
		case "/rustup/dist/aarch64-unknown-linux-gnu/rustup-init.sha256":
			_, _ = w.Write([]byte("feed *rustup-init\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := NewRust()
	src.base = srv.URL + "/"

	for version, release := range map[string]string{RustStable: "1.100.1", "1.90.0": "1.90.0"} {
		got, err := src.Resolve(context.Background(), version, ArchARM64)
		want := Download{URL: srv.URL + "/rustup/dist/aarch64-unknown-linux-gnu/rustup-init", SHA256: "feed", Release: release}
		if err != nil || got != want {
			t.Errorf("Resolve(%s) = %+v, %v, want %+v", version, got, err, want)
		}
	}
	if _, err := src.Resolve(context.Background(), "9.9.9", ArchARM64); !errors.Is(err, ErrNotListed) {
		t.Errorf("a release that does not exist: %v", err)
	}
}
