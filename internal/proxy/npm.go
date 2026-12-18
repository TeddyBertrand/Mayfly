// Points npm and pnpm at the registry proxy.

package proxy

const (
	// envNPMRegistry and envPNPMRegistry are the variables npm and pnpm read their registry from; pnpm 12
	// ignores the npm one.
	envNPMRegistry  = "npm_config_registry"
	envPNPMRegistry = "pnpm_config_registry"
)

// init registers the npm registry proxy (decision 030).
func init() {
	register(Definition{Setting: "MAYFLY_NPM_REGISTRY_URL", WorkerEnv: npmEnv})
}

// npmEnv returns the registry variables of npm and pnpm.
func npmEnv(registryURL string) []string {
	return []string{envNPMRegistry + "=" + registryURL, envPNPMRegistry + "=" + registryURL}
}
