// Template for a new package proxy: copy it and follow docs/adding-a-proxy.md.

//go:build proxytemplate

package proxy

// envTemplate is the variable the package manager reads its proxy URL from.
const envTemplate = "TEMPLATE_PROXY_URL"

// init registers the proxy. Say here which tool it serves and which decision added it.
func init() {
	register(Definition{
		Setting: "MAYFLY_TEMPLATE_PROXY_URL",
		// oneVariable suits a tool that needs only the URL; otherwise write a function, as pypi.go does.
		WorkerEnv: oneVariable(envTemplate),
	})
}
