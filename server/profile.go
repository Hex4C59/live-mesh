package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func manageRoom(args []string) error {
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
		}
		fmt.Printf("%s version=%d effective=next_start\n", status, change.Version)
	case "show":
		if len(args) != 1 {
			return errors.New("INVALID_COMMAND")
		}
		p, err := roomstore.Load(ctx, dsn)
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
			fmt.Println("CREATED")
		} else {
			fmt.Println("EXISTS")
		}
	default:
		return errors.New("INVALID_COMMAND")
	}
	return nil
}
