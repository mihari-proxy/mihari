package traffic

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
	"github.com/mihari-proxy/mihari/internal/platform"
)

// ErrCoreStopped indicates an expected sampling gap while the managed core is idle.
var ErrCoreStopped = errors.New("managed core stopped")

// Options binds the collector to its daemon-owned policy, core and process lookup.
type Options struct {
	Path        string
	Preferences func() protocol.TrafficPreferences
	Sample      func(context.Context) (Scope, mihomo.Connections, error)
	Resolve     func(context.Context, []platform.TrafficProcessRequest) map[string]platform.TrafficProcessMatch
	Report      func(context.Context, string, error)
}

// Service serializes samples, SQLite transactions and history queries.
type Service struct {
	options  Options
	changed  chan struct{}
	queries  chan queryRequest
	done     chan struct{}
	epoch    atomic.Uint64
	lastStop atomic.Pointer[time.Time]
}
type queryRequest struct{ run func(*collector) }
type sample struct {
	scope    Scope
	data     mihomo.Connections
	err      error
	epoch    uint64
	finished time.Time
}
type identified struct {
	interrupted bool
	requests    []platform.TrafficProcessRequest
	result      map[string]platform.TrafficProcessMatch
}
type writeBatch struct {
	id string
	batch
}
type collector struct {
	appliedStop    *time.Time
	retentionFloor int64 // Earliest minute allowed by the most recent pruning pass.
	*Service
	policy                                            protocol.TrafficPreferences
	db                                                *history
	a                                                 accounting
	pending                                           batch
	writes                                            []writeBatch
	sampleOut                                         chan sample
	identified                                        chan identified
	lookupBusy                                        bool
	sampleCancel                                      context.CancelFunc
	workers                                           sync.WaitGroup
	ticker                                            *time.Ticker
	ticks                                             <-chan time.Time
	seen, lastFinish, interrupted, stopped, lastPrune time.Time
	saveError, sampleError                            string
}

// New creates an idle collector. Run owns its goroutines and database handle.
func New(opts Options) *Service {
	return &Service{options: opts, changed: make(chan struct{}, 1), queries: make(chan queryRequest), done: make(chan struct{})}
}

// Changed wakes policy reconciliation and invalidates in-flight samples.
func (s *Service) Changed() {
	if !s.options.Preferences().Enabled {
		now := time.Now()
		s.lastStop.Store(&now)
		s.epoch.Add(1)
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Query reads a consistent view including observed minutes awaiting batch commit.
func (s *Service) Query(ctx context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	q, err := validate(q)
	if err != nil {
		return protocol.TrafficReport{}, err
	}
	type answer struct {
		report protocol.TrafficReport
		err    error
	}
	result := make(chan answer, 1)
	call := queryRequest{run: func(c *collector) { r, err := c.query(ctx, q); result <- answer{r, err} }}
	select {
	case <-ctx.Done():
		return protocol.TrafficReport{}, ctx.Err()
	case <-s.done:
		return protocol.TrafficReport{}, errors.New("traffic collector stopped")
	case s.queries <- call:
	}
	select {
	case <-ctx.Done():
		return protocol.TrafficReport{}, ctx.Err()
	case <-s.done:
		return protocol.TrafficReport{}, errors.New("traffic collector stopped")
	case r := <-result:
		return r.report, r.err
	}
}

func (c *collector) open(create bool) error {
	if c.db != nil {
		return nil
	}
	if !create {
		if _, err := os.Stat(c.options.Path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
	}
	h, err := openHistory(c.options.Path)
	if err != nil {
		return err
	}
	var seen int64
	if err = h.db.QueryRow("SELECT seen FROM progress WHERE id=1").Scan(&seen); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return errors.Join(err, h.db.Close())
	}
	if c.seen.IsZero() && seen > 0 {
		c.seen = time.Unix(0, seen)
		c.interrupted = c.seen
		if !c.policy.Enabled {
			c.stopped = c.seen
		}
	}
	c.db = h
	return nil
}

func (c *collector) query(ctx context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	out := protocol.TrafficReport{Schema: "mihari/v1", Enabled: c.options.Preferences().Enabled, LastSample: c.seen, SaveError: c.saveError, SampleError: c.sampleError}
	hasPending := len(c.writes) > 0 || !c.pending.Seen.IsZero() || len(c.pending.Resolved) > 0
	if err := c.open(hasPending); err != nil {
		return out, err
	}
	if c.db == nil {
		return out, nil
	}
	overlays := make([]batch, 0, len(c.writes)+2)
	for _, b := range c.writes {
		overlays = append(overlays, b.batch)
	}
	overlays = append(overlays, c.pending)
	if !c.interrupted.IsZero() {
		overlays = append(overlays, batch{Gaps: []gap{makeGap(c.interrupted, time.Now(), !c.stopped.IsZero())}})
	}
	history, err := c.db.report(ctx, q, overlays...)
	if err != nil {
		return out, err
	}
	history.Enabled = out.Enabled
	history.SaveError = out.SaveError
	history.SampleError = out.SampleError
	if c.seen.After(history.LastSample) {
		history.LastSample = c.seen
	}
	return history, nil
}
func makeGap(start, end time.Time, stopped bool) gap {
	return gap{start.Truncate(time.Minute).Unix(), end.Truncate(time.Minute).Unix(), stopped}
}

func (c *collector) notify(ctx context.Context, op string, err error) {
	if err != nil && c.options.Report != nil && ctx.Err() == nil {
		c.options.Report(ctx, op, err)
	}
}

func (c *collector) flush(ctx context.Context, now time.Time) {
	c.prune(ctx, now, false)
	b := c.pending
	if len(b.Facts)+len(b.Core)+len(b.Resolved)+len(b.Gaps) > 0 {
		c.writes = append(c.writes, writeBatch{rand.Text(), b})
		c.pending = newBatch()
	}
	if len(c.writes) == 0 {
		return
	}
	// Keep at most five failed minutes. Preserve the extent of any evicted data for the report.
	if len(c.writes) > 5 {
		dropped := c.writes[0]
		first, last := int64(0), int64(0)
		include := func(m int64) {
			if first == 0 || m < first {
				first = m
			}
			if m > last {
				last = m
			}
		}
		for m := range dropped.Core {
			include(m)
		}
		for k := range dropped.Facts {
			include(k.Minute)
		}
		for _, g := range dropped.Gaps {
			include(g.Start)
			include(g.End)
		}
		c.writes[0] = writeBatch{}
		c.writes = c.writes[1:]
		if first != 0 {
			c.writes[0].Gaps = append(c.writes[0].Gaps, gap{first, last, false})
		}
		// A confirmed instance can still repair already durable rows after storage recovers.
		for key, id := range dropped.Resolved {
			c.writes[0].Resolved[key] = id
		}
	}
	err := c.open(true)
	for err == nil && len(c.writes) > 0 {
		w := c.writes[0]
		err = c.db.save(ctx, w.id, w.batch, now)
		if err == nil {
			c.writes[0] = writeBatch{}
			c.writes = c.writes[1:]
		}
	}
	if err != nil {
		c.saveError = "History save failed"
		c.notify(ctx, "history.save", err)
	} else {
		c.saveError = ""
	}
}

func (c *collector) prune(ctx context.Context, now time.Time, force bool) {
	if !force && !c.lastPrune.IsZero() && c.lastPrune.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return
	}
	cutoff := retentionCutoff(now, c.policy.RetentionDays)
	c.retentionFloor = cutoff
	c.pending.discardBefore(cutoff)
	for i := range c.writes {
		c.writes[i].discardBefore(cutoff)
	}
	if err := c.open(false); err != nil {
		c.notify(ctx, "history.open", err)
		return
	}
	if !c.interrupted.IsZero() && c.interrupted.Unix() < cutoff {
		c.interrupted = time.Unix(cutoff, 0)
	}
	if c.db != nil {
		if err := c.db.prune(ctx, now, c.policy.RetentionDays); err != nil {
			c.notify(ctx, "history.prune", err)
			return
		}
	}
	c.lastPrune = now
}
func (c *collector) startSample(ctx context.Context) {
	if c.sampleCancel != nil || !c.policy.Enabled {
		return
	}
	child, cancel := context.WithCancel(ctx)
	c.sampleCancel = cancel
	epoch := c.epoch.Load()
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		scope, data, err := c.options.Sample(child)
		c.sampleOut <- sample{scope, data, err, epoch, time.Now()}
	}()
}

func (c *collector) startLookup(ctx context.Context) {
	if c.lookupBusy {
		return
	}
	group := c.a.identities.take(128)
	if len(group) == 0 {
		return
	}
	c.lookupBusy = true
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		limit, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var ids map[string]platform.TrafficProcessMatch
		if c.options.Resolve != nil {
			ids = c.options.Resolve(limit, group)
		}
		c.identified <- identified{requests: group, result: ids, interrupted: limit.Err() != nil}
	}()
}

func (c *collector) applyPolicy(ctx context.Context, now time.Time) {
	old := c.policy
	c.policy = c.options.Preferences()
	stop := c.lastStop.Load()
	stoppedSinceReconcile := stop != nil && stop != c.appliedStop
	c.appliedStop = stop
	if old.Enabled && (!c.policy.Enabled || stoppedSinceReconcile) {
		if c.sampleCancel != nil {
			c.sampleCancel()
		}
		at := now
		if stop != nil {
			at = *stop
		}
		if !c.interrupted.IsZero() && c.stopped.IsZero() {
			c.pending.Gaps = append(c.pending.Gaps, makeGap(c.interrupted, at, false))
		}
		c.interrupted = at
		c.stopped = at
		c.a.last = time.Time{}
		c.a.previous = nil
		c.flush(ctx, now)
	}
	if old.Enabled != c.policy.Enabled || old.IntervalSeconds != c.policy.IntervalSeconds {
		if c.ticker != nil {
			c.ticker.Stop()
			c.ticker = nil
			c.ticks = nil
		}
		if c.policy.Enabled {
			c.ticker = time.NewTicker(time.Duration(c.policy.IntervalSeconds) * time.Second)
			c.ticks = c.ticker.C
			c.startSample(ctx)
		}
	}
	c.prune(ctx, now, old.RetentionDays != c.policy.RetentionDays)
	if !c.policy.Enabled && c.interrupted.IsZero() && !c.seen.IsZero() {
		c.interrupted = c.seen
		c.stopped = c.seen
	}
}

func (c *collector) accept(ctx context.Context, s sample) {
	c.sampleCancel()
	c.sampleCancel = nil
	c.lastFinish = s.finished
	if s.epoch != c.epoch.Load() || !c.options.Preferences().Enabled {
		return
	}
	if s.err != nil {
		c.sampleError = "Connection snapshot unavailable"
		if errors.Is(s.err, mihomo.ErrStatisticsTooLarge) {
			c.sampleError = "Connection snapshot exceeds 1024 MiB"
		}
		if errors.Is(s.err, ErrCoreStopped) {
			c.sampleError = "Core stopped"
		} else {
			c.notify(ctx, "history.sample", s.err)
		}
		if c.interrupted.IsZero() {
			c.interrupted = c.seen
			if c.interrupted.IsZero() {
				c.interrupted = s.finished
			}
			if c.interrupted.Unix() < c.retentionFloor {
				c.interrupted = time.Unix(c.retentionFloor, 0)
			}
		}
		c.a.last = time.Time{}
		c.a.previous = nil
		return
	}
	at := s.scope.ObservedAt
	if at.IsZero() {
		at = s.finished
	}
	// A snapshot can finish enrichment after the new day has already been pruned.
	// Its deltas, or closures referring to an older baseline, must respect that cutoff.
	previous := c.a.last
	if !c.interrupted.IsZero() {
		g := makeGap(c.interrupted, at, !c.stopped.IsZero())
		g.Start = max(g.Start, c.retentionFloor)
		if g.Start <= g.End {
			c.pending.Gaps = append(c.pending.Gaps, g)
		}
		c.interrupted = time.Time{}
		c.stopped = time.Time{}
	}
	c.sampleError = ""
	c.seen = at
	c.a.observe(at, s.scope, s.data, &c.pending)
	if at.Unix() < c.retentionFloor || (!previous.IsZero() && previous.Unix() < c.retentionFloor) {
		c.pending.discardBefore(c.retentionFloor)
	}
	c.startLookup(ctx)
}

func (c *collector) shutdown(ctx context.Context) {
	if c.ticker != nil {
		c.ticker.Stop()
	}
	if c.sampleCancel != nil {
		c.sampleCancel()
	}
	c.workers.Wait()
	if c.lookupBusy {
		r := <-c.identified
		c.a.identities.finish(r.requests, r.result, r.interrupted, &c.pending)
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// Persist every observation accepted by the run loop, including any outstanding attribution.
	c.flush(cleanup, time.Now())
	for group := c.a.identities.take(128); len(group) > 0; group = c.a.identities.take(128) {
		var result map[string]platform.TrafficProcessMatch
		if c.options.Resolve != nil {
			result = c.options.Resolve(cleanup, group)
		}
		c.a.identities.finish(group, result, false, &c.pending)
	}
	final, cancelFinal := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelFinal()
	c.flush(final, time.Now())
	if c.db != nil {
		c.notify(final, "history.close", c.db.db.Close())
	}
}

// Run owns collection until cancellation. One goroutine serializes all accounting changes.
func (s *Service) Run(ctx context.Context) {
	defer close(s.done)
	c := collector{Service: s, pending: newBatch(), sampleOut: make(chan sample, 1), identified: make(chan identified, 1)}
	defer c.shutdown(ctx)
	c.applyPolicy(ctx, time.Now())
	timer := time.NewTimer(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.changed:
			c.applyPolicy(ctx, time.Now())
		case tick := <-c.ticks:
			if tick.After(c.lastFinish) {
				c.startSample(ctx)
			}
		case data := <-c.sampleOut:
			c.accept(ctx, data)
		case r := <-c.identified:
			c.lookupBusy = false
			c.a.identities.finish(r.requests, r.result, r.interrupted, &c.pending)
			c.startLookup(ctx)
			if !c.policy.Enabled && !c.lookupBusy {
				c.flush(ctx, time.Now())
			}
		case request := <-s.queries:
			request.run(&c)
		case <-timer.C:
			now := time.Now()
			c.flush(ctx, now)
			c.prune(ctx, now, false)
			timer.Reset(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
		}
	}
}
