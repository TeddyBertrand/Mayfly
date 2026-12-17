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

// TestRegistry checks that every registered proxy is complete, so a new one needs no edit here.
func TestRegistry(t *testing.T) {
	for _, setting := range Settings() {
		if def := registry[setting]; def.Setting != setting || def.WorkerEnv == nil {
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
