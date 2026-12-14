// Tests step durations, their CSV round trip and their grouping into phases.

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

// TestPhaseOf checks the phase of step names taken from the benchmark workflows.
func TestPhaseOf(t *testing.T) {
	tests := map[phase][]string{
		phaseSetup: {
			"Set up Go", "Install Rust toolchain", "Run actions/checkout@3d3c42e", "Run astral-sh/setup-uv@61cb8a9",
			"Install pnpm", "Install Node.js", "Check out repository",
		},
		phaseDeps:    {"Download dependencies", "Install dependencies", "Run pnpm install", "Run npm ci", "Install"},
		phaseCompile: {"Compile tests", "Build", "Build tests"},
		phaseTests:   {"Run unit and integration tests", "Run tests", "Run pytest", "Test", "Run unit tests"},
		phaseOther:   {"Set up job", "Complete job", "rb-probe", "Post Run actions/checkout@3d3c42e", "Show version information (Rust, cargo, GCC)"},
	}
	for want, names := range tests {
		for _, name := range names {
			if got := phaseOf(name); got != want {
				t.Errorf("phaseOf(%q) = %d, want %d", name, got, want)
			}
		}
	}
}

// TestWritePhases checks the phase medians and compile share, and that records without steps write nothing.
func TestWritePhases(t *testing.T) {
	item := Item{Workflow: "cli", Runner: "mayfly"}
	recs := []Record{{Item: item, Conclusion: ConclusionSuccess, Steps: []StepTime{
		{1, "Compile tests", 30 * time.Second}, {2, "Run tests", 60 * time.Second}, {3, "Build", 10 * time.Second},
	}}}
	var buf bytes.Buffer
	if err := WritePhases(&buf, recs); err != nil {
		t.Fatal(err)
	}
	if want := "| cli | mayfly | 1 | 0s | 0s | 40s | 60s | 0s | 100s | 40% |"; !strings.Contains(buf.String(), want) {
		t.Errorf("phases:\n%s\nwant a row %s", buf.String(), want)
	}
	buf.Reset()
	if err := WritePhases(&buf, []Record{{Item: item, Conclusion: ConclusionSuccess}}); err != nil || buf.Len() != 0 {
		t.Errorf("without steps: %q, err = %v", buf.String(), err)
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
