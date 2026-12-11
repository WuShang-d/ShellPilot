package feedback

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/protocol"
)

func TestStoreRecordsAggregateAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "feedback.json")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	s.RecordCandidate("s1", "a", 1, protocol.SourceRule, 4*time.Millisecond)
	if err := s.Resolve("s1", "a", protocol.OutcomeAccepted); err != nil {
		t.Fatal(err)
	}
	s.RecordCandidate("s1", "b", 2, protocol.SourceLLM, 620*time.Millisecond)
	if err := s.Resolve("s1", "b", protocol.OutcomeIgnored); err != nil {
		t.Fatal(err)
	}

	reloaded, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	got, latency, unresolved := reloaded.Snapshot()
	if got.Shown != 2 || got.Accepted != 1 || got.Ignored != 1 {
		t.Fatalf("unexpected aggregate: %+v", got)
	}
	if got.RuleShown != 1 || got.LLMShown != 1 || latency.BoundMS != 10 ||
		latency.Samples != 2 || latency.Overflow || unresolved != 0 {
		t.Fatalf("unexpected source/latency state: %+v latency=%+v unresolved=%d", got, latency, unresolved)
	}
}

func TestLateCandidateCannotReplaceResolvedNewerOne(t *testing.T) {
	s, _ := New(filepath.Join(t.TempDir(), "feedback.json"))
	s.RecordCandidate("s", "new", 2, protocol.SourceRule, time.Millisecond)
	if err := s.Resolve("s", "new", protocol.OutcomeAccepted); err != nil {
		t.Fatal(err)
	}
	// The stale result arrives only after the newer suggestion left pending.
	s.RecordCandidate("s", "old", 1, protocol.SourceLLM, time.Second)
	got, _, unresolved := s.Snapshot()
	if got.Shown != 1 || got.Accepted != 1 || got.RuleShown != 1 || unresolved != 0 {
		t.Fatalf("late candidate replaced newer one: %+v unresolved=%d", got, unresolved)
	}
}

func TestNewCandidateReplacesUnresolvedWithoutCountingIt(t *testing.T) {
	s, _ := New(filepath.Join(t.TempDir(), "feedback.json"))
	s.RecordCandidate("s", "a", 1, protocol.SourceRule, time.Millisecond)
	s.RecordCandidate("s", "b", 2, protocol.SourceRule, time.Millisecond)
	got, _, unresolved := s.Snapshot()
	if got.Shown != 0 || got.Ignored != 0 || unresolved != 1 {
		t.Fatalf("unexpected aggregate: %+v unresolved=%d", got, unresolved)
	}
}

func TestStaleOrDuplicateOutcomeDoesNothing(t *testing.T) {
	s, _ := New(filepath.Join(t.TempDir(), "feedback.json"))
	s.RecordCandidate("s", "a", 1, protocol.SourceRule, time.Millisecond)
	s.Resolve("s", "old", protocol.OutcomeAccepted)
	s.Resolve("s", "a", protocol.OutcomeAccepted)
	s.Resolve("s", "a", protocol.OutcomeAccepted)
	got, _, _ := s.Snapshot()
	if got.Accepted != 1 || got.Ignored != 0 {
		t.Fatalf("unexpected aggregate: %+v", got)
	}
}

func TestPersistenceFailureLeavesOutcomeRetryable(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(filepath.Join(dir, "feedback.json"))
	s.RecordCandidate("s", "a", 1, protocol.SourceRule, time.Millisecond)

	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.path = filepath.Join(blocker, "feedback.json")
	if err := s.Resolve("s", "a", protocol.OutcomeAccepted); err == nil {
		t.Fatal("expected persistence error")
	}
	got, _, unresolved := s.Snapshot()
	if got.Accepted != 0 || unresolved != 1 {
		t.Fatalf("failed persist consumed outcome: %+v unresolved=%d", got, unresolved)
	}

	s.path = filepath.Join(dir, "retry.json")
	if err := s.Resolve("s", "a", protocol.OutcomeAccepted); err != nil {
		t.Fatal(err)
	}
	got, _, unresolved = s.Snapshot()
	if got.Accepted != 1 || unresolved != 0 {
		t.Fatalf("retry did not commit outcome: %+v unresolved=%d", got, unresolved)
	}
}

func TestLatencySummaryNoDataAndOverflow(t *testing.T) {
	if got := summarizeLatency(make([]uint64, len(latencyBoundsMS)+1)); got.Samples != 0 {
		t.Fatalf("empty summary = %+v", got)
	}
	buckets := make([]uint64, len(latencyBoundsMS)+1)
	buckets[len(buckets)-1] = 1
	got := summarizeLatency(buckets)
	if got.Samples != 1 || !got.Overflow || got.BoundMS != 10000 {
		t.Fatalf("overflow summary = %+v", got)
	}
}
