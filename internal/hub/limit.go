package hub

import (
	"context"
	"net"
	"sync"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/hubstore"
)

// bucket refills at a steady rate. A request may take more than is left, which
// delays the next one, so large and small requests share one budget.
type bucket struct {
	level float64
	at    time.Time
}

// limiter keeps one bucket per key so one device cannot use up another's share.
type limiter struct {
	mu       sync.Mutex
	capacity float64
	perSec   float64
	buckets  map[string]*bucket
}

func newLimiter(capacity, perMinute float64) *limiter {
	return &limiter{capacity: capacity, perSec: perMinute / 60, buckets: map[string]*bucket{}}
}

const maxBuckets = 4096

// take returns how long to wait when the budget of key is used up.
func (l *limiter) take(key string, amount float64, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= maxBuckets {
			l.dropFull(now)
		}
		b = &bucket{level: l.capacity, at: now}
		l.buckets[key] = b
	}
	b.level = min(l.capacity, b.level+max(now.Sub(b.at).Seconds(), 0)*l.perSec)
	b.at = now
	if b.level <= 0 {
		return time.Duration((1 - b.level) / l.perSec * float64(time.Second))
	}
	b.level -= amount
	return 0
}

func (l *limiter) dropFull(now time.Time) {
	for key, b := range l.buckets {
		if b.level+now.Sub(b.at).Seconds()*l.perSec >= l.capacity {
			delete(l.buckets, key)
		}
	}
	if len(l.buckets) >= maxBuckets {
		clear(l.buckets)
	}
}

// limitListener bounds open connections, and with them memory.
type limitListener struct {
	net.Listener
	slots chan struct{}
	done  chan struct{}
	once  sync.Once
}

func newLimitListener(l net.Listener, n int) net.Listener {
	return &limitListener{Listener: l, slots: make(chan struct{}, n), done: make(chan struct{})}
}

func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitConn{Conn: conn, atClose: []func(){func() { <-l.slots }}}, nil
}

func (l *limitListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type limitConn struct {
	net.Conn
	mu      sync.Mutex
	closed  bool
	atClose []func()
}

func (c *limitConn) onClose(release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		release()
		return
	}
	c.atClose = append(c.atClose, release)
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, release := range c.atClose {
		release()
	}
	c.atClose = nil
	return err
}

// deviceSlots bounds how many connections one device keeps open.
type deviceSlots struct {
	mu   sync.Mutex
	open map[string]int
	max  int
}

func (d *deviceSlots) take(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open[id] >= d.max {
		return false
	}
	d.open[id]++
	return true
}

func (d *deviceSlots) release(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open[id]--; d.open[id] == 0 {
		delete(d.open, id)
	}
}

// auditor writes changes at once and groups repeated refusals, so a device
// that retries for days cannot flood the trail or wear out an SD card.
type auditor struct {
	store *hubstore.Store
	log   func(format string, args ...any)

	mu     sync.Mutex
	groups map[string]*refusals
}

// refusals counts equal refusals after the last one that was written.
type refusals struct {
	latest  model.AuditEntry
	count   int
	written time.Time
	wait    time.Duration
}

const (
	maxRefusalGroups = 1000
	// Repeats are written after one minute, then at growing distances. A crash
	// loses only what came in since.
	minRepeatWait = time.Minute
	maxRepeatWait = 10 * time.Minute
)

func (a *auditor) write(entries ...model.AuditEntry) {
	for _, entry := range entries {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := a.store.AppendAudit(ctx, entry); err != nil {
			a.log("audit entry %s/%s was not written: %v", entry.Action, entry.Outcome, err)
		}
		cancel()
	}
}

func (a *auditor) refuse(entry model.AuditEntry) {
	entry.Outcome = OutcomeRefused
	key := entry.Action + "|" + entry.NodeID + "|" + entry.Reason + "|" + entry.Remote
	a.mu.Lock()
	if g := a.groups[key]; g != nil {
		g.latest = entry
		g.count++
		a.mu.Unlock()
		return
	}
	var entries []model.AuditEntry
	if len(a.groups) >= maxRefusalGroups {
		entries = a.collect(entry.Time, true)
		clear(a.groups)
	}
	a.groups[key] = &refusals{written: entry.Time, wait: minRepeatWait}
	a.mu.Unlock()
	a.write(append(entries, entry)...)
}

// flush writes repeats that waited long enough, or all of them.
func (a *auditor) flush(now time.Time, all bool) {
	a.mu.Lock()
	entries := a.collect(now, all)
	a.mu.Unlock()
	a.write(entries...)
}

// collect returns one entry per due group and forgets quiet groups. The caller
// holds mu.
func (a *auditor) collect(now time.Time, all bool) (out []model.AuditEntry) {
	for key, g := range a.groups {
		// Abs keeps the entries coming when the clock was set back.
		age := now.Sub(g.written).Abs()
		if g.count == 0 {
			if age >= maxRepeatWait {
				delete(a.groups, key)
			}
			continue
		}
		if !all && age < g.wait {
			continue
		}
		g.latest.Repeated = g.count - 1
		out = append(out, g.latest)
		g.count, g.written, g.wait = 0, now, min(2*g.wait, maxRepeatWait)
	}
	return out
}

func (a *auditor) run(ctx context.Context, now func() time.Time) {
	ticker := time.NewTicker(minRepeatWait)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.flush(now(), false)
		}
	}
}
