package room

import (
	"context"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

type manualMedia struct {
	jobs   chan MediaJob
	events chan MediaEvent
}

func (m *manualMedia) SupportsRTC() bool { return false }
func (m *manualMedia) Run(ctx context.Context, jobs <-chan MediaJob, events chan<- MediaEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-jobs:
			select {
			case m.jobs <- j:
			case <-ctx.Done():
				return
			}
		case ev := <-m.events:
			select {
			case events <- ev:
			case <-ctx.Done():
				return
			}
		}
	}
}

func TestActorFenceStopsCommandsAndDropsLateMediaCallbackAC77AC85(t *testing.T) {
	profile := Profile{ID: 1001, Title: "晚间直播", Owner: "A", Version: 1}
	media := &manualMedia{jobs: make(chan MediaJob, 4), events: make(chan MediaEvent, 4)}
	hub := interaction.New(profile.ID, nil)
	store := controlstore.NewMemory(profile.ID)
	actor := NewWithStore(profile, media, hub, time.Now, store, controlstore.RoomState{RoomID: profile.ID})
	actor.SetOwnerEpoch(1)
	defer actor.Close()

	updates := make(chan Update, 16)
	host := &Peer{User: "A", Notify: func(u Update) { updates <- u }}

	joined := actor.Apply(host, Command{Action: Join, RoomID: 1001, RequestID: "j1", Nickname: "A"}, nil)
	if joined.Code != "JOINED" || joined.Roster == nil {
		t.Fatalf("join failed: %+v", joined)
	}

	// Start L1 -> PREPARING, publish job dispatched to manualMedia.
	started := actor.Apply(host, Command{
		Action: Start, RoomID: 1001, RequestID: "s1",
		CommandID: "11111111111111111111111111111111",
	}, nil)
	if started.Operation == nil {
		t.Fatalf("start failed: %+v", started)
	}
	var job MediaJob
	select {
	case job = <-media.jobs:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for publish job")
	}

	// Fence the actor (simulating lease loss on I1).
	actor.Fence()
	if !actor.Fenced() || actor.OwnerEpoch() != 1 {
		t.Fatalf("expected fenced=true epoch=1, got fenced=%v epoch=%d", actor.Fenced(), actor.OwnerEpoch())
	}

	// Subsequent commands, chat, likes, and rank queries are rejected immediately.
	if res := actor.Apply(host, Command{Action: Stop, RoomID: 1001, RequestID: "stop-1", LiveID: job.LiveID, CommandID: "22222222222222222222222222222222"}, nil); res.Code != "CONTROL_UNAVAILABLE" {
		t.Fatalf("fenced Stop expected CONTROL_UNAVAILABLE, got %+v", res)
	}
	if code := actor.SendChat(host, 1001, &pb.SendChat{LiveId: job.LiveID, JoinedRevision: 1, EventId: []byte("0123456789abcdef"), Text: "hi"}); code != "ROOM_UNAVAILABLE" {
		t.Fatalf("fenced SendChat expected ROOM_UNAVAILABLE, got %q", code)
	}
	if code := actor.SendLike(host, 1001, &pb.Like{LiveId: job.LiveID, JoinedRevision: 1, EventId: []byte("fedcba9876543210")}); code != "ROOM_UNAVAILABLE" {
		t.Fatalf("fenced SendLike expected ROOM_UNAVAILABLE, got %q", code)
	}

	// Inject late media ready callback from old epoch -> must be ignored without mutating store.
	media.events <- MediaEvent{
		Job:       job,
		Result:    Ready,
		Reference: "ref-old-epoch",
	}
	time.Sleep(80 * time.Millisecond)

	liveRec, err := store.GetLive(t.Context(), 1001, job.LiveID)
	if err != nil || liveRec == nil || liveRec.Phase != controlstore.PhasePreparing {
		t.Fatalf("late media callback mutated fenced actor live state: %+v err=%v", liveRec, err)
	}
}
