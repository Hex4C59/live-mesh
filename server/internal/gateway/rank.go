package gateway

import (
	"context"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
)

func rankEntry(v ranking.Entry) *pb.RankEntry {
	return &pb.RankEntry{UserId: v.User, Position: v.Position, Score: v.Score}
}

// Reads are private to the current membership. A later join can start a
// new read immediately even if an old cancellation is still unwinding.
func (s *Server) readRank(parent context.Context, x *session, req *pb.Envelope, a *interaction.Access) {
	defer x.reads.Done()
	defer x.rank.CompareAndSwap(a, nil)
	ctx, cancel := context.WithTimeout(parent, time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-a.Invalid:
			cancel()
		case <-ctx.Done():
		}
	}()
	defer func() { cancel(); <-done }()
	m := req.GetGetRoomRank()
	snap, err := a.Board.Read(ctx, x.user, int(m.Limit))
	select {
	case <-parent.Done():
		return
	case <-a.Invalid:
		return
	default:
	}
	out := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	code := "RANK_UNAVAILABLE"
	if err != nil || ctx.Err() != nil {
		out.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
	} else {
		code = "RANK_SNAPSHOT"
		r := &pb.RankSnapshot{LiveId: m.LiveId, JoinedRevision: m.JoinedRevision, Limit: m.Limit, Version: snap.Version, AsOfMs: snap.AsOf, LagMs: uint64(max(0, time.Now().UnixMilli()-snap.AsOf))}
		for _, entry := range snap.Top {
			r.Entries = append(r.Entries, rankEntry(entry))
		}
		if snap.Self != nil {
			r.Self = rankEntry(*snap.Self)
		}
		out.SessionId = x.id
		out.RoomId = req.RoomId
		out.Payload = &pb.Envelope_RankSnapshot{RankSnapshot: r}
	}
	x.rank.CompareAndSwap(a, nil)
	x.out.enqueue(out, nil, a.Invalid)
	s.event(x, 0, req.RequestId, code, "room_id", req.RoomId, "live_id", m.LiveId)
}

// Heat is tied to the authenticated session, not a room membership.
func (s *Server) readHeat(parent context.Context, x *session, req *pb.Envelope) {
	defer x.reads.Done()
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	k := req.GetGetHotRooms().Limit
	v, err := s.ranks.Hot(ctx, int(k))
	if parent.Err() != nil {
		x.heatPending.Store(false)
		return
	}
	out := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	code := "RANK_UNAVAILABLE"
	if err != nil || ctx.Err() != nil {
		out.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
	} else {
		code = "HEAT_SNAPSHOT"
		snap := &pb.HeatSnapshot{Limit: k, WindowStartMs: v.Start, WindowEndMs: v.Start + time.Minute.Milliseconds(), AsOfMs: v.AsOf}
		for i, row := range v.Top {
			snap.Entries = append(snap.Entries, &pb.HeatEntry{Position: uint32(i + 1), RoomId: row.Room, LiveId: row.Live, Score: row.Score})
		}
		out.SessionId = x.id
		out.Payload = &pb.Envelope_HeatSnapshot{HeatSnapshot: snap}
	}
	x.heatPending.Store(false)
	x.out.enqueue(out, nil, nil)
	s.event(x, 0, req.RequestId, code)
}
