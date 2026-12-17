// Package proxy defines each package proxy workers can use in one file and registers them all here.
package proxy

import (
	"maps"
	"slices"
)

// Definition is everything Mayfly needs to know about one package proxy (decisions 030 and 044).
type Definition struct {
	// Setting is the MAYFLY_* variable that holds the proxy's URL; unset keeps the public source.
	Setting string
	// WorkerEnv returns the variables that point a worker's tools at proxyURL.
	WorkerEnv func(proxyURL string) []string
}

// registry holds the proxies by setting name. Each proxy's file adds itself from an init function.
var registry = map[string]Definition{}

// register adds def. It panics on a setting taken twice, which is a coding mistake caught at startup.
func register(def Definition) {
	if _, taken := registry[def.Setting]; taken {
		panic("proxy: " + def.Setting + " is registered twice")
	}
	registry[def.Setting] = def
}

// Settings returns the setting name of every proxy, sorted.
func Settings() []string {
	return slices.Sorted(maps.Keys(registry))
}

// WorkerEnv returns the worker variables of the proxies that have a URL in urls, which is keyed by setting name.
func WorkerEnv(urls map[string]string) []string {
	var env []string
	for _, setting := range Settings() {
		if u := urls[setting]; u != "" {
			env = append(env, registry[setting].WorkerEnv(u)...)
		}
	}
	return env
}

// oneVariable returns a WorkerEnv for a tool that takes the proxy URL in a single variable.
func oneVariable(name string) func(string) []string {
	return func(proxyURL string) []string {
		return []string{name + "=" + proxyURL}
	}
}
