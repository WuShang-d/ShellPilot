// Package feedback keeps opt-in, local-only aggregate suggestion metrics.
// It never stores command text, cwd, prompts, model output, or user identity.
package feedback

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/protocol"
)

var latencyBoundsMS = [...]int64{10, 25, 50, 100, 250, 500, 1000, 2000, 5000, 10000}

// Snapshot is the durable aggregate. LatencyBuckets has one bucket per bound
// above plus one overflow bucket.
type Snapshot struct {
	Version        int      `json:"version"`
	Shown          uint64   `json:"shown"`
	Accepted       uint64   `json:"accepted"`
	Ignored        uint64   `json:"ignored"`
	RuleShown      uint64   `json:"rule_shown"`
	LLMShown       uint64   `json:"llm_shown"`
	LatencyBuckets []uint64 `json:"latency_buckets"`
}

// LatencySummary describes the median histogram bucket without pretending the
// overflow bucket has a finite upper bound.
type LatencySummary struct {
	Samples  uint64
	BoundMS  int64
	Overflow bool
}

type pending struct {
	id       string
	sequence uint64
	source   protocol.Source
	latency  time.Duration
}

// Store is safe for concurrent daemon requests.
type Store struct {
	mu      sync.Mutex
	path    string
	data    Snapshot
	pending map[string]pending // session id -> newest candidate by request order
	latest  map[string]uint64  // monotonic high-water mark, retained after resolve
}

// New loads an existing aggregate or starts a new one.
func New(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("feedback path is empty")
	}
	s := &Store{
		path:    path,
		data:    emptySnapshot(),
		pending: make(map[string]pending),
		latest:  make(map[string]uint64),
	}
	raw, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, err
	}
	if s.data.Version != 1 || len(s.data.LatencyBuckets) != len(latencyBoundsMS)+1 {
		return nil, errors.New("unsupported feedback file format")
	}
	return s, nil
}

func emptySnapshot() Snapshot {
	return Snapshot{Version: 1, LatencyBuckets: make([]uint64, len(latencyBoundsMS)+1)}
}

// RecordCandidate registers a suggestion that the adapter may display. Durable
// counts are updated only when the adapter later resolves it as accepted or
// ignored. Sequence prevents a late canceled request from replacing the newer
// candidate actually displayed in the same shell session.
func (s *Store) RecordCandidate(sessionID, suggestionID string, sequence uint64, source protocol.Source, latency time.Duration) {
	if sessionID == "" || suggestionID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if high, ok := s.latest[sessionID]; ok && high >= sequence {
		return
	}
	s.latest[sessionID] = sequence
	s.pending[sessionID] = pending{
		id: suggestionID, sequence: sequence, source: source, latency: latency,
	}
}

// DiscardCandidate removes a provisional candidate after response delivery
// failed, but only if it is still the matching newest request.
func (s *Store) DiscardCandidate(sessionID, suggestionID string, sequence uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[sessionID]
	if ok && p.id == suggestionID && p.sequence == sequence {
		delete(s.pending, sessionID)
	}
}

// Resolve records an accepted or ignored outcome if it matches the suggestion
// currently pending for that session. State is persisted transactionally: on a
// write failure the pending event and in-memory counters remain retryable.
func (s *Store) Resolve(sessionID, suggestionID string, outcome protocol.Outcome) error {
	if sessionID == "" || suggestionID == "" || outcome == protocol.OutcomeNone {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.pending[sessionID]
	if !ok || p.id != suggestionID {
		return nil
	}
	next := cloneSnapshot(s.data)
	switch outcome {
	case protocol.OutcomeAccepted:
		next.Accepted++
	case protocol.OutcomeIgnored:
		next.Ignored++
	default:
		return nil
	}
	next.Shown++
	switch p.source {
	case protocol.SourceRule:
		next.RuleShown++
	case protocol.SourceLLM:
		next.LLMShown++
	}
	ms := p.latency.Milliseconds()
	bucket := len(latencyBoundsMS)
	for i, upper := range latencyBoundsMS {
		if ms <= upper {
			bucket = i
			break
		}
	}
	next.LatencyBuckets[bucket]++

	if err := s.persistSnapshotLocked(next); err != nil {
		return err
	}
	s.data = next
	delete(s.pending, sessionID)
	return nil
}

// Snapshot returns a copy plus a histogram-derived median latency.
func (s *Store) Snapshot() (Snapshot, LatencySummary, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cp := cloneSnapshot(s.data)
	return cp, summarizeLatency(cp.LatencyBuckets), uint64(len(s.pending))
}

func cloneSnapshot(in Snapshot) Snapshot {
	out := in
	out.LatencyBuckets = append([]uint64(nil), in.LatencyBuckets...)
	return out
}

func summarizeLatency(buckets []uint64) LatencySummary {
	var total uint64
	for _, n := range buckets {
		total += n
	}
	if total == 0 {
		return LatencySummary{}
	}
	target := (total + 1) / 2
	var seen uint64
	for i, n := range buckets {
		seen += n
		if seen >= target {
			if i < len(latencyBoundsMS) {
				return LatencySummary{Samples: total, BoundMS: latencyBoundsMS[i]}
			}
			return LatencySummary{
				Samples: total, BoundMS: latencyBoundsMS[len(latencyBoundsMS)-1], Overflow: true,
			}
		}
	}
	return LatencySummary{Samples: total}
}

func (s *Store) persistSnapshotLocked(data Snapshot) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".feedback-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	encErr := json.NewEncoder(f).Encode(data)
	if encErr == nil {
		encErr = f.Sync()
	}
	closeErr := f.Close()
	if encErr != nil {
		return encErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, s.path)
}
