package watch_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/scan"
	"github.com/itstoni0/swale/internal/watch"
)

var start = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

// wait is one call to After on the fake clock.
type wait struct {
	d  time.Duration
	ch chan time.Time
}

// fakeClock is a manual clock.
// After sends each wait to the test, so that the test controls when a wait ends.
// The waits channel has a buffer, so that After does not block when the test does not read a wait.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits chan wait
}

func newClock() *fakeClock {
	return &fakeClock{now: start, waits: make(chan wait, 16)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.waits <- wait{d: d, ch: ch}
	return ch
}

// next receives the next wait, moves the clock to its end, and ends the wait.
func (c *fakeClock) next(t *testing.T) time.Duration {
	t.Helper()
	w := <-c.waits
	c.advance(w.d)
	w.ch <- c.Now()
	return w.d
}

// recorder keeps each entry and sends it to the test.
type recorder struct {
	entries chan watch.Entry
	err     error
}

func newRecorder() *recorder { return &recorder{entries: make(chan watch.Entry, 16)} }

func (r *recorder) record(e watch.Entry) error {
	r.entries <- e
	return r.err
}

// runLoop starts l and returns a channel that gets the result of Run.
func runLoop(ctx context.Context, l watch.Loop) <-chan error {
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	return done
}

func TestRunRejectsInvalidInput(t *testing.T) {
	ok := watch.Loop{
		Interval: time.Minute,
		Clock:    newClock(),
		Scan:     func(context.Context, time.Time) (scan.Summary, error) { return scan.Summary{}, nil },
		Record:   func(watch.Entry) error { return nil },
	}
	cases := []struct {
		name string
		ctx  context.Context
		edit func(*watch.Loop)
		want error
	}{
		{"nil context", nil, func(*watch.Loop) {}, watch.ErrNilContext},
		{"zero interval", t.Context(), func(l *watch.Loop) { l.Interval = 0 }, watch.ErrInterval},
		{"negative interval", t.Context(), func(l *watch.Loop) { l.Interval = -time.Second }, watch.ErrInterval},
		{"nil clock", t.Context(), func(l *watch.Loop) { l.Clock = nil }, watch.ErrNilClock},
		{"nil scanner", t.Context(), func(l *watch.Loop) { l.Scan = nil }, watch.ErrNilScanner},
		{"nil recorder", t.Context(), func(l *watch.Loop) { l.Record = nil }, watch.ErrNilRecorder},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := ok
			tc.edit(&l)
			if err := l.Run(tc.ctx); !errors.Is(err, tc.want) {
				t.Fatalf("Run = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRunScansAtStartupAndAtEachInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock, rec := newClock(), newRecorder()
	var times []time.Time
	l := watch.Loop{
		Interval: 10 * time.Minute,
		Clock:    clock,
		Scan: func(_ context.Context, when time.Time) (scan.Summary, error) {
			times = append(times, when)
			return scan.Summary{Source: "poll", Time: when, Counts: map[string]int{"aws_vpc": len(times)}, Added: []string{"aws_vpc/vpc-1"}}, nil
		},
		Record: rec.record,
	}
	done := runLoop(ctx, l)
	if e := <-rec.entries; !e.Time.Equal(start) || e.Counts["aws_vpc"] != 1 || e.Added[0] != "aws_vpc/vpc-1" {
		t.Fatalf("startup entry = %+v", e)
	}
	for i := 1; i <= 3; i++ {
		if d := clock.next(t); d != 10*time.Minute {
			t.Fatalf("wait %d = %v", i, d)
		}
		e := <-rec.entries
		if want := start.Add(time.Duration(i) * 10 * time.Minute); !e.Time.Equal(want) || e.Counts["aws_vpc"] != i+1 {
			t.Fatalf("entry %d = %+v, want time %v", i, e, want)
		}
	}
	<-clock.waits
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if len(times) != 4 {
		t.Fatalf("scans = %v", times)
	}
	select {
	case e := <-rec.entries:
		t.Fatalf("a scan ran after the interrupt: %+v", e)
	default:
	}
}

func TestRunKeepsTheScheduleWhenAScanTakesTime(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock, rec := newClock(), newRecorder()
	// Each scan takes the next duration on the fake clock.
	durations := []time.Duration{4 * time.Minute, 25 * time.Minute, 10 * time.Minute, 0}
	n := 0
	l := watch.Loop{
		Interval: 10 * time.Minute,
		Clock:    clock,
		Scan: func(_ context.Context, when time.Time) (scan.Summary, error) {
			clock.advance(durations[n])
			n++
			return scan.Summary{}, nil
		},
		Record: rec.record,
	}
	done := runLoop(ctx, l)
	<-rec.entries
	// The first scan ends at 4m. The next scan is due at 10m.
	if d := clock.next(t); d != 6*time.Minute {
		t.Fatalf("first wait = %v", d)
	}
	if e := <-rec.entries; !e.Time.Equal(start.Add(10 * time.Minute)) {
		t.Fatalf("second entry = %+v", e)
	}
	// The second scan ends at 35m. The loop skips the scans that were due at 20m and 30m.
	if d := clock.next(t); d != 5*time.Minute {
		t.Fatalf("second wait = %v", d)
	}
	if e := <-rec.entries; !e.Time.Equal(start.Add(40 * time.Minute)) {
		t.Fatalf("third entry = %+v", e)
	}
	// The third scan ends at 50m, which is the next due time. The loop skips it.
	if d := clock.next(t); d != 10*time.Minute {
		t.Fatalf("third wait = %v", d)
	}
	if e := <-rec.entries; !e.Time.Equal(start.Add(60 * time.Minute)) {
		t.Fatalf("fourth entry = %+v", e)
	}
	<-clock.waits
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func TestRunRecordsAFailedScanAndContinues(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock, rec := newClock(), newRecorder()
	boom := errors.New("scan: source s3: access denied")
	calls := 0
	l := watch.Loop{
		Interval: time.Minute,
		Clock:    clock,
		Scan: func(_ context.Context, when time.Time) (scan.Summary, error) {
			calls++
			switch calls {
			case 1:
				// The scan could not start, so the summary is empty.
				return scan.Summary{}, errors.New("no AWS Region")
			case 2:
				return scan.Summary{Source: "poll", Time: when, Counts: map[string]int{"aws_vpc": 1}, Failed: []string{"s3"}}, boom
			}
			return scan.Summary{Source: "poll", Time: when}, nil
		},
		Record: rec.record,
	}
	done := runLoop(ctx, l)
	e := <-rec.entries
	if e.Error != "no AWS Region" || !e.Time.Equal(start) || e.Source != "" {
		t.Fatalf("first entry = %+v", e)
	}
	if e.Counts == nil || e.Added == nil || e.Changed == nil || e.Removed == nil || e.Failed == nil {
		t.Fatalf("first entry has a nil field: %+v", e)
	}
	clock.next(t)
	e = <-rec.entries
	if e.Error != boom.Error() || len(e.Failed) != 1 || e.Failed[0] != "s3" || e.Counts["aws_vpc"] != 1 {
		t.Fatalf("second entry = %+v", e)
	}
	clock.next(t)
	if e = <-rec.entries; e.Error != "" || e.Source != "poll" {
		t.Fatalf("third entry = %+v", e)
	}
	<-clock.waits
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func TestInterruptDuringAScanWritesItsResult(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock, rec := newClock(), newRecorder()
	started, release := make(chan struct{}), make(chan struct{})
	calls := 0
	l := watch.Loop{
		Interval: time.Minute,
		Clock:    clock,
		Scan: func(scanCtx context.Context, when time.Time) (scan.Summary, error) {
			calls++
			close(started)
			<-release
			if err := scanCtx.Err(); err != nil {
				t.Errorf("the interrupt canceled the current scan: %v", err)
			}
			return scan.Summary{Source: "poll", Time: when, Added: []string{"aws_vpc/vpc-1"}}, nil
		},
		Record: rec.record,
	}
	done := runLoop(ctx, l)
	<-started
	cancel()
	close(release)
	if e := <-rec.entries; len(e.Added) != 1 {
		t.Fatalf("entry = %+v", e)
	}
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if calls != 1 {
		t.Fatalf("scans = %d", calls)
	}
}

func TestInterruptBeforeTheFirstScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l := watch.Loop{
		Interval: time.Minute,
		Clock:    newClock(),
		Scan: func(context.Context, time.Time) (scan.Summary, error) {
			t.Fatal("a scan ran after the interrupt")
			return scan.Summary{}, nil
		},
		Record: func(watch.Entry) error { return nil },
	}
	if err := l.Run(ctx); err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func TestRunStopsWhenTheRecordFails(t *testing.T) {
	rec := newRecorder()
	rec.err = errors.New("disk full")
	l := watch.Loop{
		Interval: time.Minute,
		Clock:    newClock(),
		Scan:     func(context.Context, time.Time) (scan.Summary, error) { return scan.Summary{}, nil },
		Record:   rec.record,
	}
	err := l.Run(t.Context())
	if !errors.Is(err, rec.err) || !strings.Contains(err.Error(), "record the scan") {
		t.Fatalf("Run = %v", err)
	}
}

func TestNewEntryCopiesTheSummary(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("x", 3600))
	s := scan.Summary{
		Source: "poll", Time: when, Counts: map[string]int{"aws_vpc": 2},
		Added: []string{"a"}, Changed: []string{"c"}, Removed: []string{"r"}, Unchanged: 3, Failed: []string{"f"},
	}
	e := watch.NewEntry(when, s, nil)
	if !e.Time.Equal(when) || e.Time.Location() != time.UTC || e.Source != "poll" || e.Counts["aws_vpc"] != 2 ||
		e.Added[0] != "a" || e.Changed[0] != "c" || e.Removed[0] != "r" || e.Unchanged != 3 || e.Failed[0] != "f" || e.Error != "" {
		t.Fatalf("entry = %+v", e)
	}
	s.Added[0] = "changed"
	s.Counts["aws_vpc"] = 9
	if e.Added[0] != "a" || e.Counts["aws_vpc"] != 2 {
		t.Fatalf("the entry shares memory with the summary: %+v", e)
	}
}

func TestSystemClock(t *testing.T) {
	before := time.Now()
	if now := watch.System.Now(); now.Before(before) {
		t.Fatalf("Now = %v, before %v", now, before)
	}
	<-watch.System.After(0)
}
