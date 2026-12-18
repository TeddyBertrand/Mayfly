// Defines how uv's managed Python is learned from the hook's report and unpacked.

package tool

import (
	"fmt"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

const (
	// UVPython is the name the job hook reports uv's managed Pythons under; they have no tool cache folder.
	UVPython = "uv-python"

	// uvPythonDir is where setup-uv sends UV_PYTHON_INSTALL_DIR on a self-hosted runner, for the runner user.
	uvPythonDir = "/home/runner/.local/share/uv/python"
	// uvHome is the folder given back to the runner user, so uv can add Pythons and its lock files next to the baked ones.
	uvHome = "/home/runner/.local"
)

// init registers uv's Python, downloaded from the python-build-standalone release uv itself uses.
func init() {
	register(UVPython, Definition{
		DownloadBase: source.UVPythonDownloadBase,
		Checksummed:  true,
		NewSource:    func() source.Source { return source.NewUVPython() },
		Install:      installUVPython,
		FromReport:   true,
	})
}

// installUVPython returns the RUN instruction that checks a Python build and unpacks it as the folder uv
// would have made, cpython-<version>-linux-<arch>-gnu. uv finds it by that name and downloads nothing.
func installUVPython(d Download) string {
	native, _ := source.UVArch(d.Arch)
	target := fmt.Sprintf("%s/cpython-%s-linux-%s-gnu", uvPythonDir, d.Version, native)
	return fmt.Sprintf("RUN set -eu; mkdir -p %[1]s; curl -fsSL -o /tmp/py.tar.gz %[2]s; "+
		"echo \"%[3]s  /tmp/py.tar.gz\" | sha256sum -c -; tar -xzf /tmp/py.tar.gz -C %[1]s --strip-components=1; "+
		"rm /tmp/py.tar.gz; chown -R %[4]s:%[4]s %[5]s\n",
		target, d.URL, d.SHA256, RunnerUser, uvHome)
}
