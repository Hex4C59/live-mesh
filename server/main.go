package main

import (
	"fmt"
	"os"

	"github.com/Hex4C59/live-mesh/server/internal/roomadmin"
	"github.com/Hex4C59/live-mesh/server/internal/startup"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "room" {
		if err := roomadmin.ManageRoom(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ROOM_FAILED", err)
			os.Exit(1)
		}
		return
	}
	code, err := startup.Run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(code)
	}
}
