package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.yaml.in/yaml/v3"
)

func TestMetricsExpositionAndLowCardinalityAC87(t *testing.T) {
	m := NewMetrics("I1")
	m.SetActiveConnections(12)
	m.AddBytesSent("control", 512)
	m.AddBytesSent("chat", 1024)
	m.ObserveControl("start_live", "ok", 18*time.Millisecond)
	m.IncInteraction("chat", "accepted")
	m.SetDegradationLevel(2, "up")
	m.IncSlowConsumerDisconnect("slow_consumer")
	m.SetClusterOwnerEpoch(3)
	m.IncClusterLeaseEvent("acquired")
	m.ObserveClusterForward("join_room", "ok", 4*time.Millisecond)
	m.ObserveControlStoreTx("start_live", "ok", 6*time.Millisecond)

	h := NewAdminHandler(m, func() HealthStatus {
		return HealthStatus{Status: "ok", InstanceID: "I1", IsOwner: true, OwnerEpoch: 3, ActiveConnections: 12}
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status=%d", rec.Code)
	}
	body := rec.Body.String()

	requiredFamilies := []string{
		"livemesh_ws_connections_active",
		"livemesh_ws_bytes_sent_total",
		"livemesh_control_requests_total",
		"livemesh_control_duration_seconds",
		"livemesh_interaction_events_total",
		"livemesh_degradation_level",
		"livemesh_degradation_transitions_total",
		"livemesh_slow_consumer_disconnects_total",
		"livemesh_cluster_owner_epoch",
		"livemesh_cluster_lease_events_total",
		"livemesh_cluster_forward_duration_seconds",
		"livemesh_controlstore_tx_duration_seconds",
	}
	for _, fam := range requiredFamilies {
		if !strings.Contains(body, fam) {
			t.Errorf("missing expected metric family %q in /metrics", fam)
		}
	}

	// AC-87: High-cardinality / secret labels must never appear in metrics.
	forbidden := []string{"user_id=", "session_id=", "command_id=", "request_id=", "token=", "postgres://", "redis://", "nats://"}
	for _, bad := range forbidden {
		if strings.Contains(body, bad) {
			t.Errorf("metrics output leaked forbidden label/secret %q", bad)
		}
	}
}

func TestTracingPropagationAndLogCorrelationAC88(t *testing.T) {
	ctx := context.Background()
	tr1, err := NewTracing(ctx, TraceConfig{Mode: "memory", InstanceID: "I1"})
	if err != nil {
		t.Fatalf("init tracing I1: %v", err)
	}
	defer tr1.Shutdown(ctx)

	tr2, err := NewTracing(ctx, TraceConfig{Mode: "memory", InstanceID: "I2"})
	if err != nil {
		t.Fatalf("init tracing I2: %v", err)
	}
	defer tr2.Shutdown(ctx)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	// Gateway I1 receives StartLive and forwards via NATS traceparent.
	gwCtx, gwSpan := tr1.StartSpan(ctx, "gateway.handle_command",
		attribute.String("action", "start_live"),
		attribute.String("instance_id", "I1"),
	)
	tp := InjectTraceParent(gwCtx)
	if tp == "" {
		t.Fatal("expected non-empty W3C traceparent")
	}
	logger.Info("gateway_forward", append([]any{"request_id", "live-1", "command_id", "cmd123", "owner_epoch", int64(2)}, LogFields(gwCtx)...)...)

	// Owner I2 extracts traceparent and runs room -> controlstore -> adapter spans.
	remoteCtx := ExtractTraceParent(context.Background(), tp)
	roomCtx, roomSpan := tr2.StartSpan(remoteCtx, "room.actor_exec", attribute.String("action", "start_live"))
	_, txSpan := tr2.StartSpan(roomCtx, "controlstore.tx", attribute.String("op", "start_live"))
	txSpan.End()
	_, mediaSpan := tr2.StartSpan(roomCtx, "media.adapter_call", attribute.String("op", "publish"))
	mediaSpan.End()
	logger.Info("owner_committed", append([]any{"request_id", "live-1", "command_id", "cmd123", "owner_epoch", int64(2)}, LogFields(roomCtx)...)...)
	roomSpan.End()
	gwSpan.End()

	spans1 := tr1.Memory.GetSpans()
	spans2 := tr2.Memory.GetSpans()
	if len(spans1) != 1 || len(spans2) != 3 {
		t.Fatalf("expected 1 span on I1 and 3 on I2, got %d and %d", len(spans1), len(spans2))
	}
	rootTraceID := spans1[0].SpanContext.TraceID().String()
	for _, sp := range spans2 {
		if sp.SpanContext.TraceID().String() != rootTraceID {
			t.Errorf("span %s trace_id=%s != root %s", sp.Name, sp.SpanContext.TraceID().String(), rootTraceID)
		}
	}

	// Verify structured JSON logs correlate trace_id, span_id, request_id, command_id, owner_epoch.
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON log lines, got %d", len(lines))
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
		if entry["trace_id"] != rootTraceID {
			t.Errorf("line %d trace_id=%v want %s", i, entry["trace_id"], rootTraceID)
		}
		if entry["span_id"] == "" || entry["request_id"] != "live-1" || entry["command_id"] != "cmd123" {
			t.Errorf("line %d missing correlation fields: %v", i, entry)
		}
	}
}

type alertRuleFile struct {
	Groups []struct {
		Name  string `yaml:"name"`
		Rules []struct {
			Alert       string            `yaml:"alert"`
			Expr        string            `yaml:"expr"`
			For         string            `yaml:"for"`
			Labels      map[string]string `yaml:"labels"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

func TestPrometheusAlertRulesAC89(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deploy", "observability", "alerts.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read alerts.yml: %v", err)
	}
	var parsed alertRuleFile
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse alerts.yml: %v", err)
	}
	if len(parsed.Groups) == 0 {
		t.Fatal("alerts.yml has no groups")
	}

	// Collect all metric names exported by Metrics.Registry() after recording sample observations.
	m := NewMetrics("I1")
	m.ObserveControl("start_live", "error", 200*time.Millisecond)
	m.SetDegradationLevel(2, "up")
	m.IncClusterLeaseEvent("fenced")
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	knownMetrics := make(map[string]bool, len(mfs))
	for _, mf := range mfs {
		knownMetrics[mf.GetName()] = true
		knownMetrics[mf.GetName()+"_bucket"] = true
	}

	expectedAlerts := map[string]string{
		"LiveMeshHighControlErrorRate":        "livemesh_control_requests_total",
		"LiveMeshControlLatencyP99High":       "livemesh_control_duration_seconds_bucket",
		"LiveMeshHotRoomDegradationSustained": "livemesh_degradation_level",
		"LiveMeshLeaseLossOrFailoverSpike":    "livemesh_cluster_lease_events_total",
	}
	seen := make(map[string]bool)
	for _, g := range parsed.Groups {
		for _, r := range g.Rules {
			seen[r.Alert] = true
			if strings.TrimSpace(r.Expr) == "" || r.Labels["severity"] == "" || r.Annotations["summary"] == "" {
				t.Errorf("alert %q missing expr/severity/summary", r.Alert)
			}
			if metricRef, ok := expectedAlerts[r.Alert]; ok {
				if !strings.Contains(r.Expr, metricRef) {
					t.Errorf("alert %q expr does not reference expected metric %q", r.Alert, metricRef)
				}
				if !knownMetrics[metricRef] {
					t.Errorf("alert %q references unknown metric %q not registered in Metrics", r.Alert, metricRef)
				}
			}
		}
	}
	for name := range expectedAlerts {
		if !seen[name] {
			t.Errorf("missing required alert rule %q in alerts.yml", name)
		}
	}
}

func TestAdminLoopbackBoundaryAndPprofAC90(t *testing.T) {
	for _, bad := range []string{"0.0.0.0:9090", "192.168.1.5:9090", ":9090", "example.com:9090", "invalid"} {
		if err := ValidateLoopbackAddr(bad); err == nil {
			t.Errorf("expected ValidateLoopbackAddr(%q) to fail", bad)
		}
	}
	for _, good := range []string{"127.0.0.1:0", "127.0.0.1:9090", "[::1]:9090", "localhost:9090"} {
		if err := ValidateLoopbackAddr(good); err != nil {
			t.Errorf("expected ValidateLoopbackAddr(%q) to pass, got %v", good, err)
		}
	}

	m := NewMetrics("I1")
	h := NewAdminHandler(m, func() HealthStatus {
		return HealthStatus{Status: "ok", InstanceID: "I1", IsOwner: true, OwnerEpoch: 2, ActiveConnections: 5}
	})

	// /healthz
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status=%d", rec.Code)
	}
	var st HealthStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode /healthz: %v", err)
	}
	if st.Status != "ok" || st.InstanceID != "I1" || !st.IsOwner || st.OwnerEpoch != 2 || st.ActiveConnections != 5 {
		t.Fatalf("unexpected healthz payload: %+v", st)
	}

	// /debug/pprof/
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "goroutine") {
		t.Fatalf("GET /debug/pprof/ failed: code=%d", rec2.Code)
	}
}
