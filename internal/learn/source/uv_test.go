// Tests the uv source against a fake GitHub release folder.

package source

import (
	"context"
	"testing"
)

// TestUVResolve checks a hit with its checksum, the architecture conversion, and an unknown release or arch.
func TestUVResolve(t *testing.T) {
	url, f := serve(t, map[string]string{
		"/0.14.0/uv-x86_64-unknown-linux-gnu.tar.gz.sha256":  testSHA + "  uv-x86_64-unknown-linux-gnu.tar.gz\n",
		"/0.14.0/uv-aarch64-unknown-linux-gnu.tar.gz.sha256": testSHA + "  uv-aarch64-unknown-linux-gnu.tar.gz\n",
	})
	u := &UV{fetcher: f, base: url + "/"}

	d, err := u.Resolve(context.Background(), "0.14.0", ArchX64)
	if err != nil || d.URL != url+"/0.14.0/uv-x86_64-unknown-linux-gnu.tar.gz" || d.SHA256 != testSHA {
		t.Errorf("x64 Resolve = %+v, %v", d, err)
	}
	d, err = u.Resolve(context.Background(), "0.14.0", ArchARM64)
	if err != nil || d.URL != url+"/0.14.0/uv-aarch64-unknown-linux-gnu.tar.gz" {
		t.Errorf("arm64 Resolve = %+v, %v", d, err)
	}
	_, err = u.Resolve(context.Background(), "9.9.9", ArchX64)
	assertNotListed(t, "unknown release", err)
	_, err = u.Resolve(context.Background(), "0.14.0", "x86_64")
	assertNotListed(t, "arch given in uv's own name", err)
}

// TestUVResolveServerDown checks a server error is a lookup failure, not a missing release.
func TestUVResolveServerDown(t *testing.T) {
	_, f := serve(t, nil)
	assertLookupFailure(t, &UV{fetcher: f, base: "http://127.0.0.1:1/"}, "0.14.0")
}
