// Defines how Rust toolchains are learned from the hook's report and installed with rustup.

package tool

import (
	"fmt"
	"regexp"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

const (
	// Rust is the name the job hook reports rustup toolchains under; Rust has no tool cache folder.
	Rust = "rust"

	// rustupHome and cargoHome are where rustup installs by default for the runner user, so setup actions find them.
	rustupHome = "/home/runner/.rustup"
	cargoHome  = "/home/runner/.cargo"

	// rustBakedDefault records the default the image set; the job hook reads it.
	rustBakedDefault = rustupHome + "/mayfly-default"
)

// rustVersion accepts the stable channel and exact releases, never nightly or beta.
var rustVersion = regexp.MustCompile(`^(stable|[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4})$`)

// init registers Rust, installed by rustup from static.rust-lang.org.
func init() {
	register(Rust, Definition{
		DownloadBase: source.RustDownloadBase,
		Checksummed:  true,
		NewSource:    func() source.Source { return source.NewRust() },
		Install:      installRustup,
		ValidVersion: rustVersion.MatchString,
		FromReport:   true,
		HasRelease:   true,
	})
}

// installRustup returns the instructions that install rustup once and then one toolchain. They run as the
// runner user, so no later chown copies the files into a second layer. A default is set, as on hosted runners,
// so a job without a setup step can build: stable if baked, else the newest (sort -V puts words last).
func installRustup(d Download) string {
	rustup := cargoHome + "/bin/rustup"
	return fmt.Sprintf("USER %[1]s\n"+
		"RUN set -eu; export RUSTUP_HOME=%[2]s CARGO_HOME=%[3]s; if [ ! -x %[4]s ]; then "+
		"curl -fsSL -o /tmp/rustup-init %[5]s; echo \"%[6]s  /tmp/rustup-init\" | sha256sum -c -; chmod +x /tmp/rustup-init; "+
		"/tmp/rustup-init -y --no-modify-path --profile minimal --default-toolchain none; rm /tmp/rustup-init; fi; "+
		"%[4]s toolchain install %[7]s --profile minimal; %[4]s run %[7]s rustc --version | grep -F \"rustc %[8]s \"; "+
		"newest=$({ cat %[9]s 2>/dev/null || true; echo %[7]s; } | sort -V | tail -n 1); echo \"$newest\" > %[9]s; "+
		"%[4]s default \"$newest\"\n"+
		"USER root\nENV PATH=%[3]s/bin:$PATH\n",
		RunnerUser, rustupHome, cargoHome, rustup, d.URL, d.SHA256, d.Version, d.Release, rustBakedDefault)
}
