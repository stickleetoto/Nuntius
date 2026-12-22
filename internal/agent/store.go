// Package agent reports observations of this device to one hub.
package agent

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/pki"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/filelock"
	"nuntius/internal/storage/records"
)

const (
	// One week at the default interval.
	maxQueued     = 2016
	maxQueueBytes = 16 << 20
)

var ErrNotEnrolled = errors.New("this device is not enrolled at a hub: nuntius agent enroll <hub>")

// Credentials keeps the key and certificate in one file, so a crash cannot
// leave a pair that does not match.
type Credentials struct {
	Hub       string `json:"hub"`
	NodeID    string `json:"node_id"`
	Alias     string `json:"alias"`
	Identity  string `json:"identity_pem"`
	Authority string `json:"authority_pem"`
}

func (c Credentials) certificate() (tls.Certificate, error) {
	pair, err := tls.X509KeyPair([]byte(c.Identity), []byte(c.Identity))
	if err != nil {
		return pair, fmt.Errorf("stored device certificate: %w", err)
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
	}
	return pair, err
}

func (c Credentials) authority() (*x509.Certificate, error) {
	certificates, err := pki.DecodeCertificates([]byte(c.Authority))
	if err != nil {
		return nil, fmt.Errorf("stored hub certificate: %w", err)
	}
	return certificates[0], nil
}

func newIdentity(key crypto.PrivateKey, certificate *x509.Certificate) (string, error) {
	data, err := pki.EncodePEM(key, certificate)
	return string(data), err
}

// Dropped counts observations that the queue or the disk had no room for.
type Dropped struct {
	Count int       `json:"count"`
	First time.Time `json:"first_at"`
	Last  time.Time `json:"last_at"`
}

// Report is the outcome of the latest work, kept for the status command.
type Report struct {
	UpdatedAt       time.Time  `json:"updated_at"`
	IntervalSeconds int        `json:"interval_seconds"`
	LastSuccessAt   *time.Time `json:"last_success_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	Refused         bool       `json:"refused,omitempty"`
	// Checks are the approved targets of the latest run.
	Checks []string `json:"checks,omitempty"`
	// Clock comes from the latest exchange with the hub.
	Clock         *model.ClockEstimate `json:"clock,omitempty"`
	Rejected      int                  `json:"rejected"`
	LastRejection string               `json:"last_rejection,omitempty"`
}

// Store keeps the agent state below the Nuntius state root.
type Store struct {
	dir string
	// uncounted holds losses that could not be saved yet, usually because the
	// disk is full. The next observation tries again.
	uncounted []records.Key
}

func NewStore(root string) *Store { return &Store{dir: filepath.Join(root, "agent")} }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) lock(ctx context.Context) (func(), error) {
	return filelock.Acquire(ctx, s.path("state.lock"))
}

// read leaves into unchanged when the file does not exist.
func (s *Store) read(name string, into any) (bool, error) {
	data, err := atomicfile.Read(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return false, fmt.Errorf("%s is damaged: %w", s.path(name), err)
	}
	return true, nil
}

func (s *Store) write(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(s.path(name), append(data, '\n'), 0o600)
}

func (s *Store) Credentials() (Credentials, error) {
	var c Credentials
	found, err := s.read("credentials.json", &c)
	if err == nil && !found {
		err = ErrNotEnrolled
	}
	return c, err
}

// replaceCredentials stores next only while the current file still equals old,
// so a finished renewal cannot undo a new enrollment.
func (s *Store) replaceCredentials(ctx context.Context, old, next Credentials) (bool, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	current, err := s.Credentials()
	if err != nil && !errors.Is(err, ErrNotEnrolled) {
		return false, err
	}
	if current != old {
		return false, nil
	}
	return true, s.write("credentials.json", next)
}

// removeStale deletes temporary files that a killed agent left.
func (s *Store) removeStale() {
	atomicfile.RemoveStale(s.dir)
	atomicfile.RemoveStale(s.queue().Path)
}

func (s *Store) queue() records.Dir { return records.Dir{Path: s.path("queue"), Max: maxQueued} }

func (s *Store) enqueue(ctx context.Context, o model.Observation, now time.Time) error {
	return s.enqueueEntry(ctx, o.ID, o, now)
}

// enqueueEntry stores an entry before any attempt to send it. The oldest
// entries make room when the queue is full.
func (s *Store) enqueueEntry(ctx context.Context, id string, entry any, now time.Time) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	lost, err := s.insert(ctx, id, entry, now)
	s.uncounted = append(s.uncounted, lost...)
	return errors.Join(err, s.countDropped())
}

// insert returns the entries that are gone afterwards. That is the new one if
// it cannot be stored.
func (s *Store) insert(ctx context.Context, id string, entry any, now time.Time) ([]records.Key, error) {
	queue := s.queue()
	at := now.UTC()
	keys, err := queue.Keys()
	if err != nil {
		return []records.Key{{At: at, ID: id}}, err
	}
	if len(keys) > 0 && !at.After(keys[0].At) {
		at = keys[0].At.Add(1) // keep the order when the clock is set back
	}
	added := records.Key{At: at, ID: id}
	result, err := queue.Add(ctx, added, entry)
	removed := result.Removed
	if err != nil && !result.Added && ctx.Err() == nil {
		return []records.Key{added}, err
	}
	if err != nil {
		return removed, err
	}
	keys = append([]records.Key{added}, keys[:len(keys)-len(removed)]...)
	total := int64(0)
	for i, key := range keys {
		if total += queue.Size(key); total <= maxQueueBytes || i == 0 {
			continue
		}
		for _, old := range keys[i:] {
			if err := queue.Remove(old); err != nil {
				return removed, err
			}
			removed = append(removed, old)
		}
		break
	}
	return removed, nil
}

func (s *Store) countDropped() error {
	if len(s.uncounted) == 0 {
		return nil
	}
	dropped, err := s.Dropped()
	if err != nil {
		return err
	}
	for _, key := range s.uncounted {
		if dropped.Count == 0 || key.At.Before(dropped.First) {
			dropped.First = key.At
		}
		if key.At.After(dropped.Last) {
			dropped.Last = key.At
		}
		dropped.Count++
	}
	if err := s.write("dropped.json", dropped); err != nil {
		return err
	}
	s.uncounted = nil
	return nil
}

func (s *Store) Dropped() (Dropped, error) {
	var d Dropped
	_, err := s.read("dropped.json", &d)
	return d, err
}

// pending returns queued entries, oldest first.
func (s *Store) pending() ([]records.Key, error) {
	keys, err := s.queue().Keys()
	slices.Reverse(keys)
	return keys, err
}

func (s *Store) Queued() (int, error) {
	keys, err := s.queue().Keys()
	return len(keys), err
}

func (s *Store) report() (Report, error) {
	var r Report
	_, err := s.read("status.json", &r)
	return r, err
}

// attempt is an enrollment without an answer yet. The hub accepts a used code
// again from the same key only, so the key must survive a lost answer.
type attempt struct {
	Code string `json:"code_sha256"`
	Key  []byte `json:"key_pkcs8"`
}

// enrollmentKey returns the key for a code and stores it before first use. That
// also proves that the device can store the certificate later.
func (s *Store) enrollmentKey(ctx context.Context, secret string) (*ecdsa.PrivateKey, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	sum := sha256.Sum256([]byte(secret))
	digest := hex.EncodeToString(sum[:])
	var a attempt
	if _, err := s.read("enrolling.json", &a); err == nil && a.Code == digest {
		if key, err := x509.ParsePKCS8PrivateKey(a.Key); err == nil {
			if key, ok := key.(*ecdsa.PrivateKey); ok {
				return key, nil
			}
		}
	}
	key, err := pki.NewKey()
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return key, s.write("enrolling.json", attempt{Code: digest, Key: der})
}

// adopt switches to a new enrollment. Observations for another hub go first, so
// a crash in between cannot send them to the new one.
func (s *Store) adopt(ctx context.Context, next Credentials, otherHub bool) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if otherHub {
		if err := s.reset(); err != nil {
			return err
		}
	}
	if err := s.write("credentials.json", next); err != nil {
		return err
	}
	_ = atomicfile.Remove(s.path("enrolling.json")) // replaced by the next attempt otherwise
	return nil
}

// reset forgets everything that belonged to a previous hub. The caller holds
// the lock.
func (s *Store) reset() error {
	keys, err := s.queue().Keys()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := s.queue().Remove(key); err != nil {
			return err
		}
	}
	for _, name := range []string{"dropped.json", "status.json", "settings.json"} {
		if err := atomicfile.Remove(s.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Status combines the latest report with the current files.
type Status struct {
	Hub                 string    `json:"hub"`
	NodeID              string    `json:"node_id"`
	Alias               string    `json:"alias"`
	Running             bool      `json:"running"`
	Queued              int       `json:"queued"`
	Dropped             Dropped   `json:"dropped"`
	CertificateNotAfter time.Time `json:"certificate_not_after"`
	Report
}

func (s *Store) Status(ctx context.Context) (Status, error) {
	c, err := s.Credentials()
	if err != nil {
		return Status{}, err
	}
	pair, err := c.certificate()
	if err != nil {
		return Status{}, err
	}
	out := Status{Hub: c.Hub, NodeID: c.NodeID, Alias: c.Alias, CertificateNotAfter: pair.Leaf.NotAfter.UTC()}
	if out.Report, err = s.report(); err != nil {
		return Status{}, err
	}
	if out.Queued, err = s.Queued(); err != nil {
		return Status{}, err
	}
	if out.Dropped, err = s.Dropped(); err != nil {
		return Status{}, err
	}
	release, err := s.lockRun(ctx)
	if err == nil {
		release()
	}
	out.Running = errors.Is(err, ErrRunning)
	return out, nil
}

var ErrRunning = errors.New("another agent is already running for this device")

func (s *Store) lockRun(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	release, err := filelock.Acquire(short, s.path("run.lock"))
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrRunning
	}
	return release, err
}
