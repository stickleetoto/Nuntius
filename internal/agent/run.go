package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/records"
)

const (
	maxStartDelay  = 30 * time.Second
	captureTimeout = time.Minute
	minRetry       = 15 * time.Second
	maxRetry       = 15 * time.Minute
	// A long backlog stays below the request limit of the hub.
	batchPause = 2500 * time.Millisecond
	// Leaves room for the fields around the observations.
	maxBatchBytes = hubapi.MaxReportBytes - 4<<10
)

// Agent observes this device at an interval and delivers the results. Every
// observation is stored before it is sent and removed after the hub confirms it.
type Agent struct {
	Store   *Store
	Capture func(context.Context) (model.Observation, error)
	// Checks names approved targets. Check runs one of them.
	Checks []string
	Check  func(ctx context.Context, name string) (model.CheckReport, error)
	Log    io.Writer
	Now    func() time.Time

	interval time.Duration
	// Tests shorten these.
	retry, pause time.Duration
	// Interval timing uses the monotonic clock, so setting the clock of the
	// device does not cause a pause or a burst.
	clock func() time.Time
	sleep func(context.Context, time.Duration) error

	// singly counts entries to send one by one after the hub refused a batch.
	singly      int
	nextRenewal time.Time

	report Report
	client *http.Client
	used   Credentials
	log    *log.Logger
}

// RefusedError means that the hub no longer accepts this device. Restarting
// does not help.
type RefusedError struct{ Err error }

func (e *RefusedError) Error() string {
	return e.Err.Error() + "; enroll again with a code from the hub made with --node"
}
func (e *RefusedError) Unwrap() error { return e.Err }

func (a *Agent) prepare(ctx context.Context, interval time.Duration) (func(), error) {
	if interval < hubapi.MinInterval && a.retry == 0 || interval > hubapi.MaxInterval {
		return nil, fmt.Errorf("interval must be between %s and %s", hubapi.MinInterval, hubapi.MaxInterval)
	}
	if a.Now == nil {
		a.Now = time.Now
	}
	if a.Log == nil {
		a.Log = io.Discard
	}
	if a.retry == 0 {
		a.retry, a.pause = minRetry, batchPause
	}
	if a.clock == nil {
		a.clock, a.sleep = time.Now, sleep
	}
	a.log, a.interval = log.New(a.Log, "", log.LstdFlags), interval
	if _, err := a.Store.Credentials(); err != nil {
		return nil, err
	}
	release, err := a.Store.lockRun(ctx)
	if err != nil {
		return nil, err
	}
	a.Store.removeStale()
	if a.report, err = a.Store.report(); err != nil {
		// Status is only informative and is rebuilt here.
		a.report = Report{}
	}
	a.report.IntervalSeconds, a.report.Refused = int(interval/time.Second), false
	a.report.Checks = a.Checks
	return func() {
		if a.client != nil {
			a.client.CloseIdleConnections()
		}
		release()
	}, nil
}

// Once observes and delivers a single time, including everything still queued.
// The hub expects the next report after interval.
func (a *Agent) Once(ctx context.Context, interval time.Duration) error {
	release, err := a.prepare(ctx, interval)
	if err != nil {
		return err
	}
	defer release()
	captured := a.capture(ctx)
	for _, name := range a.Checks {
		captured = errors.Join(captured, a.save(ctx, a.startCheck(ctx, name)))
	}
	for {
		more, sent := a.deliver(ctx)
		a.finish(errors.Join(captured, sent))
		if sent == nil && more {
			sent = a.sleep(ctx, a.pause)
		}
		if sent != nil || !more {
			return errors.Join(captured, sent)
		}
	}
}

// Run reports until ctx ends or the hub refuses this device for good.
func (a *Agent) Run(ctx context.Context, interval time.Duration) error {
	release, err := a.prepare(ctx, interval)
	if err != nil {
		return err
	}
	defer release()
	var check *runningCheck
	ctx, stop := context.WithCancel(ctx)
	defer func() {
		stop()
		if check != nil {
			<-check.done // no probe may outlive the agent
		}
	}()
	// Devices that start together, for example after a power failure, spread out.
	if err := a.sleep(ctx, rand.N(min(interval, maxStartDelay))); err != nil {
		return nil
	}
	a.log.Printf("reporting every %s", interval)
	var nextCapture, nextSend time.Time
	// Each error stays in the status until the next attempt of its kind.
	var captured, sent error
	round := checkRound{next: len(a.Checks)}
	failures := 0
	for {
		if check != nil && check.over() {
			round.add(a.save(ctx, check))
			if check = nil; round.next == len(a.Checks) {
				round.finish(a.clock())
				if sent == nil {
					nextSend = a.clock()
				}
			}
		}
		now := a.clock()
		if !now.Before(nextCapture) {
			captured = a.capture(ctx)
			nextCapture = now.Add(jitter(interval))
			round.start(now, len(a.Checks))
		}
		if !now.Before(nextSend) {
			// One batch at a time, so a long backlog does not hold up observing.
			var more bool
			more, sent = a.deliver(ctx)
			switch {
			case sent != nil:
				failures++
				nextSend = a.clock().Add(a.delay(failures, sent))
			case more:
				failures, nextSend = 0, a.clock().Add(a.pause)
			default:
				failures, nextSend = 0, nextCapture
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		a.finish(errors.Join(captured, sent, round.last))
		var refused *RefusedError
		if errors.As(sent, &refused) {
			return refused
		}
		waiting := ctx
		if check == nil && round.next < len(a.Checks) {
			check = a.startCheck(ctx, a.Checks[round.next])
		}
		if check != nil {
			waiting = check.finished
		}
		wake := nextCapture
		if nextSend.Before(wake) {
			wake = nextSend
		}
		if a.sleep(waiting, wake.Sub(a.clock())) != nil && (check == nil || !check.over() || ctx.Err() != nil) {
			return nil
		}
	}
}

func jitter(d time.Duration) time.Duration { return d - d/10 + rand.N(d/5+1) }

// delay grows with each failure. The random share keeps devices apart when a
// hub comes back.
func (a *Agent) delay(failures int, err error) time.Duration {
	wait := min(a.retry<<min(failures-1, 10), maxRetry)
	wait = wait/2 + rand.N(wait/2+1)
	var answer *HubError
	if errors.As(err, &answer) {
		wait = max(wait, answer.RetryAfter+rand.N(answer.RetryAfter/10+1))
	}
	return wait
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(max(d, 0))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func (a *Agent) finish(err error) {
	a.report.UpdatedAt = a.Now().UTC()
	previous := a.report.LastError
	a.report.LastError = ""
	if err != nil {
		a.report.LastError = err.Error()
		if a.report.LastError != previous {
			a.log.Print(err)
		}
	} else if previous != "" {
		a.log.Print("reporting again")
	}
	if err := a.Store.write("status.json", a.report); err != nil {
		a.log.Printf("status was not saved: %v", err)
	}
}

func (a *Agent) capture(ctx context.Context) error {
	limited, cancel := context.WithTimeout(ctx, captureTimeout)
	defer cancel()
	observation, err := a.Capture(limited)
	if err == nil {
		err = a.Store.enqueue(ctx, observation, a.Now())
	}
	if err != nil {
		err = fmt.Errorf("observation: %w", err)
	}
	return err
}

// deliver sends the next batch, oldest first, and reports whether more waits.
func (a *Agent) deliver(ctx context.Context) (more bool, err error) {
	pair, err := a.connect()
	if err != nil {
		return false, err
	}
	if left := pair.Leaf.NotAfter.Sub(a.Now()); left <= 0 {
		return false, fmt.Errorf("the device certificate expired at %s; enroll again with a code from the hub made with --node", pair.Leaf.NotAfter.UTC().Format(time.RFC3339))
	} else if left < pair.Leaf.NotAfter.Sub(pair.Leaf.NotBefore)/3 && !a.clock().Before(a.nextRenewal) {
		// A failed renewal leaves a third of the lifetime for further attempts.
		if err := a.renew(ctx); err != nil {
			if refused(err) {
				return false, a.refuse(err)
			}
			a.log.Printf("certificate renewal: %v", err)
			a.nextRenewal = a.clock().Add(maxRetry)
		}
	}
	keys, err := a.Store.pending()
	if err != nil || len(keys) == 0 {
		return false, err
	}
	limit := hubapi.MaxBatch
	if a.singly > 0 {
		limit = 1
	}
	sent, err := a.sendBatch(ctx, keys[:min(len(keys), limit)])
	if invalidContent(err) {
		// One entry must not block all others. Find it by sending singly.
		if len(sent) > 1 {
			a.singly = len(sent)
			return true, nil
		}
		reason := err.Error()
		if isMeasurement(sent[0]) {
			reason = oldHub // it counts observations only and finds none
		}
		a.reject(reason)
		err = a.Store.queue().Remove(sent[0])
	}
	if refused(err) {
		return false, a.refuse(err)
	}
	if err != nil {
		return false, err
	}
	a.singly = max(a.singly-1, 0)
	left, err := a.Store.Queued()
	return left > 0, err
}

func refused(err error) bool {
	var answer *HubError
	return errors.As(err, &answer) && answer.Refused()
}

// refuse checks that the refusal was meant for the current certificate and not
// for one that a new enrollment replaced a moment ago.
func (a *Agent) refuse(err error) error {
	if current, readErr := a.Store.Credentials(); readErr == nil && current != a.used {
		return err
	}
	a.report.Refused = true
	return &RefusedError{Err: err}
}

func (a *Agent) reject(reason string) {
	a.report.Rejected++
	a.report.LastRejection = reason
	a.log.Printf("hub rejected an entry: %s", reason)
}

// connect reads the credentials every time, because enrollment is a separate
// process.
func (a *Agent) connect() (tls.Certificate, error) {
	credentials, err := a.Store.Credentials()
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := credentials.certificate()
	if err != nil || a.client != nil && credentials == a.used {
		return pair, err
	}
	authority, err := credentials.authority()
	if err != nil {
		return pair, err
	}
	if a.client != nil {
		a.client.CloseIdleConnections()
	}
	if a.used.Authority != "" && credentials.Authority != a.used.Authority {
		a.report.Clock = nil // it belongs to another hub
	}
	roots := x509.NewCertPool()
	roots.AddCert(authority)
	a.client = newClient(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}})
	a.used = credentials
	return pair, nil
}

func (a *Agent) renew(ctx context.Context) error {
	key, err := pki.NewKey()
	if err != nil {
		return err
	}
	request, err := pki.NewRequest(key)
	if err != nil {
		return err
	}
	var answer hubapi.RenewResponse
	if err := call(ctx, a.client, a.used.Hub, hubapi.PathRenew, hubapi.RenewRequest{Protocol: hubapi.Protocol, Request: request}, &answer); err != nil {
		return err
	}
	authority, err := a.used.authority()
	if err != nil {
		return err
	}
	next := a.used
	if next.Identity, err = checkedIdentity(key, answer.Certificate, authority, next.NodeID); err != nil {
		return err
	}
	if replaced, err := a.Store.replaceCredentials(ctx, a.used, next); err != nil || !replaced {
		return err
	}
	a.log.Print("device certificate renewed")
	_, err = a.connect()
	return err
}

// sendBatch returns the entries it tried to send. Confirmed and finally
// rejected ones leave the queue.
func (a *Agent) sendBatch(ctx context.Context, keys []records.Key) ([]records.Key, error) {
	queue := a.Store.queue()
	request := hubapi.ReportRequest{Protocol: hubapi.Protocol, IntervalSeconds: int(a.interval / time.Second)}
	var batch []records.Key
	size := 0
	for _, key := range keys {
		raw, err := records.Read[json.RawMessage](queue, key)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil && !errors.As(err, new(*port.DamagedError)) {
			return nil, err // may work next time, so the entry must stay
		}
		if err != nil {
			// A damaged entry can never be sent. Count it instead of stopping.
			a.reject("queued entry is damaged: " + key.ID)
			if err := queue.Remove(key); err != nil {
				return nil, err
			}
			continue
		}
		if size += len(raw); size > maxBatchBytes && len(batch) > 0 {
			break
		}
		batch = append(batch, key)
		if isMeasurement(key) {
			request.Measurements = append(request.Measurements, raw)
		} else {
			request.Observations = append(request.Observations, raw)
		}
	}
	if len(batch) == 0 {
		return nil, nil
	}
	started := time.Now()
	request.SentAt, request.Clock = a.Now().UTC(), a.report.Clock
	var answer hubapi.ReportResponse
	if err := call(ctx, a.client, a.used.Hub, hubapi.PathReport, request, &answer); err != nil {
		return batch, err
	}
	if !answer.ReceivedAt.IsZero() {
		clock := estimateClock(request.SentAt, time.Since(started), answer.ReceivedAt)
		a.report.Clock = &clock
	}
	results, err := resultsInOrder(batch, answer)
	if err != nil {
		return batch, err
	}
	for i, result := range results {
		switch result.Status {
		case hubapi.Stored, hubapi.Duplicate:
		case hubapi.Rejected:
			a.reject(printable(result.Reason))
		default:
			return batch, fmt.Errorf("hub sent an unknown result %q", result.Status)
		}
		if err := queue.Remove(batch[i]); err != nil {
			return batch, err
		}
	}
	now := a.Now().UTC()
	a.report.LastSuccessAt = &now
	return batch, nil
}
