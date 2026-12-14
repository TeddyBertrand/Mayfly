// Finds Node releases on nodejs.org, whose release folders carry a SHASUMS256.txt.

package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// NodeDownloadBase serves Node releases; a Node download must start with it.
	NodeDownloadBase = "https://nodejs.org/dist/"

	nodeChecksumFile = "SHASUMS256.txt"
	// nodeSumFields is how many columns a checksum line has: the hash, then the file name.
	nodeSumFields = 2
)

// Node resolves Node versions.
type Node struct {
	fetcher
	base string
}

// NewNode returns a Node source that reads nodejs.org.
func NewNode() *Node {
	return &Node{fetcher: newFetcher(), base: NodeDownloadBase}
}

// Resolve returns the linux archive of Node version for arch, with the checksum nodejs.org publishes.
func (n *Node) Resolve(ctx context.Context, version, arch string) (Download, error) {
	folder := n.base + "v" + version + "/"
	body, err := n.get(ctx, folder+nodeChecksumFile)
	if errors.Is(err, errNotFound) {
		return Download{}, fmt.Errorf("node %s/%s: %w", version, arch, ErrNotListed)
	}
	if err != nil {
		return Download{}, err
	}
	name := "node-v" + version + "-linux-" + arch + ".tar.gz"
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == nodeSumFields && fields[1] == name {
			return Download{URL: folder + name, SHA256: fields[0]}, nil
		}
	}
	return Download{}, fmt.Errorf("node %s/%s: %w", version, arch, ErrNotListed)
}
