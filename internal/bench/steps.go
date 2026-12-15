// Records how long each step of a measured job took, in a CSV next to the run's results.

package bench

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

const (
	// csvExt is the extension of a run's result file.
	csvExt = ".csv"
	// stepsSuffix replaces ".csv" in the name of a run's step file.
	stepsSuffix = ".steps.csv"
)

// stepHeader is the header of a step file; StepWriter.Write and ReadSteps follow the same column order.
var stepHeader = []string{"run_id", "workflow", "runner", "iteration", "warmup", "number", "step", "seconds"}

// StepTime is how long one step of a job ran.
type StepTime struct {
	Number   int
	Name     string
	Duration time.Duration
}

// StepTimes returns the duration of every step that started and ended, in the order GitHub numbers them.
func StepTimes(steps []github.Step) []StepTime {
	var out []StepTime
	for _, s := range steps {
		if s.StartedAt.IsZero() || s.CompletedAt.IsZero() {
			continue
		}
		out = append(out, StepTime{Number: s.Number, Name: s.Name, Duration: s.CompletedAt.Sub(s.StartedAt)})
	}
	slices.SortFunc(out, func(a, b StepTime) int { return a.Number - b.Number })
	return out
}

// StepWriter writes the steps of each record as CSV, flushing per record like Writer.
type StepWriter struct {
	w *csv.Writer
}

// NewStepWriter writes the step header to w.
func NewStepWriter(w io.Writer) (*StepWriter, error) {
	cw := csv.NewWriter(w)
	if err := cw.Write(stepHeader); err != nil {
		return nil, err
	}
	cw.Flush()
	return &StepWriter{w: cw}, cw.Error()
}

// Write appends one row per step of r and flushes them.
func (w *StepWriter) Write(r Record) error {
	for _, s := range r.Steps {
		row := []string{
			strconv.FormatInt(r.RunID, 10), r.Workflow, r.Runner, strconv.Itoa(r.Iteration), strconv.FormatBool(r.Warmup),
			strconv.Itoa(s.Number), s.Name, strconv.FormatInt(int64(s.Duration/time.Second), 10),
		}
		if err := w.w.Write(row); err != nil {
			return fmt.Errorf("write step: %w", err)
		}
	}
	w.w.Flush()
	return w.w.Error()
}

// ReadSteps parses a step file and sets the Steps of each record of recs with a matching run ID.
func ReadSteps(r io.Reader, recs []Record) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = len(stepHeader)
	rows, err := cr.ReadAll()
	if err != nil {
		return err
	}
	if len(rows) == 0 || !slices.Equal(rows[0], stepHeader) {
		return errors.New("not a step file: wrong CSV header")
	}
	byRun := map[int64][]StepTime{}
	for i, row := range rows[1:] {
		id, idErr := strconv.ParseInt(row[0], 10, 64)
		number, numErr := strconv.Atoi(row[5])
		secs, secErr := strconv.ParseInt(row[7], 10, 64)
		if err := errors.Join(idErr, numErr, secErr); err != nil {
			return fmt.Errorf("line %d: %w", i+firstDataLine, err)
		}
		byRun[id] = append(byRun[id], StepTime{Number: number, Name: row[6], Duration: time.Duration(secs) * time.Second})
	}
	for i := range recs {
		recs[i].Steps = byRun[recs[i].RunID]
	}
	return nil
}

// StepsFile returns the name of the step file that goes with a run's CSV.
func StepsFile(csvName string) string {
	return strings.TrimSuffix(csvName, csvExt) + stepsSuffix
}
