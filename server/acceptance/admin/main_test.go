//go:build dbtest

package admin

import (
	"fmt"
	"os"
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/roomadmin"
)

// Invoke the product maintenance entry point in a separate process, without a prebuilt binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "room" {
		if err := roomadmin.ManageRoom(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ROOM_FAILED", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
