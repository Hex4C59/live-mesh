package startup

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/cluster"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
	"github.com/Hex4C59/live-mesh/server/internal/observability"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomquery"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Run starts the WebSocket gateway with parsed arguments from args (excluding
// the program name). It returns after a clean stop or returns an error with a
// printable message and exit code on failure.
func Run(args []string) (int, error) {
	fs := flag.NewFlagSet("livemesh", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	address := fs.String("listen", "127.0.0.1:8787", "local IPv4 endpoint")
	stdin := fs.Bool("stdin-stop", false, "stop when stdin closes or receives input")
	mode := fs.String("mock-media", adapters.Normal, "local simulation: normal, hold-ready, hold-revoke, deny-watch, deny-revoke")
	format := fs.String("mock-address", "path", "mock address format: path or query")
	rtc := fs.String("mock-rtc", "off", "local RTC simulation: off, normal, hold-grant, deny-grant, hold-revoke, deny-revoke")
	mediaProvider := fs.String("media-provider", "mock", "media adapter provider: mock or streamrelay (isolated single-stream interop only)")
	publishBase := fs.String("publish-base", envOrDefault("LIVEMESH_PUBLISH_BASE", "rtmp://127.0.0.1:1935/live"), "RTMP base URL for --media-provider=streamrelay")
	playBase := fs.String("play-base", envOrDefault("LIVEMESH_PLAY_BASE", "http://127.0.0.1:8080/live"), "HTTP-FLV base URL for --media-provider=streamrelay")
	mediaControlURL := fs.String("media-control-url", os.Getenv("LIVEMESH_MEDIA_CONTROL_URL"), "loopback control URL for StreamRelay media authorization")
	rtcURL := fs.String("rtc-url", os.Getenv("LIVEMESH_RTC_URL"), "RTC UDP base URL (rtc://host:port) for StreamRelay mic authorization")
	mediaControlToken := fs.String("media-control-token", os.Getenv("LIVEMESH_MEDIA_CONTROL_TOKEN"), "X-Control-Token for StreamRelay media authorization")
	instanceID := fs.String("instance-id", "", "multi-instance ID (enables M3 cluster mode when set with --nats-url)")
	natsURL := fs.String("nats-url", os.Getenv("LIVEMESH_NATS_URL"), "NATS server URL for multi-instance mode")
	leaseTTL := fs.Duration("lease-ttl", 6*time.Second, "room owner lease TTL in multi-instance mode")
	metricsListen := fs.String("metrics-listen", "", "loopback HTTP address for /metrics, /healthz, and /debug/pprof/* (disabled when empty)")
	otelMode := fs.String("otel-mode", "off", "OpenTelemetry tracing mode: off, memory, otlp")
	otelEndpoint := fs.String("otel-endpoint", os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"), "OTLP/HTTP trace collector endpoint when -otel-mode=otlp")
	loadtestUsers := fs.Int("loadtest-users", 0, "register N deterministic loopback-only loadtest viewers V0001..V<N> (default 0 disabled)")
	if err := fs.Parse(args); err != nil {
		return 1, fmt.Errorf("START_FAILED invalid arguments: %w", err)
	}
	media, err := SelectMediaAdapter(*mediaProvider, *mode, *format, *rtc, *publishBase, *playBase, *mediaControlURL, *mediaControlToken, *rtcURL)
	if err != nil {
		return 1, fmt.Errorf("START_FAILED %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	tokens := gateway.Credentials{"A": os.Getenv("LIVEMESH_TOKEN_A"), "B": os.Getenv("LIVEMESH_TOKEN_B")}
	if token, ok := os.LookupEnv("LIVEMESH_TOKEN_C"); ok {
		tokens["C"] = token
	}
	for i := 1; i <= *loadtestUsers; i++ {
		uid := fmt.Sprintf("V%04d", i)
		tokens[uid] = "lt-token-" + uid
	}
	dsn := os.Getenv("LIVEMESH_DATABASE_URL")
	loadCtx, cancelLoad := context.WithTimeout(context.Background(), roomstore.Budget)
	profile, err := roomstore.Load(loadCtx, dsn, room.PresetID, nil)
	cancelLoad()
	if err != nil {
		return 1, fmt.Errorf("START_FAILED %w", err)
	}
	raw, ns := os.Getenv("LIVEMESH_REDIS_URL"), os.Getenv("LIVEMESH_CACHE_NAMESPACE")
	cache := roomquery.OpenCache(raw, ns, logger)
	defer cache.Close()
	reader := roomquery.New(dsn, profile, cache, logger)
	defer reader.Close()
	reader.Subscribe()
	var ranks *ranking.Service
	if store := ranking.Open(raw, ns, logger); store != nil {
		defer store.Close()
		heat := ranking.OpenHeat(raw, ns, logger)
		defer heat.Close()
		ranks = ranking.New(store, heat, logger)
	}
	var g *gateway.Server
	if *instanceID != "" {
		ctrlCtx, cancelCtrl := context.WithTimeout(context.Background(), controlstore.StartupBudget)
		ctrlStore, err := controlstore.OpenRaw(ctrlCtx, dsn)
		if err == nil {
			_, err = ctrlStore.GetRoomLease(ctrlCtx, room.PresetID)
		}
		cancelCtrl()
		if err != nil {
			if ctrlStore != nil {
				ctrlStore.Close()
			}
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
		defer ctrlStore.Close()
		bus, err := cluster.DialBus(*natsURL, *instanceID, logger)
		if err != nil {
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
		defer bus.Close()
		dir := cluster.OpenDirectory(raw, ns, logger)
		if dir != nil {
			defer dir.Close()
		}
		g, err = gateway.NewWithCluster(profile, reader.Get, tokens, logger, media, ranks, gateway.ClusterConfig{
			InstanceID: *instanceID,
			Bus:        bus,
			Directory:  dir,
			LeaseStore: ctrlStore,
			Media:      media,
			LeaseTTL:   *leaseTTL,
		})
		if err != nil {
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
	} else {
		ctrlCtx, cancelCtrl := context.WithTimeout(context.Background(), controlstore.StartupBudget)
		ctrlStore, recovery, err := controlstore.OpenAndRecover(ctrlCtx, dsn, room.PresetID, time.Now().UTC())
		cancelCtrl()
		if err != nil {
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
		defer ctrlStore.Close()
		g, err = gateway.NewWithRecovery(profile, reader.Get, tokens, logger, media, ranks, ctrlStore, recovery)
		if err != nil {
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
	}
	obsMetrics := observability.NewMetrics(*instanceID)
	tracing, err := observability.NewTracing(context.Background(), observability.TraceConfig{
		Mode:       *otelMode,
		Endpoint:   *otelEndpoint,
		InstanceID: *instanceID,
	})
	if err != nil {
		return 1, fmt.Errorf("START_FAILED %w", err)
	}
	defer func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = tracing.Shutdown(sCtx)
		sCancel()
	}()
	g.SetObservability(obsMetrics, tracing)
	if *metricsListen != "" {
		adminSrv, adminLn, err := observability.ListenAdmin(*metricsListen, obsMetrics, g.HealthStatus)
		if err != nil {
			return 1, fmt.Errorf("START_FAILED %w", err)
		}
		logger.Info("diagnostics_listening", "addr", adminLn.Addr().String(), "instance_id", *instanceID)
		go func() { _ = adminSrv.Serve(adminLn) }()
		defer func() {
			sCtx, sCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = adminSrv.Shutdown(sCtx)
			sCancel()
		}()
	}
	l, err := gateway.Listen(*address)
	if err != nil {
		return 1, fmt.Errorf("START_FAILED %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *stdin {
		go func() { var input [1]byte; _, _ = os.Stdin.Read(input[:]); stop() }()
	}
	logger.Info("media adapter", "provider", *mediaProvider, "mock_media", *mode, "mock_rtc", *rtc, "instance_id", *instanceID)
	fmt.Printf("READY ws://%s/ws\n", l.Addr().String())
	if err := g.Serve(ctx, l); err != nil && !errors.Is(err, net.ErrClosed) {
		return 1, fmt.Errorf("SERVE_FAILED %w", err)
	}
	return 0, nil
}
