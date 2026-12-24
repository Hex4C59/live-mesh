package observability

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// HealthStatus is returned by GET /healthz on the loopback diagnostics server.
type HealthStatus struct {
	Status            string `json:"status"`
	InstanceID        string `json:"instance_id"`
	IsOwner           bool   `json:"is_owner"`
	OwnerEpoch        int64  `json:"owner_epoch"`
	ActiveConnections int    `json:"active_connections"`
}

// ValidateLoopbackAddr enforces that diagnostics (/metrics, /debug/pprof/*)
// bind strictly to a loopback interface (AC-90).
func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || port == "" {
		return errors.New("INVALID_METRICS_LISTEN_ADDR")
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("METRICS_LISTEN_MUST_BE_LOOPBACK")
	}
	return nil
}

// NewAdminHandler builds an isolated HTTP mux serving /metrics, /healthz, and
// /debug/pprof/* without touching http.DefaultServeMux.
func NewAdminHandler(m *Metrics, health func() HealthStatus) http.Handler {
	mux := http.NewServeMux()
	if m != nil && m.Registry() != nil {
		mux.Handle("/metrics", promhttp.HandlerFor(m.Registry(), promhttp.HandlerOpts{}))
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		st := HealthStatus{Status: "ok"}
		if health != nil {
			st = health()
			if st.Status == "" {
				st.Status = "ok"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
	})
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

// ListenAdmin validates that addr is loopback-only and starts an isolated HTTP
// diagnostics listener.
func ListenAdmin(addr string, m *Metrics, health func() HealthStatus) (*http.Server, net.Listener, error) {
	if err := ValidateLoopbackAddr(addr); err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	srv := &http.Server{
		Handler:           NewAdminHandler(m, health),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return srv, ln, nil
}
