// Tests step durations and their CSV round trip.

package bench

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// TestStepTimes checks that steps come out ordered with their durations, without those that never ran.
func TestStepTimes(t *testing.T) {
	got := StepTimes([]github.Step{
		{Number: 2, Name: "Build", StartedAt: at(5), CompletedAt: at(9)},
		{Number: 1, Name: "Set up job", StartedAt: at(1), CompletedAt: at(5)},
		{Number: 3, Name: "never ran"},
	})
	want := []StepTime{{1, "Set up job", 4 * time.Second}, {2, "Build", 4 * time.Second}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("StepTimes = %+v, want %+v", got, want)
	}
}

// TestStepsRoundTrip checks that ReadSteps gives each record back the steps StepWriter wrote for its run.
func TestStepsRoundTrip(t *testing.T) {
	recs := []Record{
		{RunID: 1, Steps: []StepTime{{1, "Set up job", time.Second}, {2, "Run a, b", 3 * time.Second}}},
		{RunID: 2},
	}
	var buf bytes.Buffer
	w, err := NewStepWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := w.Write(r); err != nil {
			t.Fatal(err)
		}
	}
	got := []Record{{RunID: 1}, {RunID: 2}}
	if err := ReadSteps(&buf, got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, recs) {
		t.Errorf("round trip = %+v, want %+v", got, recs)
	}
	if err := ReadSteps(strings.NewReader("a,b,c,d,e,f,g,h\n"), got); err == nil {
		t.Error("want an error for a wrong header")
	}
}

// TestIsSideFile checks that step and burst files are not taken for results.
func TestIsSideFile(t *testing.T) {
	for name, want := range map[string]bool{"a.csv": false, "a.steps.csv": true, "a.bursts.csv": true} {
		if got := IsSideFile(name); got != want {
			t.Errorf("IsSideFile(%q) = %v, want %v", name, got, want)
		}
	}
}
