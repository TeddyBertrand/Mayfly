// Points npm at the registry proxy.

package proxy

// envNPMRegistry is the variable npm reads its registry from.
const envNPMRegistry = "npm_config_registry"

// init registers the npm registry proxy (decision 030).
func init() {
	register(Definition{Setting: "MAYFLY_NPM_REGISTRY_URL", WorkerEnv: oneVariable(envNPMRegistry)})
}
