// Tests the worker variables of the proxies and the registry.

package proxy

import (
	"slices"
	"testing"
)

// TestWorkerEnv checks the exact variables each shipped proxy gives a worker.
func TestWorkerEnv(t *testing.T) {
	got := WorkerEnv(map[string]string{
		"MAYFLY_GO_PROXY_URL":     "http://goproxy:3000/",
		"MAYFLY_NPM_REGISTRY_URL": "http://npm-proxy:4873/",
		"MAYFLY_PYPI_INDEX_URL":   "http://pypi-proxy:5000/index/",
	})
	want := []string{
		"GOPROXY=http://goproxy:3000/",
		"npm_config_registry=http://npm-proxy:4873/",
		"pnpm_config_registry=http://npm-proxy:4873/",
		"PIP_INDEX_URL=http://pypi-proxy:5000/index/",
		"PIP_TRUSTED_HOST=pypi-proxy",
		"UV_DEFAULT_INDEX=http://pypi-proxy:5000/index/",
	}
	if !slices.Equal(got, want) {
		t.Errorf("WorkerEnv = %v, want %v", got, want)
	}
	if got := WorkerEnv(nil); got != nil {
		t.Errorf("WorkerEnv with no URL = %v, want none", got)
	}
}

// TestWorkerFiles checks the Cargo config, and that no file is written without its proxy.
func TestWorkerFiles(t *testing.T) {
	got := WorkerFiles(map[string]string{"MAYFLY_CARGO_INDEX_URL": "http://cargo-proxy:8080/index/"})
	want := "[source.crates-io]\nreplace-with = \"mayfly\"\n\n[source.mayfly]\nregistry = \"sparse+http://cargo-proxy:8080/index/\"\n"
	if len(got) != 1 || got[".cargo/config.toml"] != want {
		t.Errorf("WorkerFiles = %q", got)
	}
	if got := WorkerFiles(map[string]string{"MAYFLY_GO_PROXY_URL": "http://goproxy:3000/"}); len(got) != 0 {
		t.Errorf("WorkerFiles without the crate proxy = %q, want none", got)
	}
}

// TestRegistry checks that every registered proxy is complete, so a new one needs no edit here.
func TestRegistry(t *testing.T) {
	for _, setting := range Settings() {
		if def := registry[setting]; def.Setting != setting || def.WorkerEnv == nil && def.WorkerFiles == nil {
			t.Errorf("%s is incomplete", setting)
		}
	}
}

// TestRegisterTwicePanics checks that a duplicate setting is refused loudly.
func TestRegisterTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("register accepted a setting taken twice")
		}
	}()
	register(Definition{Setting: "MAYFLY_GO_PROXY_URL"})
}
