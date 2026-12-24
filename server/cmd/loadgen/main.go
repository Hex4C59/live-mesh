package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type loadClient struct {
	wsURL     string
	token     string
	conn      *websocket.Conn
	sessionID string
	roomID    uint64
	joinedRev uint64
	slowDelay time.Duration

	mu          sync.Mutex
	pending     map[string]chan *pb.Envelope
	seq         atomic.Uint64
	bytesRecv   *atomic.Int64
	degraded    *atomic.Int64
	closed      chan struct{}
	closeOnce   sync.Once
}

func dialLoadClient(ctx context.Context, wsURL, token string, slowDelay time.Duration, bytesRecv, degraded *atomic.Int64) (*loadClient, error) {
	c, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(65536)
	lc := &loadClient{
		wsURL:     wsURL,
		token:     token,
		conn:      c,
		slowDelay: slowDelay,
		pending:   make(map[string]chan *pb.Envelope),
		bytesRecv: bytesRecv,
		degraded:  degraded,
		closed:    make(chan struct{}),
	}
	go lc.readLoop()
	return lc, nil
}

func (lc *loadClient) close() {
	lc.closeOnce.Do(func() {
		close(lc.closed)
		_ = lc.conn.Close(websocket.StatusNormalClosure, "")
	})
}

func (lc *loadClient) readLoop() {
	defer lc.close()
	for {
		_, raw, err := lc.conn.Read(context.Background())
		if err != nil {
			return
		}
		if lc.bytesRecv != nil {
			lc.bytesRecv.Add(int64(len(raw)))
		}
		var env pb.Envelope
		if err := proto.Unmarshal(raw, &env); err != nil {
			continue
		}
		if env.GetDegradationChanged() != nil && lc.degraded != nil {
			lc.degraded.Add(1)
		}
		if env.RequestId != "" {
			lc.mu.Lock()
			ch, ok := lc.pending[env.RequestId]
			if ok {
				delete(lc.pending, env.RequestId)
			}
			lc.mu.Unlock()
			if ok {
				ch <- &env
			}
		}
		if lc.slowDelay > 0 {
			select {
			case <-time.After(lc.slowDelay):
			case <-lc.closed:
				return
			}
		}
	}
}

func (lc *loadClient) call(ctx context.Context, prefix string, env *pb.Envelope) (*pb.Envelope, error) {
	reqID := fmt.Sprintf("%s-%d", prefix, lc.seq.Add(1))
	env.Version = 1
	env.RequestId = reqID
	if lc.sessionID != "" && env.SessionId == "" {
		env.SessionId = lc.sessionID
	}
	ch := make(chan *pb.Envelope, 1)
	lc.mu.Lock()
	lc.pending[reqID] = ch
	lc.mu.Unlock()
	raw, err := proto.Marshal(env)
	if err != nil {
		return nil, err
	}
	if err := lc.conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		lc.mu.Lock()
		delete(lc.pending, reqID)
		lc.mu.Unlock()
		return nil, err
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-lc.closed:
		return nil, fmt.Errorf("CONNECTION_CLOSED")
	case <-ctx.Done():
		lc.mu.Lock()
		delete(lc.pending, reqID)
		lc.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (lc *loadClient) connect(ctx context.Context) (string, error) {
	resp, err := lc.call(ctx, "conn", &pb.Envelope{
		Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: lc.token}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	if resp.GetConnected() == nil {
		return "UNEXPECTED_REPLY", nil
	}
	lc.sessionID = resp.SessionId
	return "", nil
}

func (lc *loadClient) joinRoom(ctx context.Context, roomID uint64, nick string) (string, error) {
	lc.roomID = roomID
	resp, err := lc.call(ctx, "join", &pb.Envelope{
		RoomId:  roomID,
		Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{Nickname: nick}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	if j := resp.GetJoined(); j != nil && j.GetRoster() != nil {
		lc.joinedRev = j.GetRoster().GetRevision()
	}
	return "", nil
}

func (lc *loadClient) startLive(ctx context.Context, roomID uint64) (string, error) {
	resp, err := lc.call(ctx, "live", &pb.Envelope{
		RoomId:    roomID,
		CommandId: fmt.Sprintf("a000000000000000000000000000%04d", lc.seq.Load()),
		Payload:   &pb.Envelope_StartLive{StartLive: &pb.StartLive{}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	return "", nil
}

func (lc *loadClient) ping(ctx context.Context) (string, error) {
	resp, err := lc.call(ctx, "ping", &pb.Envelope{
		Payload: &pb.Envelope_Ping{Ping: &pb.Ping{}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	return "", nil
}

func makeEventID(prefix byte, seq uint64) []byte {
	b := make([]byte, 16)
	b[0] = prefix
	n := uint64(time.Now().UnixNano())
	for i := 0; i < 8; i++ {
		b[1+i] = byte(n >> (i * 8))
	}
	for i := 0; i < 7; i++ {
		b[9+i] = byte(seq >> (i * 8))
	}
	return b
}

func (lc *loadClient) sendLike(ctx context.Context, liveID string) (string, error) {
	evID := makeEventID('L', lc.seq.Add(1))
	resp, err := lc.call(ctx, "like", &pb.Envelope{
		RoomId:  lc.roomID,
		Payload: &pb.Envelope_Like{Like: &pb.Like{LiveId: liveID, EventId: evID, JoinedRevision: lc.joinedRev}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	return "", nil
}

func (lc *loadClient) sendChat(ctx context.Context, liveID, text string) (string, error) {
	evID := makeEventID('C', lc.seq.Add(1))
	resp, err := lc.call(ctx, "chat", &pb.Envelope{
		RoomId:  lc.roomID,
		Payload: &pb.Envelope_SendChat{SendChat: &pb.SendChat{LiveId: liveID, EventId: evID, Text: text, JoinedRevision: lc.joinedRev}},
	})
	if err != nil {
		return "", err
	}
	if e := resp.GetError(); e != nil {
		return e.Code, nil
	}
	return "", nil
}

func main() {
	targetsRaw := flag.String("targets", "ws://127.0.0.1:8787/ws", "comma-separated WebSocket target URLs")
	scenario := flag.String("scenario", "step-connect", "scenario: step-connect, interaction-burst, slow-consumer, reconnect-storm, steady-fault")
	conns := flag.Int("connections", 20, "number of simulated viewer connections")
	duration := flag.Duration("duration", 10*time.Second, "steady/burst measurement duration")
	hostToken := flag.String("host-token", os.Getenv("LIVEMESH_TOKEN_A"), "host A credential token")
	viewerPrefix := flag.String("viewer-prefix", "lt-token-V", "prefix for deterministic loadtest viewer tokens (suffix %04d)")
	roomID := flag.Uint64("room", 1001, "target room ID")
	slowRatio := flag.Float64("slow-ratio", 0.1, "fraction of slow consumers in slow-consumer scenario")
	targetRate := flag.Float64("rate", 100, "target interaction ops/sec")
	jsonOut := flag.String("json-out", "", "optional path to write JSON ScenarioReport")
	flag.Parse()

	targets := strings.Split(*targetsRaw, ",")
	for i := range targets {
		targets[i] = strings.TrimSpace(targets[i])
	}

	report := runScenario(targets, *scenario, *conns, *duration, *hostToken, *viewerPrefix, *roomID, *slowRatio, *targetRate)
	EvaluateSLO(&report, DefaultSLOBudget())

	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
	if *jsonOut != "" {
		_ = os.WriteFile(*jsonOut, out, 0o644)
	}
}

func runScenario(targets []string, scenario string, nConns int, dur time.Duration, hostToken, viewerPrefix string, roomID uint64, slowRatio, targetRate float64) ScenarioReport {
	started := time.Now()
	var (
		connLat     LatencyRecorder
		ctrlLat     LatencyRecorder
		interLat    LatencyRecorder
		bytesRecv   atomic.Int64
		degraded    atomic.Int64
		ctrlTotal   atomic.Int64
		ctrlOK      atomic.Int64
		timeouts    atomic.Int64
		interOps    atomic.Int64
		rejMu       sync.Mutex
		rejections  = make(map[string]int64)
		curveMu     sync.Mutex
		curve       []ResourceSample
		peakGoro    int
		peakHeapMiB float64
	)
	recordRej := func(code string) {
		if code == "" {
			return
		}
		rejMu.Lock()
		rejections[code]++
		rejMu.Unlock()
	}

	stopSample := make(chan struct{})
	var sampleWG sync.WaitGroup
	sampleWG.Add(1)
	go func() {
		defer sampleWG.Done()
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			s := sampleSelfResources(time.Since(started))
			curveMu.Lock()
			curve = append(curve, s)
			if s.Goroutines > peakGoro {
				peakGoro = s.Goroutines
			}
			if s.HeapAllocMiB > peakHeapMiB {
				peakHeapMiB = s.HeapAllocMiB
			}
			curveMu.Unlock()
			select {
			case <-stopSample:
				return
			case <-tk.C:
			}
		}
	}()

	// Optional Host A opens L1 for live scenarios.
	var host *loadClient
	if hostToken != "" && (scenario == "interaction-burst" || scenario == "slow-consumer" || scenario == "steady-fault") {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		h, err := dialLoadClient(cctx, targets[0], hostToken, 0, &bytesRecv, &degraded)
		if err == nil {
			_, _ = h.connect(cctx)
			_, _ = h.joinRoom(cctx, roomID, "HostA")
			_, _ = h.startLive(cctx, roomID)
			host = h
			time.Sleep(200 * time.Millisecond)
		}
		cancel()
	}
	if host != nil {
		defer host.close()
	}

	// Connect viewers with modest pacing to respect server upgrade window unless storming.
	clients := make([]*loadClient, 0, nConns)
	var clientsMu sync.Mutex
	var wg sync.WaitGroup
	slowCount := int(float64(nConns) * slowRatio)
	for i := 1; i <= nConns; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			// Pace slightly on initial ramp (20 upgrades/s window) so connect step is smooth.
			if scenario != "reconnect-storm" && idx > 1 {
				time.Sleep(time.Duration(idx-1) * 60 * time.Millisecond)
			}
			tok := fmt.Sprintf("%s%04d", viewerPrefix, idx)
			target := targets[(idx-1)%len(targets)]
			var slow time.Duration
			if scenario == "slow-consumer" && idx <= slowCount {
				slow = 800 * time.Millisecond
			}
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			t0 := time.Now()
			ctrlTotal.Add(1)
			cl, err := dialLoadClient(cctx, target, tok, slow, &bytesRecv, &degraded)
			if err != nil {
				timeouts.Add(1)
				recordRej("DIAL_FAILED")
				return
			}
			code, err := cl.connect(cctx)
			if err != nil {
				timeouts.Add(1)
				cl.close()
				return
			}
			if code != "" {
				recordRej(code)
				cl.close()
				return
			}
			code, err = cl.joinRoom(cctx, roomID, "V"+strconv.Itoa(idx))
			if err != nil {
				timeouts.Add(1)
				cl.close()
				return
			}
			if code != "" {
				recordRej(code)
				cl.close()
				return
			}
			connLat.Record(time.Since(t0))
			ctrlLat.Record(time.Since(t0))
			ctrlOK.Add(1)
			clientsMu.Lock()
			clients = append(clients, cl)
			clientsMu.Unlock()
		}(i)
	}
	wg.Wait()

	var recoveryMs float64
	switch scenario {
	case "interaction-burst", "slow-consumer", "steady-fault":
		endAt := time.Now().Add(dur)
		var runWG sync.WaitGroup
		// Periodic control probe on host or first client.
		runWG.Add(1)
		go func() {
			defer runWG.Done()
			probe := host
			if probe == nil && len(clients) > 0 {
				probe = clients[0]
			}
			if probe == nil {
				return
			}
			tk := time.NewTicker(250 * time.Millisecond)
			defer tk.Stop()
			for time.Now().Before(endAt) {
				<-tk.C
				pctx, pcancel := context.WithTimeout(context.Background(), 2*time.Second)
				t0 := time.Now()
				ctrlTotal.Add(1)
				code, err := probe.ping(pctx)
				pcancel()
				if err != nil {
					timeouts.Add(1)
				} else if code != "" {
					recordRej(code)
				} else {
					ctrlLat.Record(time.Since(t0))
					ctrlOK.Add(1)
				}
			}
		}()
		// Interaction burst workers across connected viewers.
		if len(clients) > 0 && targetRate > 0 {
			interval := time.Duration(float64(time.Second) / targetRate * float64(len(clients)))
			if interval < 20*time.Millisecond {
				interval = 20 * time.Millisecond
			}
			for idx, cl := range clients {
				runWG.Add(1)
				go func(i int, c *loadClient) {
					defer runWG.Done()
					tk := time.NewTicker(interval)
					defer tk.Stop()
					for time.Now().Before(endAt) {
						<-tk.C
						ictx, icancel := context.WithTimeout(context.Background(), 2*time.Second)
						t0 := time.Now()
						var code string
						var err error
						if i%3 == 0 {
							code, err = c.sendChat(ictx, "L1", "loadtest-msg")
						} else {
							code, err = c.sendLike(ictx, "L1")
						}
						icancel()
						interOps.Add(1)
						if err != nil {
							timeouts.Add(1)
						} else if code != "" {
							recordRej(code)
						} else {
							interLat.Record(time.Since(t0))
						}
					}
				}(idx, cl)
			}
		}
		runWG.Wait()

	case "reconnect-storm":
		for _, cl := range clients {
			cl.close()
		}
		stormStart := time.Now()
		var rwg sync.WaitGroup
		for i := 1; i <= nConns; i++ {
			rwg.Add(1)
			go func(idx int) {
				defer rwg.Done()
				tok := fmt.Sprintf("%s%04d", viewerPrefix, idx)
				target := targets[(idx-1)%len(targets)]
				cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				t0 := time.Now()
				ctrlTotal.Add(1)
				cl, err := dialLoadClient(cctx, target, tok, 0, &bytesRecv, &degraded)
				if err != nil {
					recordRej("STORM_RATE_LIMITED")
					return
				}
				defer cl.close()
				code, err := cl.connect(cctx)
				if err != nil || code != "" {
					recordRej(code)
					return
				}
				code, err = cl.joinRoom(cctx, roomID, "V"+strconv.Itoa(idx))
				if err != nil || code != "" {
					recordRej(code)
					return
				}
				ctrlLat.Record(time.Since(t0))
				ctrlOK.Add(1)
			}(i)
		}
		rwg.Wait()
		recoveryMs = round2(float64(time.Since(stormStart).Microseconds()) / 1000.0)
	}

	for _, cl := range clients {
		cl.close()
	}
	close(stopSample)
	sampleWG.Wait()

	elapsedSec := time.Since(started).Seconds()
	if elapsedSec <= 0 {
		elapsedSec = 0.001
	}
	totalBytes := bytesRecv.Load()
	return ScenarioReport{
		Scenario:              scenario,
		Targets:               targets,
		Connections:           len(clients),
		DurationSec:           round2(elapsedSec),
		TargetOpsPerSec:       targetRate,
		ActualOpsPerSec:       round2(float64(interOps.Load()) / elapsedSec),
		ControlTotal:          ctrlTotal.Load(),
		ControlSuccess:        ctrlOK.Load(),
		ConnectLatency:        connLat.Summary(),
		ControlLatency:        ctrlLat.Summary(),
		InteractionLatency:    interLat.Summary(),
		Timeouts:              timeouts.Load(),
		Rejections:            rejections,
		DegradationEvents:     degraded.Load(),
		TotalBytesReceived:    totalBytes,
		EgressBandwidthKBps:   round2(float64(totalBytes) / 1024.0 / elapsedSec),
		RecoveryMs:            recoveryMs,
		LoadgenPeakGoroutines: peakGoro,
		LoadgenPeakHeapMiB:    peakHeapMiB,
		ResourceCurve:         curve,
	}
}
