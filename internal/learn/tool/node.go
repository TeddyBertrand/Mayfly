// Defines how Node toolchains are downloaded, checked and installed.

package tool

import "github.com/TeddyBertrand/Mayfly/internal/learn/source"

// Node is the tool cache folder name of Node.
const Node = "node"

// init registers Node, downloaded from nodejs.org, which publishes a sha256 for every archive.
func init() {
	register(Node, Definition{
		DownloadBase: source.NodeDownloadBase,
		Checksummed:  true,
		NewSource:    func() source.Source { return source.NewNode() },
		Install:      installTarball,
	})
}
