package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/cluster"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomquery"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "room" {
		if err := manageRoom(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ROOM_FAILED", err)
			os.Exit(1)
		}
		return
	}
	address := flag.String("listen", "127.0.0.1:8787", "local IPv4 endpoint")
	stdin := flag.Bool("stdin-stop", false, "stop when stdin closes or receives input")
	mode := flag.String("mock-media", adapters.Normal, "local simulation: normal, hold-ready, hold-revoke, deny-watch, deny-revoke")
	format := flag.String("mock-address", "path", "mock address format: path or query")
	rtc := flag.String("mock-rtc", "off", "local RTC simulation: off, normal, hold-grant, deny-grant, hold-revoke, deny-revoke")
	instanceID := flag.String("instance-id", "", "multi-instance ID (enables M3 cluster mode when set with --nats-url)")
	natsURL := flag.String("nats-url", os.Getenv("LIVEMESH_NATS_URL"), "NATS server URL for multi-instance mode")
	leaseTTL := flag.Duration("lease-ttl", 6*time.Second, "room owner lease TTL in multi-instance mode")
	flag.Parse()
	media := adapters.Mock{Mode: *mode, Address: *format, RTC: *rtc}
	if *rtc == "" || !media.Valid() {
		fmt.Fprintln(os.Stderr, "START_FAILED invalid mock media mode or address format")
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	tokens := gateway.Credentials{"A": os.Getenv("LIVEMESH_TOKEN_A"), "B": os.Getenv("LIVEMESH_TOKEN_B")}
	if token, ok := os.LookupEnv("LIVEMESH_TOKEN_C"); ok {
		tokens["C"] = token
	}
	dsn := os.Getenv("LIVEMESH_DATABASE_URL")
	loadCtx, cancelLoad := context.WithTimeout(context.Background(), roomstore.Budget)
	profile, err := roomstore.Load(loadCtx, dsn, room.PresetID, nil)
	cancelLoad()
	if err != nil {
		fmt.Fprintln(os.Stderr, "START_FAILED", err)
		os.Exit(1)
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
			fmt.Fprintln(os.Stderr, "START_FAILED", err)
			os.Exit(1)
		}
		defer ctrlStore.Close()
		bus, err := cluster.DialBus(*natsURL, *instanceID, logger)
		if err != nil {
			fmt.Fprintln(os.Stderr, "START_FAILED", err)
			os.Exit(1)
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
			fmt.Fprintln(os.Stderr, "START_FAILED", err)
			os.Exit(1)
		}
	} else {
		ctrlCtx, cancelCtrl := context.WithTimeout(context.Background(), controlstore.StartupBudget)
		ctrlStore, recovery, err := controlstore.OpenAndRecover(ctrlCtx, dsn, room.PresetID, time.Now().UTC())
		cancelCtrl()
		if err != nil {
			fmt.Fprintln(os.Stderr, "START_FAILED", err)
			os.Exit(1)
		}
		defer ctrlStore.Close()
		g, err = gateway.NewWithRecovery(profile, reader.Get, tokens, logger, media, ranks, ctrlStore, recovery)
		if err != nil {
			fmt.Fprintln(os.Stderr, "START_FAILED", err)
			os.Exit(1)
		}
	}
	l, err := gateway.Listen(*address)
	if err != nil {
		fmt.Fprintln(os.Stderr, "START_FAILED", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *stdin {
		go func() { var input [1]byte; os.Stdin.Read(input[:]); stop() }()
	}
	logger.Info("simulated media", "mock_media", *mode, "mock_rtc", *rtc, "instance_id", *instanceID)
	fmt.Printf("READY ws://%s/ws\n", l.Addr())
	if err := g.Serve(ctx, l); err != nil {
		fmt.Fprintln(os.Stderr, "SERVE_FAILED", err)
		os.Exit(1)
	}
}
