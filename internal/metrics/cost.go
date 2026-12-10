// Exports the host's hourly price as a metric, for the cost panel (decision 034).

package metrics

import "github.com/prometheus/client_golang/prometheus"

// RegisterHostPrice exports dollarsPerHour as mayfly_host_hourly_price_dollars for the cost panel (decision 034).
// A price of zero or less exports nothing, so the panel shows no data instead of a wrong cost.
func (m *Mayfly) RegisterHostPrice(dollarsPerHour float64) {
	if m.reg == nil || dollarsPerHour <= 0 {
		return
	}
	g := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace, Name: "host_hourly_price_dollars",
		Help: "What the host costs per hour, in US dollars, as configured by MAYFLY_HOST_HOURLY_PRICE.",
	})
	g.Set(dollarsPerHour)
	m.reg.MustRegister(g)
}
