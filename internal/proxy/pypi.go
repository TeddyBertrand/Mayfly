// Points pip and uv at the PyPI proxy.

package proxy

import "net/url"

const (
	// envPipIndex, envPipTrustedHost and envUVIndex point pip and uv at an index; pip ignores a plain-HTTP
	// index unless its host is trusted.
	envPipIndex       = "PIP_INDEX_URL"
	envPipTrustedHost = "PIP_TRUSTED_HOST"
	envUVIndex        = "UV_DEFAULT_INDEX"
)

// init registers the PyPI proxy (decision 044).
func init() {
	register(Definition{Setting: "MAYFLY_PYPI_INDEX_URL", WorkerEnv: pypiEnv})
}

// pypiEnv returns the variables of pip and uv, or none when indexURL has no host.
func pypiEnv(indexURL string) []string {
	u, err := url.Parse(indexURL)
	if err != nil || u.Host == "" {
		return nil
	}
	return []string{envPipIndex + "=" + indexURL, envPipTrustedHost + "=" + u.Hostname(), envUVIndex + "=" + indexURL}
}
