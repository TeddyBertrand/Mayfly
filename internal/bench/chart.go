// The geometry of a run's bar chart: axis ticks and a bar per cell, for the SVG templates.

package bench

import (
	"fmt"
	"math"
	"time"
)

const (
	// chartWidth is the SVG width in user units; the page scales it to the column width.
	chartWidth = 640.0
	// labelWidth is the room left of the plot for the "workflow · runner" labels.
	labelWidth = 190.0
	// valueRoom is the room right of the plot, so the label after the longest whisker fits.
	valueRoom = 60.0
	// rowHeight is the height of one cell's row.
	rowHeight = 24.0
	// barHeight is the height of a median bar inside its row.
	barHeight = 14.0
	// axisHeight is the room below the rows for the tick labels.
	axisHeight = 22.0
	// capHeight is the height of the ticks closing each end of a whisker.
	capHeight = 8.0
	// centered divides a height so a shape sits half above and half below a row's middle.
	centered = 2.0
	// labelGap separates a text label from what it labels.
	labelGap = 6.0
	// maxTicks bounds how many intervals the axis is split into.
	maxTicks = 6
	// coordPrecision rounds coordinates to a tenth of a unit, which keeps the HTML short and stable.
	coordPrecision = 10.0
)

// tickSteps are the axis steps a chart picks from, smallest first.
var tickSteps = []time.Duration{
	5 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute,
}

// Chart is the geometry of one run's horizontal bar chart: a bar per cell from zero to the median,
// and a whisker from the fastest to the slowest measured job.
type Chart struct {
	Width  float64
	Height float64
	PlotX  float64
	AxisY  float64
	Ticks  []Tick
	Bars   []Bar
}

// Tick is one labelled position on the time axis.
type Tick struct {
	X     float64
	Label string
}

// Bar is one cell of a chart. Empty is set when the cell has no successful measured job to draw.
type Bar struct {
	Cell
	BarY      float64
	MidY      float64
	Width     float64
	Height    float64
	MinX      float64
	MaxX      float64
	CapTop    float64
	CapBottom float64
	ValueX    float64
	Median    string
	Title     string
	Empty     bool
}

// NewChart lays out the cells of one run on a shared axis that starts at zero and ends at a round
// value above the slowest measured job.
func NewChart(sums []CellSummary) Chart {
	var top time.Duration
	for _, s := range sums {
		top = max(top, s.Total.Max)
	}
	step := tickStep(top)
	axisMax := step * time.Duration(max(1, int(math.Ceil(float64(top)/float64(step)))))
	plotWidth := chartWidth - labelWidth - valueRoom
	x := func(d time.Duration) float64 {
		return round(labelWidth + float64(d)/float64(axisMax)*plotWidth)
	}

	c := Chart{Width: chartWidth, PlotX: labelWidth, AxisY: float64(len(sums)) * rowHeight}
	c.Height = c.AxisY + axisHeight
	for t := time.Duration(0); t <= axisMax; t += step {
		c.Ticks = append(c.Ticks, Tick{X: x(t), Label: fmtSecs(t)})
	}
	for i, s := range sums {
		y := float64(i) * rowHeight
		mid := y + rowHeight/centered
		b := Bar{Cell: s.Cell, BarY: mid - barHeight/centered, MidY: mid, Height: barHeight, CapTop: mid - capHeight/centered, CapBottom: mid + capHeight/centered}
		if s.Total.N == 0 {
			b.Empty, b.ValueX, b.Median = true, labelWidth+labelGap, "no successful job"
			b.Title = fmt.Sprintf("%s on %s: no successful measured job, %d failed", s.Workflow, s.Runner, s.Failed)
		} else {
			b.Width = round(x(s.Total.Median) - labelWidth)
			b.MinX, b.MaxX = x(s.Total.Min), x(s.Total.Max)
			b.ValueX = b.MaxX + labelGap
			b.Median = fmtSecs(s.Total.Median)
			b.Title = fmt.Sprintf("%s on %s: median %s, range %s-%s, %d measured, %d failed",
				s.Workflow, s.Runner, b.Median, fmtSecs(s.Total.Min), fmtSecs(s.Total.Max), s.Total.N, s.Failed)
		}
		c.Bars = append(c.Bars, b)
	}
	return c
}

// tickStep returns the smallest step that splits [0, top] into at most maxTicks intervals,
// or the largest step when none does.
func tickStep(top time.Duration) time.Duration {
	for _, s := range tickSteps {
		if top <= s*maxTicks {
			return s
		}
	}
	return tickSteps[len(tickSteps)-1]
}

// round rounds a coordinate to coordPrecision.
func round(v float64) float64 {
	return math.Round(v*coordPrecision) / coordPrecision
}
