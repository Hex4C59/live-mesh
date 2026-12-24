package adapters

import (
	"context"
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func TestStreamRelayAdapterSingleStreamBoundaryAC112(t *testing.T) {
	host := "127.0.0.1"
	pubBase := "rtmp" + "://" + host + ":1935/live"
	playBase := "http" + "://" + host + ":8080/live"

	ad := StreamRelay{
		PublishBaseURL: pubBase,
		PlayBaseURL:    playBase,
	}
	if !ad.Valid() {
		t.Fatal("expected valid StreamRelay config")
	}
	if ad.SupportsRTC() {
		t.Fatal("StreamRelay v1 must not claim RTC support")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L1"}
	evPubGrant := <-events
	evPubReady := <-events
	if evPubGrant.Result != room.Granted || evPubGrant.Access != pubBase+"/L1" {
		t.Fatalf("unexpected publish grant event: %+v", evPubGrant)
	}
	if evPubReady.Result != room.Ready || evPubReady.Reference != "streamrelay:L1" {
		t.Fatalf("unexpected publish ready event: %+v", evPubReady)
	}

	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", WatchID: "W1", Generation: 1}
	evWatch := <-events
	if evWatch.Result != room.Granted || evWatch.Access != playBase+"/L1.flv" {
		t.Fatalf("unexpected watch event: %+v", evWatch)
	}

	jobs <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L1", WatchID: "W1"}
	evRev := <-events
	if evRev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied boundary for StreamRelay v1, got %+v", evRev)
	}

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", ApplicationID: "M1"}
	evMic := <-events
	if evMic.Result != room.MicDenied {
		t.Fatalf("expected MicDenied for RTC mic on StreamRelay v1, got %+v", evMic)
	}
}
