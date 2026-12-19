package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
)

func main() {
	address := flag.String("listen", "127.0.0.1:8787", "local IPv4 endpoint")
	stdin := flag.Bool("stdin-stop", false, "stop when stdin closes or receives input")
	mode := flag.String("mock-media", adapters.Normal, "local simulation: normal, hold-ready, hold-revoke, deny-watch, deny-revoke")
	format := flag.String("mock-address", "path", "mock address format: path or query")
	flag.Parse()
	media := adapters.Mock{Mode: *mode, Address: *format}
	if !media.Valid() {
		fmt.Fprintln(os.Stderr, "START_FAILED invalid mock media mode or address format")
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	g, err := gateway.New(os.Getenv("LIVEMESH_TOKEN_A"), os.Getenv("LIVEMESH_TOKEN_B"), logger, media)
	if err != nil {
		fmt.Fprintln(os.Stderr, "START_FAILED", err)
		os.Exit(1)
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
	logger.Info("simulated media", "mock_media", *mode)
	fmt.Printf("READY ws://%s/ws\n", l.Addr())
	if err := g.Serve(ctx, l); err != nil {
		fmt.Fprintln(os.Stderr, "SERVE_FAILED", err)
		os.Exit(1)
	}
}
