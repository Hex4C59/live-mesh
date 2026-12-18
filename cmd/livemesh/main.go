package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/Hex4C59/live-mesh/internal/gateway"
)

func main() {
	address := flag.String("listen", "127.0.0.1:8787", "local IPv4 endpoint")
	stdin := flag.Bool("stdin-stop", false, "stop when stdin closes or receives input")
	flag.Parse()
	g, err := gateway.New(os.Getenv("LIVEMESH_TOKEN_A"), os.Getenv("LIVEMESH_TOKEN_B"), slog.New(slog.NewJSONHandler(os.Stderr, nil)))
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
	fmt.Printf("READY ws://%s/ws\n", l.Addr())
	if err := g.Serve(ctx, l); err != nil {
		fmt.Fprintln(os.Stderr, "SERVE_FAILED", err)
		os.Exit(1)
	}
}
