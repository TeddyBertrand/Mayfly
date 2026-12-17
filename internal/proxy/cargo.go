// Points Cargo at the crate proxy with a config file, since no environment variable can.

package proxy

import "fmt"

const (
	// cargoConfigPath is Cargo's user config, relative to the runner's home.
	cargoConfigPath = ".cargo/config.toml"
	// cargoConfig replaces crates.io with the proxy's sparse index; %q is the index URL.
	cargoConfig = "[source.crates-io]\nreplace-with = \"mayfly\"\n\n[source.mayfly]\nregistry = %q\n"
)

// init registers the crate proxy (decision 045).
func init() {
	register(Definition{Setting: "MAYFLY_CARGO_INDEX_URL", WorkerFiles: cargoFiles})
}

// cargoFiles returns the Cargo config that sends crates.io downloads to indexURL.
func cargoFiles(indexURL string) map[string]string {
	return map[string]string{cargoConfigPath: fmt.Sprintf(cargoConfig, "sparse+"+indexURL)}
}
