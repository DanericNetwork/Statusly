package buffer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func open(t *testing.T, path string, limits Limits) *Buffer {
	t.Helper()
	b, err := Open(path, limits, discard)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// result is a result told apart by its message.
func result(n int, at time.Time) agentapi.Result {
	return agentapi.Result{MonitorID: 1, CheckedAt: at, Status: "up", Message: strconv.Itoa(n)}
}

func add(t *testing.T, b *Buffer, rs ...agentapi.Result) []uint64 {
	t.Helper()
	ids, err := b.Add(rs...)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func batch(t *testing.T, b *Buffer, limit int) agentapi.Batch {
	t.Helper()
	return batchOf(t, b, limit, 0)
}

func batchOf(t *testing.T, b *Buffer, limit, maxBytes int) agentapi.Batch {
	t.Helper()
	got, err := b.Batch(limit, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func ack(t *testing.T, b *Buffer, seq, acked int64) {
	t.Helper()
	if err := b.Ack(seq, acked); err != nil {
		t.Fatal(err)
	}
}

// messages lists a batch's results by message.
func messages(batch agentapi.Batch) string {
	s := ""
	for i, r := range batch.Results {
		if i > 0 {
			s += ","
		}
		s += r.Message
	}
	return s
}

func wantBatch(t *testing.T, got agentapi.Batch, seq int64, msgs string) {
	t.Helper()
	if got.Seq != seq || messages(got) != msgs {
		t.Fatalf("batch %d [%s], want %d [%s]", got.Seq, messages(got), seq, msgs)
	}
}

// A batch keeps its number and its results until the master acks it, even
// across a restart, so a batch whose answer got lost goes out again
// unchanged; results added meanwhile wait for the next batch.
func TestBatchIsSentAgainUnchangedUntilAcked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.db")
	now := time.Now()
	b := open(t, path, Limits{})
	add(t, b, result(1, now), result(2, now), result(3, now))

	wantBatch(t, batch(t, b, 2), 1, "1,2")
	add(t, b, result(4, now))
	wantBatch(t, batch(t, b, 2), 1, "1,2")

	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b = open(t, path, Limits{})
	defer b.Close()
	wantBatch(t, batch(t, b, 2), 1, "1,2")

	ack(t, b, 1, 1)
	wantBatch(t, batch(t, b, 2), 2, "3,4")
	ack(t, b, 2, 2)
	wantBatch(t, batch(t, b, 2), 0, "")
	if s, _ := b.Stats(); s.Results != 0 || s.Bytes != 0 {
		t.Errorf("stats after every ack %+v", s)
	}
}

// An answer for a batch that isn't the one in flight (a late answer to an
// earlier try) changes nothing, and an ack below the batch sent is an
// error.
func TestAckOfAnotherBatchChangesNothing(t *testing.T) {
	b := open(t, filepath.Join(t.TempDir(), "buffer.db"), Limits{})
	defer b.Close()
	add(t, b, result(1, time.Now()))
	wantBatch(t, batch(t, b, 10), 1, "1")

	ack(t, b, 5, 5)
	wantBatch(t, batch(t, b, 10), 1, "1")
	if err := b.Ack(1, 0); err == nil {
		t.Error("an ack below the batch sent passed")
	}
	wantBatch(t, batch(t, b, 10), 1, "1")
}

// When the master has stored higher batch numbers than the one sent (the
// buffer is newer than the credential), it took the batch for a resend and
// stored nothing: the same results go out again after its number.
func TestAckAheadSendsTheBatchAgainAfterIt(t *testing.T) {
	b := open(t, filepath.Join(t.TempDir(), "buffer.db"), Limits{})
	defer b.Close()
	now := time.Now()
	add(t, b, result(1, now), result(2, now))
	wantBatch(t, batch(t, b, 10), 1, "1,2")

	ack(t, b, 1, 41)
	wantBatch(t, batch(t, b, 10), 42, "1,2")
	ack(t, b, 42, 42)
	add(t, b, result(3, now))
	wantBatch(t, batch(t, b, 10), 43, "3")
}

// Past the size limit the oldest results go, the in-flight batch's first;
// the batch then carries what is left of it, under its own number.
func TestSizeLimitDropsTheOldest(t *testing.T) {
	now := time.Now()
	one, err := Open(filepath.Join(t.TempDir(), "probe.db"), Limits{}, discard)
	if err != nil {
		t.Fatal(err)
	}
	add(t, one, result(1, now))
	s, _ := one.Stats()
	_ = one.Close()
	size := s.Bytes // every result here has the same size

	b := open(t, filepath.Join(t.TempDir(), "buffer.db"), Limits{MaxBytes: 3 * size})
	defer b.Close()
	add(t, b, result(1, now), result(2, now), result(3, now))
	wantBatch(t, batch(t, b, 2), 1, "1,2")

	add(t, b, result(4, now))
	if s, _ := b.Stats(); s.Results != 3 || s.Bytes != 3*size {
		t.Errorf("stats %+v, want 3 results of %d bytes", s, 3*size)
	}
	wantBatch(t, batch(t, b, 2), 1, "2")

	// All of the batch in flight gone: a new batch, numbered after it.
	add(t, b, result(5, now))
	wantBatch(t, batch(t, b, 2), 2, "3,4")
}

// A new batch stops before its results' JSON passes the byte limit, but
// carries at least one result; the batch in flight goes out again
// unchanged whatever the limit.
func TestBatchByteLimit(t *testing.T) {
	now := time.Now()
	v, err := json.Marshal(result(1, now))
	if err != nil {
		t.Fatal(err)
	}
	size := len(v) // every result here has the same size

	b := open(t, filepath.Join(t.TempDir(), "buffer.db"), Limits{})
	defer b.Close()
	add(t, b, result(1, now), result(2, now), result(3, now), result(4, now))

	wantBatch(t, batchOf(t, b, 10, 2*size+size/2), 1, "1,2")
	wantBatch(t, batchOf(t, b, 10, 1), 1, "1,2")
	ack(t, b, 1, 1)
	wantBatch(t, batchOf(t, b, 10, 1), 2, "3")
	ack(t, b, 2, 2)
	wantBatch(t, batchOf(t, b, 10, 2*size), 3, "4")
}

// Results older than the age limit are dropped when the buffer opens and
// whenever a result is added.
func TestAgeLimitDropsOldResults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.db")
	now := time.Now()
	b := open(t, path, Limits{})
	add(t, b, result(1, now.Add(-8*24*time.Hour)), result(2, now.Add(-6*24*time.Hour)), result(3, now))
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	b = open(t, path, Limits{MaxAge: 7 * 24 * time.Hour})
	defer b.Close()
	wantBatch(t, batch(t, b, 10), 1, "2,3")
	ack(t, b, 1, 1)

	b.now = func() time.Time { return now.Add(24 * time.Hour) }
	add(t, b, result(4, now.Add(-7*24*time.Hour)), result(5, now))
	wantBatch(t, batch(t, b, 10), 2, "5")
}

// sealKey is a sealing key for tests.
var sealKey = bytes.Repeat([]byte{9}, KeySize)

// The kept config belongs to the agent that got it: after enrolling as
// another agent it isn't used.
func TestConfigBelongsToItsAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.db")
	b := open(t, path, Limits{})
	cfg := agentapi.Config{Revision: "abc", Monitors: []agentapi.Monitor{{ID: 7, Name: "Intranet", Type: "http"}}}
	if err := b.SaveConfig(3, cfg, sealKey); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	b = open(t, path, Limits{})
	defer b.Close()
	got, ok, err := b.Config(3, sealKey)
	if err != nil || !ok || got.Revision != "abc" || len(got.Monitors) != 1 || got.Monitors[0].ID != 7 {
		t.Errorf("config %+v %v %v", got, ok, err)
	}
	if _, ok, err := b.Config(4, sealKey); err != nil || ok {
		t.Errorf("another agent's config: %v %v", ok, err)
	}
}

// The channels' secrets in the local alerts never reach the file in the
// clear, open only with the key they were sealed with, and go when a
// config without local alerts replaces them.
func TestLocalAlertsAreSealed(t *testing.T) {
	const secret = "hooks.example.com/very-secret-token"
	path := filepath.Join(t.TempDir(), "buffer.db")
	b := open(t, path, Limits{})
	cfg := agentapi.Config{Revision: "r1", LocalAlerts: &agentapi.LocalAlerts{
		Agent:    agentapi.Agent{ID: 3, Name: "Office"},
		Channels: []agentapi.Channel{{ID: 5, Type: "webhook", Config: json.RawMessage(`{"url":"https://` + secret + `"}`)}},
	}}
	if err := b.SaveConfig(3, cfg, sealKey); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatal("the secret is in the buffer file in the clear")
	}

	b = open(t, path, Limits{})
	defer b.Close()
	got, ok, err := b.Config(3, sealKey)
	if err != nil || !ok || got.LocalAlerts == nil || len(got.LocalAlerts.Channels) != 1 ||
		!strings.Contains(string(got.LocalAlerts.Channels[0].Config), secret) {
		t.Fatalf("with the key: %+v %v %v", got.LocalAlerts, ok, err)
	}
	other := bytes.Repeat([]byte{1}, KeySize)
	if got, ok, err := b.Config(3, other); err != nil || !ok || got.LocalAlerts != nil || got.Revision != "r1" {
		t.Errorf("with another key: %+v %v %v, want the config without local alerts", got.LocalAlerts, ok, err)
	}

	if err := b.SaveConfig(3, agentapi.Config{Revision: "r2"}, sealKey); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := b.Config(3, sealKey); got.Revision != "r2" || got.LocalAlerts != nil {
		t.Errorf("after local alerts went off: %+v", got)
	}
}

// MarkNotified flags only the results the master doesn't have yet, and a
// batch sent again carries the flag.
func TestMarkNotified(t *testing.T) {
	b := open(t, filepath.Join(t.TempDir(), "buffer.db"), Limits{})
	defer b.Close()
	now := time.Now()
	first := add(t, b, result(1, now))
	sent := batch(t, b, 10)
	ack(t, b, sent.Seq, sent.Seq)
	later := add(t, b, result(2, now), result(3, now))
	inFlight := batch(t, b, 1)

	marked, err := b.MarkNotified([]uint64{first[0], later[0], later[1]})
	if err != nil {
		t.Fatal(err)
	}
	if len(marked) != 2 || marked[0] != later[0] || marked[1] != later[1] {
		t.Errorf("marked %v, want %v (the acked one left out)", marked, later)
	}
	again := batch(t, b, 10)
	if again.Seq != inFlight.Seq || len(again.Results) != 1 || !again.Results[0].NotifiedLocally {
		t.Errorf("the batch in flight sent again: %+v", again)
	}
	ack(t, b, again.Seq, again.Seq)
	if rest := batch(t, b, 10); len(rest.Results) != 1 || !rest.Results[0].NotifiedLocally {
		t.Errorf("the next batch: %+v", rest)
	}
	if stored, err := b.Stored(later); err != nil || len(stored) != 1 || stored[0] != later[1] {
		t.Errorf("stored %v %v, want only %d", stored, err, later[1])
	}
}

// Two agents on one state directory would send each other's batches: the
// second can't open the buffer.
func TestOneAgentPerBuffer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.db")
	b := open(t, path, Limits{})
	defer b.Close()
	if _, err := Open(path, Limits{}, discard); !errors.Is(err, ErrLocked) {
		t.Errorf("second open: %v, want ErrLocked", err)
	}
}
