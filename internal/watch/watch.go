// Package watch keeps the inventory current.
// A loop does one scan at startup and then one scan at each interval.
// Each scan gives one entry to a recorder, also when the scan fails.
// Two scans of one loop never run at the same time.
// The package makes no AWS call. The scanner makes the read-only calls.
package watch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/itstoni0/swale/internal/scan"
)

// These errors tell why Run refused the call.
var (
	ErrNilContext  = errors.New("context is nil")
	ErrInterval    = errors.New("interval is not more than zero")
	ErrNilClock    = errors.New("clock is nil")
	ErrNilScanner  = errors.New("scanner is nil")
	ErrNilRecorder = errors.New("recorder is nil")
)

// Clock gives the time and the waits of a loop.
// Tests use a fake clock, so that they do not sleep.
type Clock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// System is the clock of the operating system.
var System Clock = systemClock{}

// Scanner does one scan at the given time.
// A Scanner returns the summary and the error of the scan.
type Scanner func(context.Context, time.Time) (scan.Summary, error)

// Recorder writes the entry of one scan.
// An error from a Recorder stops the loop.
type Recorder func(Entry) error

// Entry is the result of one scan.
// Time is the start time of the scan in UTC.
// Error is empty when the scan completed without an error.
// Failed holds the names of the discoverers that failed.
// Project is the Google Cloud project of the scan.
// Read holds each resource type that the scan of the project read and wrote to the store without an error.
// Project and Read are empty for a scan of an AWS account.
type Entry struct {
	Time      time.Time      `json:"time"`
	Source    string         `json:"source,omitempty"`
	Counts    map[string]int `json:"counts"`
	Added     []string       `json:"added"`
	Changed   []string       `json:"changed"`
	Removed   []string       `json:"removed"`
	Unchanged int            `json:"unchanged"`
	Failed    []string       `json:"failed"`
	Error     string         `json:"error,omitempty"`
	Project   string         `json:"project,omitempty"`
	Read      []string       `json:"read,omitempty"`
}

// NewEntry makes the entry of the scan that started at when.
// NewEntry copies the summary, so that a later change to the summary does not change the entry.
func NewEntry(when time.Time, summary scan.Summary, err error) Entry {
	e := Entry{
		Time:      when.UTC(),
		Source:    summary.Source,
		Counts:    map[string]int{},
		Added:     append([]string{}, summary.Added...),
		Changed:   append([]string{}, summary.Changed...),
		Removed:   append([]string{}, summary.Removed...),
		Unchanged: summary.Unchanged,
		Failed:    append([]string{}, summary.Failed...),
	}
	maps.Copy(e.Counts, summary.Counts)
	if err != nil {
		e.Error = err.Error()
	}
	// Only the scope of a Google Cloud project has no Region.
	if summary.Scope.Region == "" {
		e.Project = summary.Scope.Account
		e.Read = append([]string{}, summary.Read...)
	}
	return e
}

// Loop does one scan at startup and then one scan at each interval.
// The schedule starts at the startup scan.
// When a scan takes more time than the interval, the loop skips the scans that were due during it.
type Loop struct {
	Interval time.Duration
	Clock    Clock
	Scan     Scanner
	Record   Recorder
}

// Run does the scans until ctx is done.
// A failed scan does not stop the loop.
// When ctx is done during a scan, the scan continues and Run records its result before it returns.
// The scan gets a context without the cancel signal of ctx, so that an interrupt does not stop a scan halfway.
// Run returns nil when ctx stops the loop.
// Run returns an error when the input is not valid or the recorder fails.
func (l Loop) Run(ctx context.Context) error {
	if err := l.ready(ctx); err != nil {
		return fmt.Errorf("watch: %w", err)
	}
	due := l.Clock.Now()
	for {
		if ctx.Err() != nil {
			return nil
		}
		when := l.Clock.Now()
		summary, err := l.Scan(context.WithoutCancel(ctx), when)
		if err := l.Record(NewEntry(when, summary, err)); err != nil {
			return fmt.Errorf("watch: record the scan of %s: %w", when.UTC().Format(time.RFC3339), err)
		}
		now := l.Clock.Now()
		due = l.next(due, now)
		select {
		case <-ctx.Done():
			return nil
		case <-l.Clock.After(due.Sub(now)):
		}
	}
}

// next returns the first due time after now.
// The due times are due plus a whole number of intervals.
func (l Loop) next(due, now time.Time) time.Time {
	due = due.Add(l.Interval)
	if due.After(now) {
		return due
	}
	missed := now.Sub(due)/l.Interval + 1
	return due.Add(missed * l.Interval)
}

// ready checks the input of Run.
func (l Loop) ready(ctx context.Context) error {
	switch {
	case ctx == nil:
		return ErrNilContext
	case l.Interval <= 0:
		return ErrInterval
	case l.Clock == nil:
		return ErrNilClock
	case l.Scan == nil:
		return ErrNilScanner
	case l.Record == nil:
		return ErrNilRecorder
	}
	return nil
}
