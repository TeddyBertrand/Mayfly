// Tests the Node source against a fake nodejs.org release folder.

package source

import (
	"context"
	"strings"
	"testing"
)

// TestNodeResolve checks a hit with its checksum, an unknown release and an architecture the release lacks.
func TestNodeResolve(t *testing.T) {
	url, f := serve(t, map[string]string{"/dist/v24.22.3/SHASUMS256.txt": testSHA + "  node-v24.22.3-linux-x64.tar.gz\n" +
		strings.Repeat("1", 64) + "  node-v24.22.3-darwin-x64.tar.gz\n"})
	n := &Node{fetcher: f, base: url + "/dist/"}

	d, err := n.Resolve(context.Background(), "24.22.3", ArchX64)
	if err != nil || d.URL != url+"/dist/v24.22.3/node-v24.22.3-linux-x64.tar.gz" || d.SHA256 != testSHA {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	_, err = n.Resolve(context.Background(), "9.9.9", ArchX64)
	assertNotListed(t, "unknown release", err)
	_, err = n.Resolve(context.Background(), "24.22.3", ArchARM64)
	assertNotListed(t, "unknown arch", err)
}

// TestNodeResolveServerDown checks a server error is a lookup failure, not a missing release.
func TestNodeResolveServerDown(t *testing.T) {
	_, f := serve(t, nil)
	assertLookupFailure(t, &Node{fetcher: f, base: "http://127.0.0.1:1/"}, "24.22.3")
}
