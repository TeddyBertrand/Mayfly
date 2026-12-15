// Defines how Python toolchains are downloaded and installed, without a checksum to check.

package tool

import (
	"fmt"
	"strings"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

// Python is the tool cache folder name of Python.
const Python = "Python"

// init registers Python, downloaded as the builds setup-python uses, which publish no checksum.
func init() {
	register(Python, Definition{
		DownloadBase: source.PythonDownloadBase,
		Checksummed:  false,
		NewSource:    func() source.Source { return source.NewPython() },
		Install:      installPythonSetup,
	})
}

// installPythonSetup returns the RUN instruction that unpacks a Python build and runs its setup.sh, which lays
// out the tool cache and writes the .complete marker itself.
func installPythonSetup(d Download) string {
	return fmt.Sprintf("RUN set -eu; mkdir -p /tmp/py; cd /tmp/py; curl -fsSL -o py.tar.gz %s; tar -xzf py.tar.gz; "+
		"AGENT_TOOLSDIRECTORY=%s bash ./setup.sh; cd /; rm -rf /tmp/py; %s\n",
		d.URL, strings.TrimSuffix(CacheDir, "/"), chownToolCache(d))
}
