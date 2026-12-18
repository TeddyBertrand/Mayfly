// Tests the uv Python source against a fake python-build-standalone release.

package source

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const uvPythonName = "cpython-3.13.18+20261215-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz"

// serveUVPython starts a fake release whose latest-release.json points at itself, and returns the source for it.
// prefixHost, when set, replaces the host in the asset prefix, to test a release that points elsewhere.
func serveUVPython(t *testing.T, prefixHost string) *UVPython {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			host := srv.URL
			if prefixHost != "" {
				host = prefixHost
			}
			_, _ = io.WriteString(w, `{"tag": "20261215", "asset_url_prefix": "`+host+`/dl/20261215"}`)
		case "/dl/20261215/SHA256SUMS":
			_, _ = io.WriteString(w, testSHA+"  "+uvPythonName+"\n"+
				"1111111111111111111111111111111111111111111111111111111111111111  cpython-3.13.18+20261215-x86_64-unknown-linux-gnu-debug-full.tar.zst\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &UVPython{fetcher: fetcher{http: srv.Client()}, latest: srv.URL + "/latest.json", base: srv.URL + "/dl/"}
}

// TestUVPythonResolve checks a hit with its checksum, and a patch, an architecture and a name the release lacks.
func TestUVPythonResolve(t *testing.T) {
	u := serveUVPython(t, "")

	d, err := u.Resolve(context.Background(), "3.13.18", ArchX64)
	if err != nil || d.URL != u.base+"20261215/"+uvPythonName || d.SHA256 != testSHA {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	_, err = u.Resolve(context.Background(), "3.13.17", ArchX64)
	assertNotListed(t, "patch of an older release", err)
	_, err = u.Resolve(context.Background(), "3.13.18", ArchARM64)
	assertNotListed(t, "arch the release lacks", err)
	_, err = u.Resolve(context.Background(), "3.13.18", "x86_64")
	assertNotListed(t, "arch in uv's own name", err)
}

// TestUVPythonResolveForeignPrefix checks a release pointing outside the official base is a failure, not a download.
func TestUVPythonResolveForeignPrefix(t *testing.T) {
	u := serveUVPython(t, "https://evil.example.org")
	if d, err := u.Resolve(context.Background(), "3.13.18", ArchX64); err == nil {
		t.Errorf("Resolve accepted a foreign prefix: %+v", d)
	}
}

// TestUVPythonResolveServerDown checks a server error is a lookup failure, not a missing release.
func TestUVPythonResolveServerDown(t *testing.T) {
	_, f := serve(t, nil)
	assertLookupFailure(t, &UVPython{fetcher: f, latest: "http://127.0.0.1:1/latest.json", base: "http://127.0.0.1:1/"}, "3.13.18")
}
