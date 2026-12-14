// Tests the chart axis step and the bar, whisker and row layout.

package bench

import (
	"strings"
	"testing"
	"time"
)

// TestTickStep checks that the axis step keeps at most six intervals and grows in round values.
func TestTickStep(t *testing.T) {
	for _, tc := range []struct {
		top, want time.Duration
	}{
		{0, 5 * time.Second},
		{13 * time.Second, 5 * time.Second},
		{30 * time.Second, 5 * time.Second},
		{31 * time.Second, 10 * time.Second},
		{53 * time.Second, 10 * time.Second},
		{86 * time.Second, 15 * time.Second},
		{7 * time.Minute, 2 * time.Minute},
		{3 * time.Hour, 10 * time.Minute},
	} {
		if got := tickStep(tc.top); got != tc.want {
			t.Errorf("tickStep(%v) = %v, want %v", tc.top, got, tc.want)
		}
	}
}

// TestNewChart checks the axis, a bar's median and whisker positions, and the row layout.
func TestNewChart(t *testing.T) {
	recs := []Record{
		rec("go", "hosted", 40, false, "success"),
		rec("go", "hosted", 50, false, "success"),
		rec("go", "mayfly", 20, false, "success"),
	}
	c := NewChart(Summaries(recs))
	if len(c.Ticks) != 6 || c.Ticks[0].X != labelWidth || c.Ticks[5].Label != "50s" || c.Ticks[5].X != chartWidth-valueRoom {
		t.Fatalf("ticks = %+v, want 0s to 50s across the plot", c.Ticks)
	}
	if c.AxisY != 2*rowHeight || c.Height != 2*rowHeight+axisHeight {
		t.Errorf("axisY=%v height=%v, want two rows plus the axis", c.AxisY, c.Height)
	}
	hosted := c.Bars[0]
	if hosted.Median != "45s" || hosted.Width != 351 || hosted.MinX != 502 || hosted.MaxX != 580 || hosted.ValueX != 586 {
		t.Errorf("hosted bar = %+v, want median 45s, width 351, whisker 502-580", hosted)
	}
	if mayfly := c.Bars[1]; mayfly.BarY != rowHeight+(rowHeight-barHeight)/2 || mayfly.Width != 156 {
		t.Errorf("mayfly bar = %+v, want second row, width 156", mayfly)
	}
	if !strings.Contains(hosted.Title, "median 45s, range 40s-50s, 2 measured, 0 failed") {
		t.Errorf("title = %q", hosted.Title)
	}
}

// TestNewChartEmptyCell checks that a cell with only failed jobs gets a note instead of a bar.
func TestNewChartEmptyCell(t *testing.T) {
	c := NewChart(Summaries([]Record{rec("go", "mayfly", 30, false, "failure")}))
	b := c.Bars[0]
	if !b.Empty || b.Width != 0 || !strings.Contains(b.Title, "1 failed") {
		t.Errorf("bar = %+v, want an empty bar noting the failure", b)
	}
	if len(c.Ticks) != 2 {
		t.Errorf("ticks = %+v, want a minimal 0s-5s axis", c.Ticks)
	}
}
