// Points Go at the module proxy.

package proxy

// envGoProxy is the variable Go reads its module proxy from.
const envGoProxy = "GOPROXY"

// init registers the Go module proxy (decision 030).
func init() {
	register(Definition{Setting: "MAYFLY_GO_PROXY_URL", WorkerEnv: oneVariable(envGoProxy)})
}
