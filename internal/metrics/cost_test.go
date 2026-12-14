// Tests exporting the host price metric, including a zero price and a nil registry.

package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRegisterHostPrice checks a set price is served and a zero one, or a nil registry, exports nothing.
func TestRegisterHostPrice(t *testing.T) {
	serve := func(price float64) string {
		reg := NewRegistry()
		NewMayfly(reg).RegisterHostPrice(price)
		rec := httptest.NewRecorder()
		Handler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}
	if body := serve(0.04); !strings.Contains(body, "mayfly_host_hourly_price_dollars 0.04") {
		t.Errorf("price 0.04 not served:\n%s", body)
	}
	if body := serve(0); strings.Contains(body, "mayfly_host_hourly_price_dollars") {
		t.Error("price 0 exported a series")
	}
	NewMayfly(nil).RegisterHostPrice(0.04)
}
