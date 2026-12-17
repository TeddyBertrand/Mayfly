// Template for a new learned tool: copy it and follow docs/adding-a-learned-tool.md.

//go:build tooltemplate

package tool

import "github.com/TeddyBertrand/Mayfly/internal/learn/source"

// Template is the folder name the tool has in the runner's tool cache, with the same capitals.
const Template = "template"

// init registers the tool. Say here where it is downloaded from and what that site publishes.
func init() {
	register(Template, Definition{
		DownloadBase: source.TemplateDownloadBase,
		// Keep true. A tool without a published checksum needs a design decision first.
		Checksummed: true,
		NewSource:   func() source.Source { return source.NewTemplate() },
		// installTarball suits a .tar.gz with one top folder; otherwise write an installer, as python.go does.
		Install: installTarball,
	})
}
