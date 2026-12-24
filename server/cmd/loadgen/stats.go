package main

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"
)

// SLOBudget defines the pre-agreed M4 performance thresholds.
type SLOBudget struct {
	MinControlSuccessRate float64 `json:"min_control_success_rate"` // e.g. 0.999
	MaxControlP99Ms       float64 `json:"max_control_p99_ms"`       // e.g. 100
	MaxInteractionP99Ms   float64 `json:"max_interaction_p99_ms"`   // e.g. 200
	MaxFailoverMs         float64 `json:"max_failover_ms"`          // e.g. 2000
}

func DefaultSLOBudget() SLOBudget {
	return SLOBudget{
		MinControlSuccessRate: 0.999,
		MaxControlP99Ms:       100,
		MaxInteractionP99Ms:   200,
		MaxFailoverMs:         2000,
	}
}

type LatencyRecorder struct {
	mu      sync.Mutex
	samples []float64 // milliseconds
}

func (r *LatencyRecorder) Record(d time.Duration) {
	ms := float64(d.Microseconds()) / 1000.0
	r.mu.Lock()
	r.samples = append(r.samples, ms)
	r.mu.Unlock()
}

type Percentiles struct {
	Count int     `json:"count"`
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
}

func (r *LatencyRecorder) Summary() Percentiles {
	r.mu.Lock()
	cp := make([]float64, len(r.samples))
	copy(cp, r.samples)
	r.mu.Unlock()
	if len(cp) == 0 {
		return Percentiles{}
	}
	slices.Sort(cp)
	return Percentiles{
		Count: len(cp),
		P50Ms: percentile(cp, 0.50),
		P95Ms: percentile(cp, 0.95),
		P99Ms: percentile(cp, 0.99),
		MaxMs: round2(cp[len(cp)-1]),
	}
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return round2(sorted[idx])
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

type ResourceSample struct {
	ElapsedSec   float64 `json:"elapsed_sec"`
	Goroutines   int     `json:"goroutines"`
	HeapAllocMiB float64 `json:"heap_alloc_mib"`
	SysMiB       float64 `json:"sys_mib"`
	NumGC        uint32  `json:"num_gc"`
}

func sampleSelfResources(elapsed time.Duration) ResourceSample {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ResourceSample{
		ElapsedSec:   round2(elapsed.Seconds()),
		Goroutines:   runtime.NumGoroutine(),
		HeapAllocMiB: round2(float64(ms.HeapAlloc) / (1024 * 1024)),
		SysMiB:       round2(float64(ms.Sys) / (1024 * 1024)),
		NumGC:        ms.NumGC,
	}
}

// ScenarioReport captures full M4 capacity metrics for a single load run (AC-91, AC-96).
type ScenarioReport struct {
	Scenario              string           `json:"scenario"`
	Targets               []string         `json:"targets"`
	Connections           int              `json:"connections"`
	DurationSec           float64          `json:"duration_sec"`
	TargetOpsPerSec       float64          `json:"target_ops_per_sec"`
	ActualOpsPerSec       float64          `json:"actual_ops_per_sec"`
	ControlTotal          int64            `json:"control_total"`
	ControlSuccess        int64            `json:"control_success"`
	ControlSuccessRate    float64          `json:"control_success_rate"`
	ConnectLatency        Percentiles      `json:"connect_latency"`
	ControlLatency        Percentiles      `json:"control_latency"`
	InteractionLatency    Percentiles      `json:"interaction_latency"`
	Timeouts              int64            `json:"timeouts"`
	Rejections            map[string]int64 `json:"rejections"`
	DegradationEvents     int64            `json:"degradation_events"`
	TotalBytesReceived    int64            `json:"total_bytes_received"`
	EgressBandwidthKBps   float64          `json:"egress_bandwidth_kbps"`
	RecoveryMs            float64          `json:"recovery_ms,omitempty"`
	LoadgenPeakGoroutines int              `json:"loadgen_peak_goroutines"`
	LoadgenPeakHeapMiB    float64          `json:"loadgen_peak_heap_mib"`
	ResourceCurve         []ResourceSample `json:"resource_curve,omitempty"`
	Budget                SLOBudget        `json:"budget"`
	PassedSLO             bool             `json:"passed_slo"`
	FirstViolatedSLO      string           `json:"first_violated_slo,omitempty"`
}

// EvaluateSLO checks rep against budget and records the first violated metric.
func EvaluateSLO(rep *ScenarioReport, budget SLOBudget) {
	rep.Budget = budget
	if rep.ControlTotal > 0 {
		rep.ControlSuccessRate = round2(float64(rep.ControlSuccess) / float64(rep.ControlTotal) * 10000) / 10000
	} else {
		rep.ControlSuccessRate = 1.0
	}
	rep.PassedSLO = true
	rep.FirstViolatedSLO = ""

	if rep.ControlTotal > 0 && rep.ControlSuccessRate < budget.MinControlSuccessRate {
		rep.PassedSLO = false
		rep.FirstViolatedSLO = fmt.Sprintf("control_success_rate=%.4f < %.4f", rep.ControlSuccessRate, budget.MinControlSuccessRate)
		return
	}
	if rep.ControlLatency.Count > 0 && rep.ControlLatency.P99Ms > budget.MaxControlP99Ms {
		rep.PassedSLO = false
		rep.FirstViolatedSLO = fmt.Sprintf("control_p99_ms=%.2f > %.2f", rep.ControlLatency.P99Ms, budget.MaxControlP99Ms)
		return
	}
	if rep.InteractionLatency.Count > 0 && rep.InteractionLatency.P99Ms > budget.MaxInteractionP99Ms {
		rep.PassedSLO = false
		rep.FirstViolatedSLO = fmt.Sprintf("interaction_p99_ms=%.2f > %.2f", rep.InteractionLatency.P99Ms, budget.MaxInteractionP99Ms)
		return
	}
	if rep.RecoveryMs > 0 && budget.MaxFailoverMs > 0 && rep.RecoveryMs > budget.MaxFailoverMs {
		rep.PassedSLO = false
		rep.FirstViolatedSLO = fmt.Sprintf("recovery_ms=%.2f > %.2f", rep.RecoveryMs, budget.MaxFailoverMs)
		return
	}
}
