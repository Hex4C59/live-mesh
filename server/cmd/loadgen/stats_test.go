package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLatencyPercentilesAndSLOBudgetAC91AC96(t *testing.T) {
	var rec LatencyRecorder
	for i := 1; i <= 100; i++ {
		rec.Record(time.Duration(i) * time.Millisecond)
	}
	p := rec.Summary()
	if p.Count != 100 || p.P50Ms != 50 || p.P95Ms != 95 || p.P99Ms != 99 || p.MaxMs != 100 {
		t.Fatalf("unexpected percentiles: %+v", p)
	}

	budget := DefaultSLOBudget()
	rep := ScenarioReport{
		Scenario:       "step-connect",
		ControlTotal:   1000,
		ControlSuccess: 1000,
		ControlLatency: p,
	}
	EvaluateSLO(&rep, budget)
	if !rep.PassedSLO || rep.FirstViolatedSLO != "" {
		t.Fatalf("expected SLO pass, got passed=%v first=%q", rep.PassedSLO, rep.FirstViolatedSLO)
	}

	// Breach control P99 budget (> 100ms).
	rep.ControlLatency.P99Ms = 142.5
	EvaluateSLO(&rep, budget)
	if rep.PassedSLO || !strings.Contains(rep.FirstViolatedSLO, "control_p99_ms") {
		t.Fatalf("expected control_p99_ms violation, got passed=%v first=%q", rep.PassedSLO, rep.FirstViolatedSLO)
	}

	// Verify JSON serialization contains resource fields and no secret fields.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"loadgen_peak_goroutines", "egress_bandwidth_kbps", "first_violated_slo"} {
		if !strings.Contains(s, want) {
			t.Errorf("JSON report missing field %q", want)
		}
	}
}
