// Defines how Go toolchains are downloaded, checked and installed.

package tool

import "github.com/TeddyBertrand/Mayfly/internal/learn/source"

// Go is the tool cache folder name of Go.
const Go = "go"

// init registers Go, downloaded from go.dev, which publishes a sha256 for every archive.
func init() {
	register(Go, Definition{
		DownloadBase: source.GoDownloadBase,
		Checksummed:  true,
		NewSource:    func() source.Source { return source.NewGo() },
		Install:      installTarball,
	})
}
