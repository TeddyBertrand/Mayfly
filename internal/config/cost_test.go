// Tests the host hourly price setting: unset, valid and rejected values.

package config

import "testing"

// TestLoadHostHourlyPrice checks the unset default, a valid price and every rejected value.
func TestLoadHostHourlyPrice(t *testing.T) {
	for _, tt := range []struct {
		v       string
		want    float64
		wantErr bool
	}{
		{v: "", want: 0},
		{v: "0.04", want: 0.04},
		{v: "0", want: 0},
		{v: "-0.04", wantErr: true},
		{v: "four cents", wantErr: true},
		{v: "NaN", wantErr: true},
		{v: "Inf", wantErr: true},
	} {
		got, err := LoadHostHourlyPrice(func(string) string { return tt.v })
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("LoadHostHourlyPrice(%q) = %v, %v; want %v, error %v", tt.v, got, err, tt.want, tt.wantErr)
		}
	}
}
