// Reads the host's hourly price from the environment, for the cost panel (decision 034).

package config

import (
	"fmt"
	"math"
	"strconv"
)

// LoadHostHourlyPrice reads MAYFLY_HOST_HOURLY_PRICE, what the host costs per hour in US dollars (decision 034).
// Unset returns 0, which leaves the cost panel empty rather than showing a wrong figure.
func LoadHostHourlyPrice(getenv func(string) string) (float64, error) {
	v := getenv("MAYFLY_HOST_HOURLY_PRICE")
	if v == "" {
		return 0, nil
	}
	price, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
		return 0, fmt.Errorf("MAYFLY_HOST_HOURLY_PRICE: must be a price in dollars per hour such as 0.04, got %q", v)
	}
	return price, nil
}
