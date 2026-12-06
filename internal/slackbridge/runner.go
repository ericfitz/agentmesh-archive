package slackbridge

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ericfitz/agentmesh/internal/slackapi"
)

const (
	// LockName is the Store lock the one bridge runner holds (not the
	// "bridge-create:" prefix of Create's lock).
	LockName = "slack-bridge"

	// releaseTimeout bounds the lock release at shutdown.
	releaseTimeout = 5 * time.Second
	// drainPoll is how often the drain loop runs without a hint.
	drainPoll = 5 * time.Second
	// eventQueue is the buffer between the socket handler and the worker; an
	// event that finds it full is dropped and a catch-up is requested.
	eventQueue = 1024
)

// socketRetryMax caps the wait between Socket Mode connection attempts.
const socketRetryMax = 15 * time.Minute

// retryDelay is the requeue delay before attempt (1-based): base doubling,
// capped at requeueMax without ever shifting past it.
func retryDelay(base time.Duration, attempt int) time.Duration {
	return backoff(base, attempt, requeueMax)
}

// backoff is base doubling per attempt (1-based), capped at limit without
// ever shifting past it.
func backoff(base time.Duration, attempt int, limit time.Duration) time.Duration {
	d := base
	for i := 1; i < attempt; i++ {
		if d >= limit/2 {
			return limit
		}
		d *= 2
	}
	return min(d, limit)
}

// socketLoop runs the Socket Mode connection until ctx ends. After each
// return of run it waits base * 2^(n-1), capped at socketRetryMax, where n
// counts the consecutive attempts that never connected; an attempt that
// reached EventConnected (run calls connected) resets n, so the first wait
// after a dropped connection is base. A failure is logged once per attempt.
// wait is sleep outside tests.
func socketLoop(ctx context.Context, base time.Duration, log *slog.Logger,
	run func(ctx context.Context, connected func()) error,
	wait func(context.Context, time.Duration) error,
) {
	failures := 0
	for ctx.Err() == nil {
		var ok atomic.Bool
		err := run(ctx, func() { ok.Store(true) })
		if ctx.Err() != nil {
			return
		}
		if ok.Load() {
			failures = 0
		}
		failures++
		d := backoff(base, failures, socketRetryMax)
		if err != nil {
			log.Warn("slack bridge: socket failed", "err", err, "retry_in", d)
		}
		if wait(ctx, d) != nil {
			return
		}
	}
}

// Run is the bridge runner (spec 5.2). It first retries AuthTest every
// LockRenew until Slack answers, then every LockRenew calls TryLock on
// "slack-bridge" for 3*LockRenew with the Core's Owner. On gaining the lock
// it starts the Socket Mode connection, the worker (Slack-to-bus work, serial:
// events, the catch-up after each connect and the retries), the drain loop
// (woken by notifier hints for bridged channels and every 5 s) and the
// lifecycle loop (every LifecycleInterval, with a catch-up request); on losing
// the lock, or on a TryLock error, it stops all four before the next renew; on
// return it releases the lock. It returns nil when ctx ends.
//
// State (Definition of Done D): a second runner over the same store never
// gets the lock while the first renews it, so at most one Socket Mode
// connection exists. A runner killed without Unlock loses its Postgres
// session lock at once; the taker catches up
// (before its first drain, and again on every connect) and drains from the
// acked mark, posting each unacked message once. An overlap during takeover
// is bounded by the lease; the map-row check in Drain keeps the second
// runner from double counting. A post that succeeded before a crash and
// before its map row is repaired by catch-up through the message metadata
// when Slack keeps it; otherwise that one message is posted again. Losing the
// lock keeps this process's memory of posts not yet recorded (Drain, State):
// if the same process regains the lock it finishes them instead of posting
// again, and any other replica never sees that memory.
func (s *Service) Run(ctx context.Context) error {
	for {
		if _, ok := s.Self(); ok {
			break
		}
		if err := sleep(ctx, s.cfg.LockRenew); err != nil {
			return nil
		}
		if err := s.authenticate(ctx); err != nil {
			s.log.Warn("slack bridge: auth.test failed; the bridge is not ready", "err", err)
		}
	}

	var rs *runSession
	defer func() {
		if rs != nil {
			rs.stop()
		}
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		if err := s.core.Store.Unlock(rctx, LockName, s.core.Owner); err != nil {
			s.log.Error("slack bridge: lock release failed", "err", err)
		}
	}()
	renew := time.NewTicker(s.cfg.LockRenew)
	defer renew.Stop()
	for {
		now := s.core.NowMs()
		// The attempt is not cut short by ctx ending: a Postgres TryLock that
		// fails on a canceled context discards the pinned session, and the
		// lock then ends only when the backend notices the disconnect, after
		// Run has returned (issue #110). Bounded, so a store that does not
		// answer cannot hold the shutdown.
		actx, acancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		held, err := s.core.Store.TryLock(actx, LockName, s.core.Owner, now, now+3*s.cfg.LockRenew.Milliseconds())
		acancel()
		if err != nil && ctx.Err() == nil {
			s.log.Warn("slack bridge: lock attempt failed", "err", err)
		}
		switch {
		case err != nil || !held:
			if rs != nil {
				s.log.Warn("slack bridge: runner stopped; the lock is not held")
				rs.stop()
				rs = nil
			}
		case rs == nil && ctx.Err() == nil:
			s.log.Info("slack bridge: runner started")
			rs = s.startSession(ctx)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-renew.C:
		}
	}
}

// runSession is the goroutines of one lock tenure.
type runSession struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (r *runSession) stop() {
	r.cancel()
	r.wg.Wait()
}

func (s *Service) startSession(parent context.Context) *runSession {
	ctx, cancel := context.WithCancel(parent)
	rs := &runSession{cancel: cancel}
	events := make(chan slackapi.Event, eventQueue)
	catchup := make(chan struct{}, 1)
	request := func() {
		select {
		case catchup <- struct{}{}:
		default:
		}
	}
	hints, cancelHints := s.core.Notifier().Subscribe()
	canvasHints, cancelCanvasHints := s.core.Notifier().Subscribe()
	s.canvas.reset()

	rs.wg.Add(5)
	go func() { // the socket: hands events to the worker, never blocks on them
		defer rs.wg.Done()
		socketLoop(ctx, s.cfg.RetryBase, s.log, func(ctx context.Context, connected func()) error {
			return s.sc.RunSocket(ctx, func(_ context.Context, ev slackapi.Event) {
				if ev.Kind == slackapi.EventConnected {
					connected()
					s.markConnected()
				}
				select {
				case events <- ev:
				default:
					s.log.Warn("slack bridge: event queue full; catch-up requested", "kind", string(ev.Kind))
					if ev.Kind == slackapi.EventMemberLeft {
						s.markConnected() // the next lifecycle pass rechecks every done scope
					}
					request()
				}
			})
		}, sleep)
	}()
	go func() { defer rs.wg.Done(); s.worker(ctx, events, catchup) }()
	go func() { // bus to Slack
		defer rs.wg.Done()
		defer cancelHints()
		// Catch-up first: it repairs the map row of a post whose row a crash
		// lost, so the drain does not post it again.
		if err := s.CatchUp(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("slack bridge: catch-up failed", "err", err)
		}
		poll := time.NewTicker(drainPoll)
		defer poll.Stop()
		for {
			if err := s.Drain(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("slack bridge: drain failed", "err", err)
			}
			for woke := false; !woke; {
				select {
				case <-ctx.Done():
					return
				case <-poll.C:
					woke = true
				case h, ok := <-hints:
					woke = ok && s.isBridged(h.ChannelID)
				}
			}
		}
	}()
	go func() {
		defer rs.wg.Done()
		t := time.NewTicker(s.cfg.LifecycleInterval)
		defer t.Stop()
		for {
			if err := s.Lifecycle(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("slack bridge: lifecycle failed", "err", err)
			}
			s.canvas.markAll() // the lease and status clocks have no hint
			request()          // a message whose retries ran out waits for no reconnect
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() { // the scope canvas: its own timeouts, never blocks bridging
		defer rs.wg.Done()
		defer cancelCanvasHints()
		if !s.cfg.CanvasEnabled {
			return
		}
		s.canvas.run(ctx, canvasHints)
	}()
	return rs
}

// retry is an inbound event waiting for its next attempt.
type retry struct {
	ev      slackapi.Event
	attempt int // the attempt about to run, 1-based
	due     time.Time
}

// worker is the one goroutine of Slack-to-bus work: socket events, the
// catch-up after each connect and on request, and the retries of events that
// hit a transient failure. It owns the retry timers, so none outlives it.
func (s *Service) worker(ctx context.Context, events <-chan slackapi.Event, catchup <-chan struct{}) {
	var pending []retry
	schedule := func(ev slackapi.Event, attempt int) {
		if attempt > requeueAttempts {
			s.log.Warn("slack message left to the next catch-up", "slack_user", ev.Message.User, "slack_channel", ev.Channel)
			return
		}
		pending = append(pending, retry{ev, attempt, time.Now().Add(retryDelay(s.cfg.RetryBase, attempt))})
	}
	runCatchUp := func() {
		if err := s.CatchUp(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("slack bridge: catch-up failed", "err", err)
		}
	}
	for {
		var due <-chan time.Time
		var timer *time.Timer
		if len(pending) > 0 {
			timer = time.NewTimer(time.Until(slices.MinFunc(pending, func(a, b retry) int { return a.due.Compare(b.due) }).due))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case ev := <-events:
			if ev.Kind == slackapi.EventConnected {
				runCatchUp()
			} else if s.Dispatch(ctx, ev) {
				schedule(ev, 1)
			}
		case <-catchup:
			runCatchUp()
		case <-due:
			now := time.Now()
			ready := slices.DeleteFunc(slices.Clone(pending), func(r retry) bool { return r.due.After(now) })
			pending = slices.DeleteFunc(pending, func(r retry) bool { return !r.due.After(now) })
			for _, r := range ready {
				if ctx.Err() != nil {
					return // the timer has fired
				}
				if s.ProcessEvent(ctx, r.ev) == OutcomeRetry {
					schedule(r.ev, r.attempt+1)
				}
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
