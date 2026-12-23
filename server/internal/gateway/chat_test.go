package gateway

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func chatRequest(id string, join uint64, n byte, text string) *pb.Envelope {
	event := make([]byte, 16)
	event[0] = n
	return &pb.Envelope{Version: 1, SessionId: id, RoomId: 1001, RequestId: "chat-" + string('0'+n), Payload: &pb.Envelope_SendChat{SendChat: &pb.SendChat{JoinedRevision: join, LiveId: "L1", Text: text, EventId: event}}}
}

func TestChatSessionAC03AC04AC05(t *testing.T) {
	_, url := serve(t)
	reject(t, dial(t, url), chatRequest("", 1, 1, "a"), "UNAUTHENTICATED")
	c := dial(t, url)
	exchange(t, c, login("bravo"))
	reject(t, c, chatRequest("other", 1, 1, "a"), "INVALID_SESSION")
	a := dial(t, url)
	id := exchange(t, a, login("alpha")).SessionId
	r := chatRequest(id, 1, 1, "a")
	check := func(want string) {
		t.Helper()
		if got := roomRequest(t, a, r).GetError().GetCode(); got != want {
			t.Fatalf("want %s got %q", want, got)
		}
	}
	r.RoomId = 1002
	check("ROOM_NOT_FOUND")
	r.RoomId = 1001
	check("NOT_IN_ROOM")
	roomRequest(t, a, join(id, "host"))
	check("LIVE_NOT_ACTIVE")
	r.GetSendChat().JoinedRevision = 2
	check("STALE_MEMBERSHIP")
	checkPong(t, a, id)
	r.RoomId = 0
	data, _ := proto.Marshal(r)
	if err := a.Write(t.Context(), websocket.MessageBinary, data); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, a)
}
func TestChatDeliveryAC01AC04AC06AC08AC21AC23AC24AC25(t *testing.T) {
	exerciseDelivery(t, false)
}

func TestChatBudgetAC05AC06(t *testing.T) { exerciseBudget(t, false, 4096) }

func exerciseBudget(t *testing.T, likes bool, limit int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		batch := func(n uint64, size int) *pb.Envelope {
			b := &pb.InteractionBatch{LiveId: "L1", JoinedRevision: 1, BatchId: n}
			if likes {
				b.Likes = &pb.LikeDelta{Delta: 1, Total: n}
			} else {
				b.Chats = []*pb.ChatMessage{{Text: "hello"}}
			}
			m := &pb.Envelope{Version: 1, RequestId: "batch", Payload: &pb.Envelope_InteractionBatch{InteractionBatch: b}}
			m.SessionId = strings.Repeat("s", size-proto.Size(m)-3)
			if proto.Size(m) != size {
				t.Fatalf("fixture size %d", proto.Size(m))
			}
			return m
		}
		for _, tc := range []struct {
			age   int
			extra int
			want  int
		}{{499, 0, 2}, {500, 0, 1}, {0, 1, 1}} {
			o := newOutbox(cancel, slog.Default())
			o.push(batch(1, limit/2), nil)
			time.Sleep(time.Duration(tc.age) * time.Millisecond)
			o.push(batch(2, limit/2+tc.extra), nil)
			o.enqueue(&pb.Envelope{RequestId: "control"}, nil, nil)
			if first, _ := o.next(); first.message.GetRequestId() != "control" {
				t.Fatal("control delayed")
			}
			for i := 1; i <= tc.want; i++ {
				if item, ok := o.next(); !ok || item.message.GetInteractionBatch().GetBatchId() != uint64(i) {
					t.Fatal("lost valid backlog")
				}
			}
			if _, ok := o.next(); ok {
				t.Errorf("accepted over budget: %+v", tc)
			}
			o.push(batch(3, limit), nil)
			if _, ok := o.next(); !ok || ctx.Err() != nil {
				t.Fatal("capacity not released")
			}
		}
		o := newOutbox(cancel, slog.Default())
		old := make(chan struct{})
		o.push(batch(1, limit), old)
		close(old)
		o.push(batch(2, limit), nil)
		if d, ok := o.next(); !ok || d.message.GetInteractionBatch().GetBatchId() != 2 {
			t.Error("old subscription consumed the new budget")
		}
	})
}

func exerciseDelivery(t *testing.T, likes bool) {
	for _, mode := range []string{"resume", "timeout", "stop", "end", "idle"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				s, err := New(testProfile(), unexpectedQuery, Credentials{"A": "alpha", "B": "bravo", "C": "charlie"}, slog.New(slog.NewTextHandler(&logs, nil)), adapters.Mock{Mode: adapters.Normal, RTC: adapters.Normal, Address: "path"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				a, b, c := virtualLogin(ctx, s, "alpha", false), virtualLogin(ctx, s, "bravo", false), virtualLogin(ctx, s, "charlie", false)
				closed := false
				defer func() {
					cancel()
					<-a.done
					<-b.done
					if !closed {
						<-c.done
					}
					if s.lobby.Close() != 0 || s.connections != 0 || len(s.active) != 0 {
						t.Fatal("leaked connection")
					}
					if mode == "resume" {
						kind := "chat"
						if likes {
							kind = "like"
						}
						for line := range strings.Lines(logs.String()) {
							if strings.Contains(line, "connection=3 queue="+kind+" ") && strings.Contains(line, "peak_count=2 ") && strings.Contains(line, "drop_count=1 ") && strings.Contains(line, "remaining=0") {
								return
							}
						}
						t.Error("missing recipient peak, drop reason or final balance")
					}
				}()
				a.exchange(join(a.sid, "A"))
				a.exchange(start(a.sid))
				for range 3 {
					<-a.output
				}
				for _, v := range []*virtualSocket{b, c} {
					j := v.exchange(join(v.sid, "viewer")).GetJoined()
					if j == nil || j.LikeTotal == nil || *j.LikeTotal != 0 {
						t.Fatal("missing live initial value")
					}
					<-a.output
					<-v.output
					if (<-v.output).GetWatchChanged().GetAccess() == "" {
						t.Fatal("watch")
					}
				}
				<-b.output
				synctest.Wait()
				gate := make(chan struct{})
				if mode != "idle" {
					c.holdBatch = gate
				}
				begin := time.Now()
				if mode == "idle" {
					time.Sleep(14 * time.Second)
					a.exchange(ping(a.sid))
					b.exchange(ping(b.sid))
				}
				if likes {
					driveLikes(t, mode, a, b, c)
				} else {
					driveChat(t, mode, a, b, c)
				}
				if a.exchange(ping(a.sid)).GetPong() == nil || b.exchange(ping(b.sid)).GetPong() == nil {
					t.Fatal("blocked health")
				}
				switch mode {
				case "resume":
					c.input <- ping(c.sid)
					synctest.Wait()
					close(gate)
					synctest.Wait()
					if len(c.output) != 4 || (<-c.output).GetInteractionBatch().GetBatchId() != 1 || (<-c.output).GetPong() == nil || (<-c.output).GetInteractionBatch().GetBatchId() != 2 || (<-c.output).GetInteractionBatch().GetBatchId() != 3 {
						t.Fatal("priority or drop policy")
					}
					if likes {
						if a.exchange(chatRequest(a.sid, 1, 1, "mixed")).GetInteractionAck() == nil {
							t.Fatal("chat")
						}
						if c.exchange(likeRequest(c.sid, 3, 3)).GetInteractionAck() == nil {
							t.Fatal("resume")
						}
						time.Sleep(100 * time.Millisecond)
						synctest.Wait()
						for _, v := range []*virtualSocket{a, b, c} {
							if (<-v.output).GetInteractionBatch().GetChats() == nil {
								t.Fatal("chat dropped")
							}
							checkLikes(t, v, 5, 1, 13)
						}
					}
				case "timeout", "idle":
					want, limit := "WRITE_FAILED", writeWait+50*time.Millisecond
					if likes {
						limit = writeWait + 100*time.Millisecond
						if mode == "timeout" {
							// The writer is stuck on a batch. Its pending private reply cannot reach C.
							c.input <- likeRequest(c.sid, 3, 3)
							synctest.Wait()
						}
					}
					if mode == "idle" {
						want, limit = "HEARTBEAT_TIMEOUT", idle
					}
					got := <-c.done
					closed = true
					if got != want || time.Since(begin) != limit {
						t.Fatal(got, time.Since(begin))
					}
				case "stop":
					a.exchange(chatRequest(a.sid, 1, 6, "pending"))
					if likes {
						c.input <- likeRequest(c.sid, 3, 3)
						synctest.Wait()
					}
					since := time.Now()
					cancel()
					<-c.done
					closed = true
					if time.Since(since) >= 5*time.Second {
						t.Fatal("shutdown")
					}
				case "end":
					// C's first batch is still blocked.
					req := start(b.sid)
					req.RequestId = "apply"
					req.CommandId = testCmdID("chat-apply")
					req.Payload = &pb.Envelope_ApplyMic{ApplyMic: &pb.ApplyMic{LiveId: "L1"}}
					if b.exchange(req).GetMicStatus().GetApplicationId() != "Q1" || (<-a.output).GetMicRequested() == nil {
						t.Fatal("apply")
					}
					yes := start(a.sid)
					yes.RequestId = "yes"
					yes.CommandId = testCmdID("chat-yes")
					yes.Payload = &pb.Envelope_DecideMic{DecideMic: &pb.DecideMic{ApplicationId: "Q1", LiveId: "L1", Decision: pb.MicDecision_MIC_APPROVE}}
					if a.exchange(yes).GetMicStatus().GetState() != pb.MicState_MIC_RESERVED {
						t.Fatal("approval")
					}
					for _, v := range []*virtualSocket{a, b} {
						for e := range v.output {
							if m := e.GetMicChanged(); m != nil {
								if m.UserId != "B" {
									t.Fatal(m)
								}
								break
							}
						}
					}
					remove := start(a.sid)
					remove.RequestId = "remove"
					remove.CommandId = testCmdID("chat-remove")
					remove.Payload = &pb.Envelope_LeaveMic{LeaveMic: &pb.LeaveMic{LiveId: "L1", ApplicationId: "Q1"}}
					a.input <- remove
					if (<-a.output).GetMicChanged().GetRevision() != 3 || (<-a.output).GetMicStatus().GetReason() != "REMOVED" {
						t.Fatal("seat not released")
					}
					synctest.Wait()
					for len(b.output) > 0 {
						<-b.output
					}
					if likes {
						c.input <- likeRequest(c.sid, 3, 3)
						synctest.Wait()
					}
					if a.exchange(stopLive(a.sid)).GetOperationStatus().GetOperationId() != "S1" {
						t.Fatal("stop blocked")
					}
					synctest.Wait()
					close(gate)
					synctest.Wait()
					if (<-c.output).GetInteractionBatch().GetBatchId() != 1 {
						t.Fatal("in flight")
					}
					for {
						synctest.Wait()
						if len(c.output) == 0 {
							break
						}
						if (<-c.output).GetInteractionBatch() != nil {
							t.Fatal("late batch")
						}
					}
					if (<-a.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED || (<-b.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED {
						t.Fatal("end event")
					}
					again := start(a.sid)
					again.RequestId = "again"
					again.CommandId = testCmdID("chat-again")
					if a.exchange(again).GetOperationStatus().GetLiveId() != "L2" {
						t.Fatal("reopen")
					}
				}
				synctest.Wait()
				trace := logs.String()
				for _, hidden := range []string{a.sid, b.sid, c.sid, "alpha", "bravo", "charlie", "private-test-message", "mock://"} {
					if strings.Contains(trace, hidden) {
						t.Fatal("privacy")
					}
				}
				if likes {
					checkLikeTrace(t, trace, mode)
					return
				}
				for _, key := range []string{"CHAT_ACCEPTED", "CHAT_DUPLICATE", "CHAT_EVENT_CONFLICT", "CHAT_RATE_LIMITED", "batch_id=1"} {
					if !strings.Contains(trace, key) {
						t.Fatal("missing", key)
					}
				}
				for _, result := range []string{"CHAT_DUPLICATE", "CHAT_EVENT_CONFLICT", "CHAT_RATE_LIMITED", "INVALID_CHAT_TEXT"} {
					matched := false
					for line := range strings.Lines(trace) {
						if strings.Contains(line, "result="+result+" ") && strings.Contains(line, "live_id=L1") {
							matched = true
						}
					}
					if !matched {
						t.Errorf("missing live context for %s", result)
					}
				}
				if mode == "end" && !strings.Contains(trace, "chat_expired=2") {
					t.Error("missing stale batches")
				}
				if mode == "resume" && !strings.Contains(trace, "chat_dropped=1") {
					t.Fatal("missing drop count")
				}
			})
		})
	}
}

func TestChatFragmentAC05(t *testing.T) {
	testInteractionFrames(t, func(id string) *pb.Envelope { return chatRequest(id, 1, 1, "abc") }, "utf8")
}

func TestLikeFragmentAC06(t *testing.T) {
	testInteractionFrames(t, func(id string) *pb.Envelope { return likeRequest(id, 1, 1) }, "damaged", "room", "event", "live", "join")
}

func testInteractionFrames(t *testing.T, makeRequest func(string) *pb.Envelope, extra ...string) {
	for _, mode := range append([]string{"limit", "large", "version", "missing", "direction"}, extra...) {
		t.Run(mode, func(t *testing.T) {
			_, url := serve(t)
			c := dial(t, url)
			defer c.CloseNow()
			id := exchange(t, c, login("alpha")).SessionId
			r := makeRequest(id)
			switch mode {
			case "room":
				r.RoomId = 0
			case "heat-room":
				r.RoomId = 1001
			case "rank-live":
				r.GetGetRoomRank().LiveId = ""
			case "rank-join":
				r.GetGetRoomRank().JoinedRevision = 0
			case "event":
				r.GetLike().EventId = make([]byte, 15)
			case "live":
				r.GetLike().LiveId = ""
			case "join":
				r.GetLike().JoinedRevision = 0
			case "version":
				r.Version = 2
			case "missing":
				r.RequestId = ""
			case "direction":
				r.Payload = &pb.Envelope_InteractionAck{InteractionAck: &pb.InteractionAck{}}
			}
			data, err := proto.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "damaged" {
				data = data[:len(data)-1]
			}
			if mode == "utf8" {
				data[len(data)-1] = 255
			}
			if mode == "limit" || mode == "large" {
				n := 65536
				if mode == "large" {
					n++
				}
				data = protowire.AppendBytes(protowire.AppendTag(data, 100, protowire.BytesType), make([]byte, n-len(data)-5))
				if len(data) != n {
					t.Fatal("wire size")
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			w, err := c.Writer(ctx, websocket.MessageBinary)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range [][]byte{data[:3], data[3:]} {
				if _, err = w.Write(part); err != nil {
					t.Fatal(err)
				}
			}
			if err = w.Close(); err != nil && mode != "large" {
				t.Fatal(err)
			}
			if mode == "limit" {
				want := "NOT_IN_ROOM"
				if r.GetGetHotRooms() != nil {
					want = "RANK_UNAVAILABLE"
				}
				if got := roomRead(t, c); got.RequestId != r.RequestId || got.GetError().GetCode() != want {
					t.Fatal(got)
				}
				checkPong(t, c, id)
			} else {
				requireClosed(t, c)
			}
		})
	}
}

func driveChat(t *testing.T, mode string, a, b, c *virtualSocket) {
	if b.exchange(chatRequest(b.sid, 2, 1, "\n")).GetError().GetCode() != "INVALID_CHAT_TEXT" {
		t.Fatal("invalid text")
	}
	msg := chatRequest(b.sid, 2, 1, "private-test-message")
	msg.GetSendChat().ProtoReflect().SetUnknown([]byte{0x52, 1, 'A'})
	ack := b.exchange(msg).GetInteractionAck()
	if ack == nil || ack.Duplicate || ack.JoinedRevision != 2 || !bytes.Equal(ack.EventId, msg.GetSendChat().EventId) {
		t.Fatal(ack)
	}
	msg.RequestId = "chat-2"
	if !b.exchange(msg).GetInteractionAck().GetDuplicate() {
		t.Fatal("replay")
	}
	msg.GetSendChat().Text = "changed"
	if b.exchange(msg).GetError().GetCode() != "CHAT_EVENT_CONFLICT" {
		t.Fatal("conflict")
	}
	for k := 1; k <= 4; k++ {
		if k > 1 {
			v, j := b, uint64(2)
			if k == 4 {
				v, j = a, 1
			}
			if v.exchange(chatRequest(v.sid, j, byte(k), "test")).GetInteractionAck() == nil {
				t.Fatal("ack")
			}
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		for _, v := range []*virtualSocket{a, b} {
			if len(v.output) != 1 {
				t.Fatalf("healthy client expected batch %d, got %d", k, len(v.output))
			}
			e := <-v.output
			batch := e.GetInteractionBatch()
			if batch.GetBatchId() != uint64(k) || len(batch.Chats) != 1 || e.SessionId != v.sid || e.RoomId != 1001 || batch.LiveId != "L1" || (k == 1 && (batch.Chats[0].UserId != "B" || batch.Chats[0].Text != "private-test-message" || len(batch.Chats[0].ProtoReflect().GetUnknown()) != 0)) {
				t.Fatal(e)
			}
		}
		if mode == "idle" {
			<-c.output
		}
	}
	if b.exchange(chatRequest(b.sid, 2, 5, "test")).GetError().GetCode() != "CHAT_RATE_LIMITED" {
		t.Fatal("rate")
	}
}
