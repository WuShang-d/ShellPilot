// Package daemon runs the ShellPilot core: a Unix-socket server that answers
// prediction requests from shell adapters.
//
// The server is deliberately boring. It accepts a connection, reads one JSON
// request line, produces one JSON response line, closes, and moves on. All
// interesting policy (rules, model calls, timeouts) lives in the predict engine;
// all shell-specific behavior lives in the adapter.
package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/feedback"
	"github.com/WuShang-d/ShellPilot/internal/predict"
	"github.com/WuShang-d/ShellPilot/internal/protocol"
)

// Server is the long-running core process.
type Server struct {
	Engine   *predict.Engine
	Feedback *feedback.Store // nil when local feedback is disabled
	Log      *log.Logger
	// RequestTimeout bounds how long a single connection may take end to end.
	// It is a backstop; the engine has its own, shorter model deadline.
	RequestTimeout time.Duration
}

const (
	maxRequestLine = 1 << 20 // 1 MiB is far more than any request needs
	defaultTimeout = 15 * time.Second
)

// ListenUnix binds the socket at path, replacing a stale socket file if no
// server is actually listening there. It refuses to replace a live server's
// socket.
func ListenUnix(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		// Socket file exists. Probe it: if something answers, another daemon is
		// running and we must not steal its socket.
		if c, derr := net.DialTimeout("unix", path, 300*time.Millisecond); derr == nil {
			c.Close()
			return nil, fmt.Errorf("another shellpilotd is already listening on %s", path)
		}
		if rerr := os.Remove(path); rerr != nil {
			return nil, fmt.Errorf("remove stale socket %s: %w", path, rerr)
		}
	}
	return net.Listen("unix", path)
}

// Serve accepts connections until ctx is canceled, then closes the listener.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if s.Log == nil {
		s.Log = log.New(io.Discard, "", 0)
	}
	if s.RequestTimeout == 0 {
		s.RequestTimeout = defaultTimeout
	}

	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	var wg sync.WaitGroup
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				wg.Wait()
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(conn)
		}()
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), s.RequestTimeout)
	defer cancel()

	_ = conn.SetDeadline(time.Now().Add(s.RequestTimeout))

	line, err := readLine(conn)
	if err != nil {
		s.Log.Printf("read: %v", err)
		return
	}

	var req protocol.Request
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeError(conn, "", fmt.Errorf("bad request: %w", err))
		return
	}

	switch req.Kind {
	case protocol.KindPing:
		s.writeJSON(conn, protocol.Response{ID: req.ID, Kind: protocol.KindPing})
	case protocol.KindPredict:
		if s.Feedback != nil {
			if err := s.Feedback.Resolve(req.SessionID, req.PreviousSuggestionID, req.PreviousOutcome); err != nil {
				s.Log.Printf("feedback resolve: %v", err)
			}
		}

		// The adapter cancels a prediction by closing the connection (it does
		// this whenever the typed line changes). Watching for EOF here lets us
		// cancel the upstream model call too, so a discarded prediction is not
		// paid for. Clients never send more data after the request, so a read
		// that returns means they hung up.
		predictCtx, cancelPredict := context.WithCancel(ctx)
		go func() {
			var b [1]byte
			if _, err := conn.Read(b[:]); err != nil {
				cancelPredict()
			}
		}()

		started := time.Now()
		resp := s.Engine.Suggest(predictCtx, req)
		latency := time.Since(started)
		cancelPredict()
		resp.ID = req.ID
		resp.Kind = protocol.KindPredict
		// Register before writing so an immediate next request cannot race its
		// accepted/ignored outcome ahead of this candidate. Counts remain unchanged
		// until the adapter explicitly resolves it.
		if s.Feedback != nil && resp.Suggestion != "" {
			s.Feedback.RecordCandidate(req.SessionID, req.ID, req.Sequence, resp.Source, latency)
		}
		if err := s.writeJSON(conn, resp); err != nil && s.Feedback != nil {
			s.Feedback.DiscardCandidate(req.SessionID, req.ID, req.Sequence)
		}
	case protocol.KindStats:
		stats := protocol.FeedbackStats{Enabled: s.Feedback != nil}
		if s.Feedback != nil {
			snapshot, latency, unresolved := s.Feedback.Snapshot()
			stats.Shown = snapshot.Shown
			stats.Accepted = snapshot.Accepted
			stats.Ignored = snapshot.Ignored
			stats.Unresolved = unresolved
			stats.RuleShown = snapshot.RuleShown
			stats.LLMShown = snapshot.LLMShown
			stats.LatencySamples = latency.Samples
			stats.MedianLatencyMS = latency.BoundMS
			stats.MedianLatencyOverflow = latency.Overflow
		}
		s.writeJSON(conn, protocol.Response{ID: req.ID, Kind: protocol.KindStats, Stats: &stats})
	default:
		s.writeError(conn, req.ID, fmt.Errorf("unknown kind %q", req.Kind))
	}
}

func readLine(r io.Reader) ([]byte, error) {
	br := bufio.NewReaderSize(io.LimitReader(r, maxRequestLine), 4096)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	return line, nil
}

func (s *Server) writeJSON(w io.Writer, resp protocol.Response) error {
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		s.Log.Printf("write: %v", err)
		return err
	}
	return nil
}

func (s *Server) writeError(w io.Writer, id string, err error) {
	s.Log.Printf("request error: %v", err)
	s.writeJSON(w, protocol.Response{ID: id, Error: err.Error()})
}
