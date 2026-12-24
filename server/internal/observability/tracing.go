package observability

import (
	"context"
	"errors"
	"io"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// TraceConfig selects the OpenTelemetry tracing exporter mode.
// Supported modes: "" / "off" (noop), "memory" (in-process test exporter),
// "otlp" (OTLP/HTTP exporter to Endpoint).
type TraceConfig struct {
	Mode        string
	Endpoint    string
	ServiceName string
	InstanceID  string
}

// Tracing wraps an OpenTelemetry TracerProvider and W3C TraceContext helpers.
type Tracing struct {
	Provider *sdktrace.TracerProvider
	Tracer   trace.Tracer
	Memory   *tracetest.InMemoryExporter
}

var w3cPropagator = propagation.TraceContext{}

// NewTracing initializes tracing according to cfg. In "off" mode it returns a
// zero-overhead noop tracer.
func NewTracing(ctx context.Context, cfg TraceConfig) (*Tracing, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" || mode == "off" {
		return &Tracing{Tracer: noop.NewTracerProvider().Tracer("livemesh")}, nil
	}
	svc := cfg.ServiceName
	if svc == "" {
		svc = "livemesh-server"
	}
	inst := cfg.InstanceID
	if inst == "" {
		inst = "single"
	}
	res := resource.NewSchemaless(
		attribute.String("service.name", svc),
		attribute.String("livemesh.instance_id", inst),
	)

	var (
		opts   []sdktrace.TracerProviderOption
		memExp *tracetest.InMemoryExporter
	)
	opts = append(opts, sdktrace.WithResource(res))

	switch mode {
	case "memory":
		memExp = tracetest.NewInMemoryExporter()
		opts = append(opts, sdktrace.WithSyncer(memExp))
	case "otlp":
		endpoint := strings.TrimSpace(cfg.Endpoint)
		if endpoint == "" {
			return nil, errors.New("OTEL_ENDPOINT_REQUIRED")
		}
		expOpts := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(endpoint)}
		exp, err := otlptracehttp.New(ctx, expOpts...)
		if err != nil {
			return nil, err
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	default:
		return nil, errors.New("INVALID_OTEL_MODE")
	}

	tp := sdktrace.NewTracerProvider(opts...)
	return &Tracing{
		Provider: tp,
		Tracer:   tp.Tracer("livemesh"),
		Memory:   memExp,
	}, nil
}

// Shutdown flushes pending spans and closes the TracerProvider.
func (t *Tracing) Shutdown(ctx context.Context) error {
	if t == nil || t.Provider == nil {
		return nil
	}
	return t.Provider.Shutdown(ctx)
}

// StartSpan starts a child span on t.Tracer, safely falling back to a noop span.
func (t *Tracing) StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	if t == nil || t.Tracer == nil {
		return ctx, trace.SpanFromContext(ctx)
	}
	if len(attrs) > 0 {
		return t.Tracer.Start(ctx, name, trace.WithAttributes(attrs...))
	}
	return t.Tracer.Start(ctx, name)
}

// InjectTraceParent serializes the active SpanContext into a W3C traceparent
// header string for cross-instance NATS propagation (AC-88).
func InjectTraceParent(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	carrier := propagation.MapCarrier{}
	w3cPropagator.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// ExtractTraceParent restores a remote W3C traceparent into ctx so child spans
// on the receiving instance join the same distributed trace (AC-88).
func ExtractTraceParent(ctx context.Context, traceParent string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(traceParent) == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{"traceparent": traceParent}
	return w3cPropagator.Extract(ctx, carrier)
}

// LogFields returns slog key-value pairs ("trace_id", "span_id") when ctx
// carries a valid OpenTelemetry SpanContext, or nil otherwise.
func LogFields(ctx context.Context) []any {
	if ctx == nil {
		return nil
	}
	sc := trace.SpanFromContext(ctx).SpanContext()
	if !sc.IsValid() {
		return nil
	}
	return []any{"trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String()}
}

// DiscardCloser is a convenience helper for tests.
var _ = io.Discard
