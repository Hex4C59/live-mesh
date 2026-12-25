package roomadmin

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomquery"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func notifyCommit(version int64) {
	raw, ns := os.Getenv("LIVEMESH_REDIS_URL"), os.Getenv("LIVEMESH_CACHE_NAMESPACE")
	if raw == "" && ns == "" {
		return
	}
	cache := roomquery.OpenCache(raw, ns, slog.New(slog.DiscardHandler))
	defer cache.Close()
	if !cache.Invalidate(context.Background(), version) {
		fmt.Fprintln(os.Stderr, "CACHE_INVALIDATION_UNCONFIRMED")
	}
}

func ManageRoom(args []string) error {
	if len(args) == 0 {
		return errors.New("INVALID_COMMAND")
	}
	ctx, cancel := context.WithTimeout(context.Background(), roomstore.Budget)
	defer cancel()
	dsn := os.Getenv("LIVEMESH_DATABASE_URL")
	switch args[0] {
	case "rename":
		fs := flag.NewFlagSet("rename", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		version := fs.String("expected-version", "", "")
		title := fs.String("title", "", "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return errors.New("INVALID_COMMAND")
		}
		expected, err := strconv.ParseInt(*version, 10, 64)
		if err != nil {
			return errors.New("INVALID_VERSION")
		}
		change, err := roomstore.Rename(ctx, dsn, expected, *title)
		if errors.Is(err, roomstore.ErrUpdateUnknown) {
			return fmt.Errorf("%w: check with room show", err)
		}
		if err != nil {
			return err
		}
		status := "UNCHANGED"
		if change.Updated {
			status = "UPDATED"
			notifyCommit(change.Version)
		}
		fmt.Printf("%s version=%d effective=next_start\n", status, change.Version)
	case "show":
		if len(args) != 1 {
			return errors.New("INVALID_COMMAND")
		}
		p, err := roomstore.Load(ctx, dsn, room.PresetID, nil)
		if err != nil {
			return err
		}
		fmt.Printf("room=%d title=%q owner=%s version=%d\n", p.ID, p.Title, p.Owner, p.Version)
	case "init":
		if len(args) != 1 {
			return errors.New("INVALID_COMMAND")
		}
		created, err := roomstore.Init(ctx, dsn)
		if err != nil {
			return err
		}
		if created {
			notifyCommit(1)
			fmt.Println("CREATED")
		} else {
			fmt.Println("EXISTS")
		}
	default:
		return errors.New("INVALID_COMMAND")
	}
	return nil
}
