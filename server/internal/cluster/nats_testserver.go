package cluster

import (
	"fmt"
	"time"

	"github.com/nats-io/nats-server/v2/server"
)

// StartEmbeddedNATS launches an isolated loopback NATS server on an ephemeral
// port for automated multi-instance tests without requiring external NATS setup.
func StartEmbeddedNATS() (*server.Server, string, error) {
	return startEmbeddedNATS(false)
}

// StartInProcessNATS launches an embedded NATS server with DontListen=true for
// fast offline unit tests using DialInProcess.
func StartInProcessNATS() (*server.Server, error) {
	ns, _, err := startEmbeddedNATS(true)
	return ns, err
}

func startEmbeddedNATS(dontListen bool) (*server.Server, string, error) {
	opts := &server.Options{
		Host:       "127.0.0.1",
		Port:       -1,
		DontListen: dontListen,
		NoLog:      true,
		NoSigs:     true,
	}
	ns, err := server.NewServer(opts)
	if err != nil {
		return nil, "", fmt.Errorf("create embedded nats: %w", err)
	}
	go ns.Start()
	if !ns.ReadyForConnections(5 * time.Second) {
		ns.Shutdown()
		return nil, "", fmt.Errorf("embedded nats not ready within 5s")
	}
	return ns, ns.ClientURL(), nil
}
