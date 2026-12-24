//go:build sessiontest

package gateway

import (
	"context"
	"log/slog"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// NewRecoveryFixture drives only business deadlines. It is not a runtime flag.
func NewRecoveryFixture(now func() time.Time, tokens Credentials, log *slog.Logger) (*Server, error) {
	profile := room.Profile{ID: 1001, Owner: "A", Title: "晚间直播", Version: 1}
	return newServer(profile, func(context.Context, uint64) (room.Profile, string) { return profile, "" }, tokens, log, adapters.Mock{Mode: adapters.Normal, RTC: adapters.Normal, Address: "path"}, nil, controlstore.NewMemory(profile.ID), controlstore.RecoverySnapshot{Room: controlstore.RoomState{RoomID: profile.ID}}, now)
}
