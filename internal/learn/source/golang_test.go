// Tests the Go source against a fake go.dev feed.

package source

import (
	"context"
	"strings"
	"testing"
)

// TestGoResolve checks a hit with its checksum, a missing version and a missing architecture.
func TestGoResolve(t *testing.T) {
	url, f := serve(t, map[string]string{"/feed": `[{"version":"go1.27.4","files":[
		{"filename":"go1.27.4.src.tar.gz","os":"","arch":"","sha256":"` + strings.Repeat("0", 64) + `","kind":"source"},
		{"filename":"go1.27.4.linux-amd64.tar.gz","os":"linux","arch":"amd64","sha256":"` + testSHA + `","kind":"archive"}]}]`})
	g := &Go{fetcher: f, feed: url + "/feed", base: GoDownloadBase}

	d, err := g.Resolve(context.Background(), "1.27.4", ArchX64)
	if err != nil || d.URL != GoDownloadBase+"go1.27.4.linux-amd64.tar.gz" || d.SHA256 != testSHA {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	_, err = g.Resolve(context.Background(), "1.1.1", ArchX64)
	assertNotListed(t, "unknown version", err)
	_, err = g.Resolve(context.Background(), "1.27.4", ArchARM64)
	assertNotListed(t, "unknown arch", err)
}

// TestGoResolveFeedBroken checks a feed that is not JSON is a lookup failure, not a missing version.
func TestGoResolveFeedBroken(t *testing.T) {
	url, f := serve(t, map[string]string{"/feed": "not json"})
	assertLookupFailure(t, &Go{fetcher: f, feed: url + "/feed", base: GoDownloadBase}, "1.27.4")
}
