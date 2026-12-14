// Tests the Python source against a fake GitHub manifest.

package source

import (
	"context"
	"testing"
)

// TestPythonResolve checks the build for the worker's Ubuntu is picked, with no checksum, and misses are reported.
func TestPythonResolve(t *testing.T) {
	url, f := serve(t, map[string]string{"/manifest": `[{"version":"3.12.8","files":[
		{"arch":"x64","platform":"linux","platform_version":"22.04","download_url":"https://old"},
		{"arch":"x64","platform":"linux","platform_version":"24.04","download_url":"` + PythonDownloadBase + `3.12.8-1/p.tar.gz"}]}]`})
	p := &Python{fetcher: f, manifest: url + "/manifest"}

	d, err := p.Resolve(context.Background(), "3.12.8", ArchX64)
	if err != nil || d.URL != PythonDownloadBase+"3.12.8-1/p.tar.gz" || d.SHA256 != "" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	_, err = p.Resolve(context.Background(), "3.1.1", ArchX64)
	assertNotListed(t, "unknown version", err)
	_, err = p.Resolve(context.Background(), "3.12.8", ArchARM64)
	assertNotListed(t, "unknown arch", err)
}

// TestPythonResolveManifestDown checks a missing manifest is a lookup failure, not a missing version.
func TestPythonResolveManifestDown(t *testing.T) {
	url, f := serve(t, nil)
	assertLookupFailure(t, &Python{fetcher: f, manifest: url + "/manifest"}, "3.12.8")
}
