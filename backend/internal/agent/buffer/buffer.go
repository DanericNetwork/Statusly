// Package buffer is the agent's local store: the results it checked, kept
// until the master acks them, and the last config it got from the master,
// so checks go on after a restart while the master is unreachable. It is
// one bbolt file in the agent's state directory: pure Go, so the agent
// builds with CGO_ENABLED=0, and the agent's only data outside the master.
// No other package uses bbolt.
//
// Results leave in numbered batches (agentapi.Batch). A batch keeps its
// number and its results until the master acks it, so a batch whose answer
// got lost is sent again unchanged and the master stores it once.
//
// The config's local alerts carry notification channels' secrets; they are
// kept sealed under a key the agent derives from its credential.
package buffer

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	bolterrors "go.etcd.io/bbolt/errors"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// Defaults for Limits: what is kept while the master is unreachable.
const (
	DefaultMaxAge   = 7 * 24 * time.Hour
	DefaultMaxBytes = 200 << 20
)

// warnEvery spaces the warnings about dropped results, which would
// otherwise come with every check once the buffer is full.
const warnEvery = time.Minute

// Limits bound the results kept. When a new result goes past either, the
// oldest results are dropped. Zero means no limit.
type Limits struct {
	// MaxAge drops results checked longer ago than this.
	MaxAge time.Duration
	// MaxBytes bounds the size of the stored results (their JSON). The
	// file itself is somewhat larger.
	MaxBytes int64
}

// Buckets and the keys in meta.
var (
	resultsBucket = []byte("results")
	metaBucket    = []byte("meta")

	// bytesKey is the size of the stored results, kept up to date so the
	// size limit needs no scan.
	bytesKey = []byte("bytes")
	// seqKey is the last batch number handed out.
	seqKey = []byte("seq")
	// batchSeqKey and batchLastKey are the batch in flight: its number and
	// the key of its last result. Absent when none is.
	batchSeqKey  = []byte("batch_seq")
	batchLastKey = []byte("batch_last")
	// configKey is the last config, as storedConfig.
	configKey = []byte("config")
)

// ErrLocked means another process has the buffer open: an agent runs
// already with this state directory.
var ErrLocked = errors.New("buffer: another agent has the buffer open")

// Buffer is an open buffer file. It is safe for concurrent use.
type Buffer struct {
	db     *bolt.DB
	limits Limits
	log    *slog.Logger
	now    func() time.Time

	mu       sync.Mutex
	dropped  int
	lastWarn time.Time
}

// Open opens or creates the buffer file at path (mode 0600) and applies the
// limits to what it holds. A nil logger means slog.Default().
func Open(path string, limits Limits, logger *slog.Logger) (*Buffer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if errors.Is(err, bolterrors.ErrTimeout) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, fmt.Errorf("open buffer %s: %w", path, err)
	}
	b := &Buffer{db: db, limits: limits, log: logger, now: time.Now}
	var dropped int
	err = db.Update(func(tx *bolt.Tx) error {
		results, err := tx.CreateBucketIfNotExists(resultsBucket)
		if err != nil {
			return err
		}
		meta, err := tx.CreateBucketIfNotExists(metaBucket)
		if err != nil {
			return err
		}
		if meta.Get(bytesKey) == nil {
			// A new file, or one from before the count: count once.
			var size int64
			if err := results.ForEach(func(k, v []byte) error {
				size += int64(len(k) + len(v))
				return nil
			}); err != nil {
				return err
			}
			if err := putInt(meta, bytesKey, size); err != nil {
				return err
			}
		}
		dropped, err = b.prune(results, meta)
		return err
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open buffer %s: %w", path, err)
	}
	b.noteDropped(dropped)
	return b, nil
}

// Close closes the file.
func (b *Buffer) Close() error {
	return b.db.Close()
}

// Add stores results, in the order given, after the ones already stored,
// and returns their ids. When that goes past the limits, the oldest
// results are dropped, with a warning.
func (b *Buffer) Add(rs ...agentapi.Result) ([]uint64, error) {
	var dropped int
	ids := make([]uint64, 0, len(rs))
	err := b.db.Update(func(tx *bolt.Tx) error {
		results, meta := tx.Bucket(resultsBucket), tx.Bucket(metaBucket)
		size := getInt(meta, bytesKey)
		for _, r := range rs {
			v, err := json.Marshal(r)
			if err != nil {
				return err
			}
			id, err := results.NextSequence()
			if err != nil {
				return err
			}
			k := key(id)
			if err := results.Put(k, v); err != nil {
				return err
			}
			size += int64(len(k) + len(v))
			ids = append(ids, id)
		}
		if err := putInt(meta, bytesKey, size); err != nil {
			return err
		}
		var err error
		dropped, err = b.prune(results, meta)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("buffer results: %w", err)
	}
	b.noteDropped(dropped)
	return ids, nil
}

// MarkNotified sets notified_locally on the results with ids that are
// still stored, so the master doesn't send the alerts the agent sent
// itself, and returns those ids. The others went to the master already (or
// were dropped), so the master sends their alerts. A batch in flight
// carries the change when it is sent again.
func (b *Buffer) MarkNotified(ids []uint64) ([]uint64, error) {
	var marked []uint64
	err := b.db.Update(func(tx *bolt.Tx) error {
		results, meta := tx.Bucket(resultsBucket), tx.Bucket(metaBucket)
		size := getInt(meta, bytesKey)
		for _, id := range ids {
			k := key(id)
			v := results.Get(k)
			if v == nil {
				continue
			}
			var r agentapi.Result
			if err := json.Unmarshal(v, &r); err != nil {
				return fmt.Errorf("result %x: %w", k, err)
			}
			r.NotifiedLocally = true
			nv, err := json.Marshal(r)
			if err != nil {
				return err
			}
			if err := results.Put(k, nv); err != nil {
				return err
			}
			size += int64(len(nv) - len(v))
			marked = append(marked, id)
		}
		return putInt(meta, bytesKey, size)
	})
	if err != nil {
		return nil, fmt.Errorf("mark results notified: %w", err)
	}
	return marked, nil
}

// Stored returns which of ids are still stored, not yet acked by the
// master.
func (b *Buffer) Stored(ids []uint64) ([]uint64, error) {
	var stored []uint64
	err := b.db.View(func(tx *bolt.Tx) error {
		results := tx.Bucket(resultsBucket)
		for _, id := range ids {
			if results.Get(key(id)) != nil {
				stored = append(stored, id)
			}
		}
		return nil
	})
	return stored, err
}

// prune drops the oldest results while they go past the limits, and
// returns how many it dropped.
func (b *Buffer) prune(results, meta *bolt.Bucket) (int, error) {
	size := getInt(meta, bytesKey)
	cutoff := b.now().Add(-b.limits.MaxAge)
	dropped := 0
	c := results.Cursor()
	for k, v := c.First(); k != nil; k, v = c.First() {
		over := b.limits.MaxBytes > 0 && size > b.limits.MaxBytes
		if !over && b.limits.MaxAge > 0 {
			var r agentapi.Result
			// A result that doesn't decode can never be sent: drop it too.
			over = json.Unmarshal(v, &r) != nil || r.CheckedAt.Before(cutoff)
		}
		if !over {
			break
		}
		size -= int64(len(k) + len(v))
		if err := c.Delete(); err != nil {
			return 0, err
		}
		dropped++
	}
	if dropped == 0 {
		return 0, nil
	}
	return dropped, putInt(meta, bytesKey, size)
}

// noteDropped warns that results were dropped, at most every warnEvery,
// with how many since the last warning.
func (b *Buffer) noteDropped(n int) {
	if n == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dropped += n
	now := b.now()
	if !b.lastWarn.IsZero() && now.Sub(b.lastWarn) < warnEvery {
		return
	}
	b.log.Warn("the result buffer is full; dropped the oldest results",
		"dropped", b.dropped, "max_age", b.limits.MaxAge.String(), "max_bytes", b.limits.MaxBytes)
	b.dropped, b.lastWarn = 0, now
}

// Batch returns the next batch to send: the batch in flight, unchanged, if
// there is one, else a new one with the next number and the oldest
// results, at most limit of them and no more than maxBytes of their stored
// JSON (zero means no byte limit). A new batch holds at least one result,
// even one bigger than maxBytes. With nothing to send it returns a batch
// without results.
func (b *Buffer) Batch(limit, maxBytes int) (agentapi.Batch, error) {
	var batch agentapi.Batch
	err := b.db.Update(func(tx *bolt.Tx) error {
		results, meta := tx.Bucket(resultsBucket), tx.Bucket(metaBucket)
		if seq := getInt(meta, batchSeqKey); seq > 0 {
			last := meta.Get(batchLastKey)
			// The batch in flight keeps its results, whatever the limits
			// say now: the master may have stored it already.
			rs, _, err := collect(results, limit, 0, last)
			if err != nil {
				return err
			}
			if len(rs) > 0 {
				batch = agentapi.Batch{Seq: seq, Results: rs}
				return nil
			}
			// The limits dropped all of it: start a new batch. Its number
			// is above this one's, so it is new to the master either way.
			if err := clearBatch(meta); err != nil {
				return err
			}
		}
		rs, last, err := collect(results, limit, maxBytes, nil)
		if err != nil || len(rs) == 0 {
			return err
		}
		seq := getInt(meta, seqKey) + 1
		if err := putInt(meta, seqKey, seq); err != nil {
			return err
		}
		if err := putInt(meta, batchSeqKey, seq); err != nil {
			return err
		}
		if err := meta.Put(batchLastKey, last); err != nil {
			return err
		}
		batch = agentapi.Batch{Seq: seq, Results: rs}
		return nil
	})
	if err != nil {
		return agentapi.Batch{}, fmt.Errorf("read a batch: %w", err)
	}
	return batch, nil
}

// collect reads up to limit results from the oldest, up to and including
// the key last when it is set, and returns them with the key of the last
// one read. With maxBytes above zero it stops before the stored JSON of
// the results read passes maxBytes, but reads at least one.
func collect(results *bolt.Bucket, limit, maxBytes int, last []byte) ([]agentapi.Result, []byte, error) {
	var rs []agentapi.Result
	var lastRead []byte
	size := 0
	c := results.Cursor()
	for k, v := c.First(); k != nil && len(rs) < limit; k, v = c.Next() {
		if last != nil && bytes.Compare(k, last) > 0 {
			break
		}
		size += len(v)
		if maxBytes > 0 && size > maxBytes && len(rs) > 0 {
			break
		}
		var r agentapi.Result
		if err := json.Unmarshal(v, &r); err != nil {
			return nil, nil, fmt.Errorf("result %x: %w", k, err)
		}
		rs = append(rs, r)
		lastRead = append(lastRead[:0], k...)
	}
	return rs, lastRead, nil
}

// Ack records the master's answer to the batch numbered seq: acked is the
// highest batch number it has stored. When that is seq, the batch is
// stored and its results are deleted. When it is higher, the master had
// stored batches up to acked before (this buffer is newer than the
// agent's credential), so it took seq for a resend and stored nothing: the
// batch gets the number after acked, to be sent again. An answer for
// another batch than the one in flight changes nothing.
func (b *Buffer) Ack(seq, acked int64) error {
	if acked < seq {
		return fmt.Errorf("the master acked batch %d after batch %d was sent", acked, seq)
	}
	err := b.db.Update(func(tx *bolt.Tx) error {
		results, meta := tx.Bucket(resultsBucket), tx.Bucket(metaBucket)
		if getInt(meta, batchSeqKey) != seq {
			return nil
		}
		if acked > seq {
			if err := putInt(meta, seqKey, acked+1); err != nil {
				return err
			}
			return putInt(meta, batchSeqKey, acked+1)
		}
		last := meta.Get(batchLastKey)
		size := getInt(meta, bytesKey)
		c := results.Cursor()
		for k, v := c.First(); k != nil && bytes.Compare(k, last) <= 0; k, v = c.First() {
			size -= int64(len(k) + len(v))
			if err := c.Delete(); err != nil {
				return err
			}
		}
		if err := putInt(meta, bytesKey, size); err != nil {
			return err
		}
		return clearBatch(meta)
	})
	if err != nil {
		return fmt.Errorf("ack batch %d: %w", seq, err)
	}
	return nil
}

// Stats is what the buffer holds.
type Stats struct {
	Results int
	Bytes   int64
}

// Stats returns how many results the buffer holds, and their size.
func (b *Buffer) Stats() (Stats, error) {
	var s Stats
	err := b.db.View(func(tx *bolt.Tx) error {
		s.Results = tx.Bucket(resultsBucket).Stats().KeyN
		s.Bytes = getInt(tx.Bucket(metaBucket), bytesKey)
		return nil
	})
	return s, err
}

// storedConfig is a config with the agent it belongs to. Its local alerts,
// which hold the channels' secrets, are kept apart, sealed: Config never
// has them.
type storedConfig struct {
	AgentID     int64           `json:"agent_id"`
	Config      agentapi.Config `json:"config"`
	LocalAlerts []byte          `json:"local_alerts,omitempty"`
}

// KeySize is the size of the key that seals the local alerts.
const KeySize = 32

// SaveConfig keeps cfg as agent agentID's last config. Its local alerts
// are sealed with AES-256-GCM under key, so the file alone doesn't give
// away the channels' secrets. A config without local alerts replaces the
// sealed ones too, which removes them.
func (b *Buffer) SaveConfig(agentID int64, cfg agentapi.Config, key []byte) error {
	s := storedConfig{AgentID: agentID, Config: cfg}
	s.Config.LocalAlerts = nil
	if cfg.LocalAlerts != nil {
		plain, err := json.Marshal(cfg.LocalAlerts)
		if err != nil {
			return err
		}
		if s.LocalAlerts, err = sealLocal(key, plain, sealContext(agentID)); err != nil {
			return fmt.Errorf("seal the local alerts: %w", err)
		}
	}
	v, err := json.Marshal(s)
	if err != nil {
		return err
	}
	err = b.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(metaBucket).Put(configKey, v)
	})
	if err != nil {
		return fmt.Errorf("save the config: %w", err)
	}
	return nil
}

// Config returns agent agentID's last config, with its local alerts opened
// with key. ok is false when there is none, or the one stored belongs to
// another agent (enrolled again as another one). Local alerts that don't
// open (the agent enrolled again, with a new credential) are left out with
// a warning: the next config from the master brings them back.
func (b *Buffer) Config(agentID int64, key []byte) (cfg agentapi.Config, ok bool, err error) {
	var s storedConfig
	err = b.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(metaBucket).Get(configKey)
		if v == nil {
			return nil
		}
		if err := json.Unmarshal(v, &s); err != nil {
			return err
		}
		ok = s.AgentID == agentID
		return nil
	})
	if err != nil || !ok {
		return agentapi.Config{}, false, err
	}
	cfg = s.Config
	if s.LocalAlerts == nil {
		return cfg, true, nil
	}
	plain, err := openLocal(key, s.LocalAlerts, sealContext(agentID))
	if err == nil {
		var local agentapi.LocalAlerts
		if err = json.Unmarshal(plain, &local); err == nil {
			cfg.LocalAlerts = &local
		}
	}
	if err != nil {
		b.log.Warn("the kept local alerts don't open; they come back with the next config from the master", "error", err)
	}
	return cfg, true, nil
}

// sealContext binds sealed local alerts to their agent.
func sealContext(agentID int64) []byte {
	return []byte("statusly-agent local alerts:" + strconv.FormatInt(agentID, 10))
}

// sealLocal encrypts plain with AES-256-GCM under key, bound to context: a
// random nonce, then the ciphertext.
func sealLocal(key, plain, context []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	_, _ = rand.Read(nonce) // never fails; see crypto/rand.Read
	return aead.Seal(nonce, nonce, plain, context), nil
}

// openLocal decrypts what sealLocal made.
func openLocal(key, sealed, context []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize() {
		return nil, errors.New("sealed data too short")
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], context)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("the key has %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func clearBatch(meta *bolt.Bucket) error {
	if err := meta.Delete(batchSeqKey); err != nil {
		return err
	}
	return meta.Delete(batchLastKey)
}

// key is a result's key: its sequence number, big-endian, so the keys sort
// in the order the results were added.
func key(id uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, id)
}

func getInt(b *bolt.Bucket, k []byte) int64 {
	v := b.Get(k)
	if len(v) != 8 {
		return 0
	}
	return int64(binary.BigEndian.Uint64(v)) //nolint:gosec // stored by putInt from an int64
}

func putInt(b *bolt.Bucket, k []byte, n int64) error {
	return b.Put(k, binary.BigEndian.AppendUint64(nil, uint64(n))) //nolint:gosec // read back by getInt as an int64
}
