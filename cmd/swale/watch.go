package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/itstoni0/swale/internal/scan"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// scanLock makes sure that two scans in this process never run at the same time.
// The discover operation and the refresh loop share the lock.
var scanLock sync.Mutex

// clock is the clock of the refresh loop.
// Tests replace it with a fake clock.
var clock watch.Clock = watch.System

// intervalFlag adds the scan interval flag of op to fs.
// watch has -interval. mcp has -refresh. The other operations have no interval.
func intervalFlag(fs *flag.FlagSet, op string) *time.Duration {
	interval := new(time.Duration)
	switch op {
	case "watch":
		fs.DurationVar(interval, "interval", 0, "time from the start of one scan to the start of the next scan, for example 15m")
	case "mcp":
		fs.DurationVar(interval, "refresh", 0, "time from the start of one background scan to the start of the next scan; 0 turns off the refresh")
	}
	return interval
}

// watch does one scan at startup and then one scan at each interval until ctx is done.
// watch writes each scan log entry to out as one JSON line.
func (w workspace) watch(ctx context.Context, interval time.Duration, out io.Writer) error {
	if interval <= 0 {
		return errors.New("-interval must be more than zero, for example -interval 15m")
	}
	return w.refresh(ctx, interval, out)
}

// serve runs the MCP server over t.
// When refresh is more than zero, a refresh loop keeps the inventory current while the server runs.
// When the refresh loop fails, the server stops and serve returns the loop error.
// When the server stops, the current scan writes its result before serve returns.
func (w workspace) serve(ctx context.Context, t mcp.Transport, refresh time.Duration) error {
	if refresh < 0 {
		return errors.New("-refresh must not be less than zero")
	}
	if refresh == 0 {
		return w.server().Run(ctx, t)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	loopErr := make(chan error, 1)
	go func() {
		// The loop returns only when ctx is done or when the loop fails.
		// In both cases the server must stop.
		err := w.refresh(ctx, refresh, nil)
		cancel()
		loopErr <- err
	}()
	err := w.server().Run(ctx, t)
	cancel()
	if lerr := <-loopErr; lerr != nil {
		return lerr
	}
	return err
}

// refresh runs the refresh loop until ctx is done.
// Each scan appends one entry to the scan log in the output directory.
// When out is not nil, refresh also writes each entry to out as one JSON line.
func (w workspace) refresh(ctx context.Context, interval time.Duration, out io.Writer) error {
	// A failed scan can stop before it creates the store.
	// Create the output directory first, so that the scan log can record that scan.
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return fmt.Errorf("create the output directory: %w", err)
	}
	store, log := filepath.Join(w.dir, storeDir), filepath.Join(w.dir, watch.LogFile)
	return watch.Loop{
		Interval: interval,
		Clock:    clock,
		Scan: func(ctx context.Context, when time.Time) (scan.Summary, error) {
			return w.scan(ctx, store, when)
		},
		Record: func(e watch.Entry) error {
			if err := watch.Append(log, e); err != nil {
				return err
			}
			if out == nil {
				return nil
			}
			return json.NewEncoder(out).Encode(e)
		},
	}.Run(ctx)
}
