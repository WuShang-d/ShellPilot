package daemon

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/predict"
	"github.com/WuShang-d/ShellPilot/internal/protocol"
)

func startTestServer(t *testing.T) (string, func()) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := ListenUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := &Server{Engine: &predict.Engine{}}
	done := make(chan struct{})
	go func() { srv.Serve(ctx, ln); close(done) }()
	return sock, func() { cancel(); <-done }
}

func send(t *testing.T, sock string, req protocol.Request) protocol.Response {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var resp protocol.Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestPing(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()
	resp := send(t, sock, protocol.Request{ID: "1", Kind: protocol.KindPing})
	if resp.Kind != protocol.KindPing || resp.ID != "1" {
		t.Fatalf("bad ping response: %+v", resp)
	}
}

func TestPredictRule(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()
	resp := send(t, sock, protocol.Request{ID: "2", Kind: protocol.KindPredict, Buffer: "git"})
	if resp.Suggestion != " status" || resp.Source != protocol.SourceRule {
		t.Fatalf("bad predict response: %+v", resp)
	}
}

func TestUnknownKindReportsError(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()
	resp := send(t, sock, protocol.Request{ID: "3", Kind: "bogus"})
	if resp.Error == "" {
		t.Fatalf("want error for unknown kind, got %+v", resp)
	}
}

func TestListenUnixRefusesLiveServer(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()
	if _, err := ListenUnix(sock); err == nil {
		t.Fatal("second ListenUnix on a live socket should fail")
	}
}
