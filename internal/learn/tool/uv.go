// Defines how uv is downloaded and installed under the folder names setup-uv looks for.

package tool

import "github.com/TeddyBertrand/Mayfly/internal/learn/source"

// UV is the tool cache folder name of uv, as setup-uv names it.
const UV = "uv"

// init registers uv, downloaded from the astral-sh/uv GitHub releases, which publish a sha256 for each asset.
// setup-uv names its architecture folders x86_64 and aarch64, not x64 and arm64.
func init() {
	register(UV, Definition{
		DownloadBase: source.UVDownloadBase,
		Checksummed:  true,
		NewSource:    func() source.Source { return source.NewUV() },
		Install:      installTarball,
		CacheArch:    map[string]string{source.ArchX64: "x86_64", source.ArchARM64: "aarch64"},
	})
}
