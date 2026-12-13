package tokens

import (
	"path/filepath"
	"testing"
	"time"
)

func unix(ts string) int64 {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

// Each request also lands in the 15-minute bucket of its own instant (usage
// overview PR1): 10:14:59.999 is the 10:00 bucket, 10:15:00 the 10:15 one;
// a request repeated on several lines counts once there too; a line whose
// timestamp does not parse counts in no bucket.
func TestClaudeQuarters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "proj", "s1.jsonl")
	write(t, p, cLine("2026-10-27T10:14:59.999Z", "m1", "r1", 1, 2, 3, 4)+
		cLine("2026-10-27T10:14:59.999Z", "m1", "r1", 1, 2, 3, 4)+
		cLine("2026-10-27T10:15:00Z", "m2", "r2", 10, 0, 0, 5)+
		cLine("2026-10-27T10:29:59Z", "m3", "r3", 100, 0, 0, 50)+
		cLine("not a time", "m4", "r4", 7, 7, 7, 7))
	s := NewClaudeScan(paris)
	s.Pass([]string{p}, big)
	q := s.Quarters(p, 0)
	want := QuarterSums{
		unix("2026-10-27T10:00:00Z"): {In: 1, Write: 2, Read: 3, Out: 4, N: 1},
		unix("2026-10-27T10:15:00Z"): {In: 110, Out: 55, N: 2},
	}
	if len(q) != len(want) {
		t.Fatalf("quarters %v, want %v", q, want)
	}
	for k, u := range want {
		if q[k] != u {
			t.Errorf("bucket %d: %+v, want %+v", k, q[k], u)
		}
	}
}

// Quarters returns the buckets starting at or after from, and forgets the
// older ones: the scan keeps no more than the window it is asked for.
func TestQuartersForgetsOlderBuckets(t *testing.T) {
	p := filepath.Join(t.TempDir(), "proj", "s1.jsonl")
	write(t, p, cLine("2026-10-27T09:59:00Z", "m1", "r1", 1, 0, 0, 0)+cLine("2026-10-27T10:00:00Z", "m2", "r2", 2, 0, 0, 0))
	s := NewClaudeScan(paris)
	s.Pass([]string{p}, big)
	from := unix("2026-10-27T10:00:00Z")
	if q := s.Quarters(p, from); len(q) != 1 || q[from].In != 2 {
		t.Fatalf("from 10:00: %v", q)
	}
	if q := s.Quarters(p, 0); len(q) != 1 {
		t.Errorf("the 09:45 bucket was not forgotten: %v", q)
	}
	if d := s.Sums(p); d["2026-10-27"].In != 3 {
		t.Errorf("the days lost a request: %v", d)
	}
}

// Codex: each token_count's delta lands in the bucket of its own instant;
// a file replaced rebuilds its buckets with its days.
func TestCodexQuarters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout-2026-10-27T10-00-00-a.jsonl")
	write(t, p, codexMeta("sess-a")+
		codexCount("2026-10-27T22:14:00Z", [4]int{100, 40, 10, 0}, [4]int{100, 40, 10, 0})+
		codexCount("2026-10-27T22:15:00Z", [4]int{150, 40, 30, 0}, [4]int{50, 0, 20, 0}))
	s := NewCodexScan(paris)
	s.Pass([]string{p}, big)
	q := s.Quarters(p, 0)
	if a := q[unix("2026-10-27T22:00:00Z")]; a != (Usage{In: 60, Read: 40, Out: 10, N: 1}) {
		t.Errorf("22:00 bucket %+v", a)
	}
	if b := q[unix("2026-10-27T22:15:00Z")]; b != (Usage{In: 50, Out: 20, N: 1}) {
		t.Errorf("22:15 bucket %+v", b)
	}
	write(t, p, codexMeta("sess-a")+codexCount("2026-10-27T23:00:00Z", [4]int{5, 0, 1, 0}, [4]int{5, 0, 1, 0}))
	s.Pass([]string{p}, big)
	if q := s.Quarters(p, 0); len(q) != 1 || q[unix("2026-10-27T23:00:00Z")] != (Usage{In: 5, Out: 1, N: 1}) {
		t.Errorf("after a rewrite: %v, want only the new bucket", q)
	}
}

// A Claude transcript replaced (shorter) is read again from 0: its buckets
// are rebuilt with its days, none kept from the old file.
func TestClaudeReplacedFileRebuildsItsQuarters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "proj", "s1.jsonl")
	write(t, p, cLine("2026-10-27T10:00:00Z", "m1", "r1", 100, 0, 0, 0)+cLine("2026-10-27T10:20:00Z", "m2", "r2", 100, 0, 0, 0))
	s := NewClaudeScan(paris)
	s.Pass([]string{p}, big)
	write(t, p, cLine("2026-10-27T11:00:00Z", "m3", "r3", 1, 0, 0, 0))
	s.Pass([]string{p}, big)
	if q := s.Quarters(p, 0); len(q) != 1 || q[unix("2026-10-27T11:00:00Z")].In != 1 {
		t.Errorf("after a rewrite: %v, want only the new bucket", q)
	}
}
