// Package observability provides Prometheus metrics, OpenTelemetry tracing,
// W3C traceparent propagation, structured log correlation, and loopback-only
// diagnostics (/metrics, /healthz, /debug/pprof/*) for LiveMesh (M4).
package observability

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Metrics owns an isolated Prometheus registry and low-cardinality LiveMesh
// metric families. All methods are nil-safe so single-instance tests and
// lightweight callers can omit observability without extra guards.
type Metrics struct {
	instanceID string
	registry   *prometheus.Registry

	wsConnectionsActive    *prometheus.GaugeVec
	wsBytesSentTotal       *prometheus.CounterVec
	controlRequestsTotal   *prometheus.CounterVec
	controlDurationSeconds *prometheus.HistogramVec
	interactionEventsTotal *prometheus.CounterVec
	degradationLevel       *prometheus.GaugeVec
	degradationTransitions *prometheus.CounterVec
	slowConsumerDiscTotal  *prometheus.CounterVec
	clusterOwnerEpoch      *prometheus.GaugeVec
	clusterLeaseEvents     *prometheus.CounterVec
	clusterForwardDuration *prometheus.HistogramVec
	controlStoreTxDuration *prometheus.HistogramVec
}

// NewMetrics constructs an isolated Prometheus registry with Go runtime,
// process, and LiveMesh business/cluster metrics.
func NewMetrics(instanceID string) *Metrics {
	if instanceID == "" {
		instanceID = "single"
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		instanceID: instanceID,
		registry:   reg,
		wsConnectionsActive: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "livemesh_ws_connections_active",
			Help: "Current number of active WebSocket connections.",
		}, []string{"instance_id"}),
		wsBytesSentTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_ws_bytes_sent_total",
			Help: "Total business signaling bytes sent over WebSocket by logical channel.",
		}, []string{"instance_id", "channel"}),
		controlRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_control_requests_total",
			Help: "Total control plane requests handled by action and outcome.",
		}, []string{"instance_id", "action", "result"}),
		controlDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "livemesh_control_duration_seconds",
			Help:    "End-to-end control plane command latency in seconds.",
			Buckets: []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"instance_id", "action"}),
		interactionEventsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_interaction_events_total",
			Help: "Total interaction events (chat/like) by kind and outcome.",
		}, []string{"instance_id", "kind", "result"}),
		degradationLevel: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "livemesh_degradation_level",
			Help: "Current hot-room degradation level (0..3).",
		}, []string{"instance_id"}),
		degradationTransitions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_degradation_transitions_total",
			Help: "Total hot-room degradation level transitions by direction.",
		}, []string{"instance_id", "direction"}),
		slowConsumerDiscTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_slow_consumer_disconnects_total",
			Help: "Total connections closed due to slow-consumer isolation or control queue saturation.",
		}, []string{"instance_id", "reason"}),
		clusterOwnerEpoch: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "livemesh_cluster_owner_epoch",
			Help: "Current room lease owner_epoch held by this instance (0 if standby).",
		}, []string{"instance_id"}),
		clusterLeaseEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "livemesh_cluster_lease_events_total",
			Help: "Total cluster room lease lifecycle events.",
		}, []string{"instance_id", "event"}),
		clusterForwardDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "livemesh_cluster_forward_duration_seconds",
			Help:    "NATS cross-gateway command forwarding latency in seconds.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2},
		}, []string{"instance_id", "action", "result"}),
		controlStoreTxDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "livemesh_controlstore_tx_duration_seconds",
			Help:    "PostgreSQL controlstore transaction latency in seconds.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2},
		}, []string{"instance_id", "op", "result"}),
	}

	reg.MustRegister(
		m.wsConnectionsActive,
		m.wsBytesSentTotal,
		m.controlRequestsTotal,
		m.controlDurationSeconds,
		m.interactionEventsTotal,
		m.degradationLevel,
		m.degradationTransitions,
		m.slowConsumerDiscTotal,
		m.clusterOwnerEpoch,
		m.clusterLeaseEvents,
		m.clusterForwardDuration,
		m.controlStoreTxDuration,
	)

	// Pre-initialize gauges so /metrics exposes them even before first traffic.
	m.wsConnectionsActive.WithLabelValues(m.instanceID).Set(0)
	m.degradationLevel.WithLabelValues(m.instanceID).Set(0)
	m.clusterOwnerEpoch.WithLabelValues(m.instanceID).Set(0)

	return m
}

func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return nil
	}
	return m.registry
}

func (m *Metrics) InstanceID() string {
	if m == nil {
		return ""
	}
	return m.instanceID
}

func (m *Metrics) SetActiveConnections(n int) {
	if m == nil {
		return
	}
	m.wsConnectionsActive.WithLabelValues(m.instanceID).Set(float64(n))
}

func (m *Metrics) AddBytesSent(channel string, n int) {
	if m == nil || n <= 0 {
		return
	}
	if channel == "" {
		channel = "other"
	}
	m.wsBytesSentTotal.WithLabelValues(m.instanceID, channel).Add(float64(n))
}

func (m *Metrics) ObserveControl(action, result string, d time.Duration) {
	if m == nil {
		return
	}
	if action == "" {
		action = "unknown"
	}
	if result == "" {
		result = "ok"
	}
	m.controlRequestsTotal.WithLabelValues(m.instanceID, action, result).Inc()
	m.controlDurationSeconds.WithLabelValues(m.instanceID, action).Observe(d.Seconds())
}

func (m *Metrics) IncInteraction(kind, result string) {
	if m == nil {
		return
	}
	if kind == "" {
		kind = "unknown"
	}
	if result == "" {
		result = "accepted"
	}
	m.interactionEventsTotal.WithLabelValues(m.instanceID, kind, result).Inc()
}

func (m *Metrics) SetDegradationLevel(level int, direction string) {
	if m == nil {
		return
	}
	m.degradationLevel.WithLabelValues(m.instanceID).Set(float64(level))
	if direction == "up" || direction == "down" {
		m.degradationTransitions.WithLabelValues(m.instanceID, direction).Inc()
	}
}

func (m *Metrics) IncSlowConsumerDisconnect(reason string) {
	if m == nil {
		return
	}
	if reason == "" {
		reason = "slow_consumer"
	}
	m.slowConsumerDiscTotal.WithLabelValues(m.instanceID, reason).Inc()
}

func (m *Metrics) SetClusterOwnerEpoch(epoch int64) {
	if m == nil {
		return
	}
	m.clusterOwnerEpoch.WithLabelValues(m.instanceID).Set(float64(epoch))
}

func (m *Metrics) IncClusterLeaseEvent(event string) {
	if m == nil {
		return
	}
	if event == "" {
		event = "unknown"
	}
	m.clusterLeaseEvents.WithLabelValues(m.instanceID, event).Inc()
}

func (m *Metrics) ObserveClusterForward(action, result string, d time.Duration) {
	if m == nil {
		return
	}
	if action == "" {
		action = "unknown"
	}
	if result == "" {
		result = "ok"
	}
	m.clusterForwardDuration.WithLabelValues(m.instanceID, action, result).Observe(d.Seconds())
}

func (m *Metrics) ObserveControlStoreTx(op, result string, d time.Duration) {
	if m == nil {
		return
	}
	if op == "" {
		op = "unknown"
	}
	if result == "" {
		result = "ok"
	}
	m.controlStoreTxDuration.WithLabelValues(m.instanceID, op, result).Observe(d.Seconds())
}
