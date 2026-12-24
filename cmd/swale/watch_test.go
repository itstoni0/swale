package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/scan"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var watchStart = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

// pending is one call to After on the fake clock.
type pending struct {
	d  time.Duration
	ch chan time.Time
}

// fakeClock is a manual clock.
// After sends each wait to the test, so that the test controls when a wait ends.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits chan pending
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.waits <- pending{d: d, ch: ch}
	return ch
}

// next waits until the loop waits, moves the clock to the end of that wait, and ends the wait.
func (c *fakeClock) next(t *testing.T, want time.Duration) {
	t.Helper()
	p := <-c.waits
	if p.d != want {
		t.Fatalf("wait = %v, want %v", p.d, want)
	}
	c.mu.Lock()
	c.now = c.now.Add(p.d)
	c.mu.Unlock()
	p.ch <- c.Now()
}

// useFakeClock replaces the clock of the refresh loop until the test ends.
func useFakeClock(t *testing.T) *fakeClock {
	t.Helper()
	c := &fakeClock{now: watchStart, waits: make(chan pending, 16)}
	orig := clock
	clock = c
	t.Cleanup(func() { clock = orig })
	return c
}

// fakeScan makes a scan run offline with the given sources.
func fakeScan(t *testing.T, repo string) {
	t.Helper()
	origSources, origCaller := sources, callerOf
	t.Cleanup(func() { sources, callerOf = origSources, origCaller })
	offlineAWS(t)
	fakeTerragrunt(t, repo)
	callerOf = func(context.Context, *awsread.Session) (awsread.Caller, error) {
		return awsread.Caller{AccountID: "000000000000", Region: "us-east-1"}, nil
	}
}

// readLog reads each entry of the scan log in dir.
func readLog(t *testing.T, dir string) []watch.Entry {
	t.Helper()
	file, err := os.Open(filepath.Join(dir, watch.LogFile))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []watch.Entry
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var e watch.Entry
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			t.Fatalf("line %q: %v", lines.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

// syncBuffer is a buffer that two goroutines can use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestWatchFlags(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	for _, args := range [][]string{
		{"watch", "-dir", dir},
		{"watch", "-dir", dir, "-interval", "0s"},
		{"watch", "-dir", dir, "-interval", "-1m"},
		{"watch", "-dir", dir, "-interval", "soon"},
		{"mcp", "-dir", dir, "-refresh", "-1m"},
		{"discover", "-dir", dir, "-interval", "1m"},
		{"report", "-dir", dir, "-refresh", "1m"},
	} {
		if err := run(ctx, args, io.Discard); err == nil {
			t.Fatalf("%v: accepted", args)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, watch.LogFile)); !os.IsNotExist(err) {
		t.Fatalf("an invalid flag wrote a scan log: %v", err)
	}
}

func TestWatchScansAtEachInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	repo, dir := t.TempDir(), filepath.Join(t.TempDir(), "new")
	fakeScan(t, repo)
	c := useFakeClock(t)
	failure := errors.New("fixture error")
	var mu sync.Mutex
	scans := 0
	// The scans find two subnets, then one subnet, then the source fails, then one subnet.
	sources = func(*awsread.Session) []scan.Source {
		return []scan.Source{{Name: "network", Types: []string{"aws_subnet"}, Read: func(ctx context.Context) ([]inventory.Resource, error) {
			mu.Lock()
			scans++
			n := scans
			mu.Unlock()
			switch n {
			case 1:
				return subnets("subnet-1", "subnet-2")(nil)[0].Read(ctx)
			case 3:
				return nil, failure
			}
			return subnets("subnet-1")(nil)[0].Read(ctx)
		}}}
	}
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"watch", "-dir", dir, "-repo", repo, "-interval", "15m"}, out)
	}()
	for range 3 {
		c.next(t, 15*time.Minute)
	}
	<-c.waits
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watch = %v", err)
	}

	entries := readLog(t, dir)
	if len(entries) != 4 {
		t.Fatalf("entries = %+v", entries)
	}
	for i, e := range entries {
		if want := watchStart.Add(time.Duration(i) * 15 * time.Minute); !e.Time.Equal(want) {
			t.Fatalf("entry %d time = %v, want %v", i, e.Time, want)
		}
	}
	first, second, third, fourth := entries[0], entries[1], entries[2], entries[3]
	if first.Source != inventory.SourceStartupDiscovery || len(first.Added) != 2 || first.Counts["aws_subnet"] != 2 || first.Error != "" {
		t.Fatalf("first entry = %+v", first)
	}
	if second.Source != inventory.SourcePoll || len(second.Removed) != 1 || second.Removed[0] != "aws_subnet/subnet-2" || second.Counts["aws_subnet"] != 1 {
		t.Fatalf("second entry = %+v", second)
	}
	if !strings.Contains(third.Error, failure.Error()) || len(third.Failed) != 1 || third.Failed[0] != "network" || len(third.Removed) != 0 {
		t.Fatalf("third entry = %+v", third)
	}
	if fourth.Error != "" || fourth.Unchanged != 1 {
		t.Fatalf("fourth entry = %+v", fourth)
	}
	if lines := strings.Count(out.String(), "\n"); lines != 4 || !strings.Contains(out.String(), `"removed":["aws_subnet/subnet-2"]`) {
		t.Fatalf("output = %s", out.String())
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("output directory = %v, %v", info, err)
	}
}

func TestWatchLogsAScanThatCannotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	repo, dir := t.TempDir(), filepath.Join(t.TempDir(), "new")
	fakeScan(t, repo)
	c := useFakeClock(t)
	sources = subnets("subnet-1")
	var mu sync.Mutex
	calls := 0
	lookup := errors.New("caller lookup failed")
	callerOf = func(context.Context, *awsread.Session) (awsread.Caller, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return awsread.Caller{}, lookup
		}
		return awsread.Caller{AccountID: "000000000000", Region: "us-east-1"}, nil
	}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"watch", "-dir", dir, "-repo", repo, "-interval", "1h"}, io.Discard) }()
	c.next(t, time.Hour)
	<-c.waits
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watch = %v", err)
	}
	entries := readLog(t, dir)
	if len(entries) != 2 || entries[0].Error != lookup.Error() || entries[0].Source != "" || entries[1].Error != "" || len(entries[1].Added) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestWatchStopsOnARecordError(t *testing.T) {
	repo, root := t.TempDir(), t.TempDir()
	fakeScan(t, repo)
	useFakeClock(t)
	sources = subnets("subnet-1")

	// The output directory is a file.
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"watch", "-dir", filepath.Join(file, "out"), "-repo", repo, "-interval", "1m"}, io.Discard); err == nil || !strings.Contains(err.Error(), "create the output directory") {
		t.Fatalf("watch = %v", err)
	}

	// The scan log is a directory.
	dir := filepath.Join(root, "logdir")
	if err := os.MkdirAll(filepath.Join(dir, watch.LogFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"watch", "-dir", dir, "-repo", repo, "-interval", "1m"}, io.Discard); err == nil || !strings.Contains(err.Error(), "scan log") {
		t.Fatalf("watch = %v", err)
	}

	// The output writer fails after the scan log has the entry.
	dir = filepath.Join(root, "out")
	if err := run(t.Context(), []string{"watch", "-dir", dir, "-repo", repo, "-interval", "1m"}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("watch = %v", err)
	}
	if entries := readLog(t, dir); len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestScanHoldsTheScanLock(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	fakeScan(t, repo)
	held := false
	sources = func(*awsread.Session) []scan.Source {
		return []scan.Source{{Name: "network", Types: []string{"aws_subnet"}, Read: func(context.Context) ([]inventory.Resource, error) {
			if scanLock.TryLock() {
				scanLock.Unlock()
				return nil, nil
			}
			held = true
			return nil, nil
		}}}
	}
	if _, err := (workspace{dir: dir, repo: repo}).run(t.Context(), "discover"); err != nil {
		t.Fatal(err)
	}
	if !held {
		t.Fatal("a scan ran without the scan lock")
	}
	if !scanLock.TryLock() {
		t.Fatal("the scan did not release the scan lock")
	}
	scanLock.Unlock()
}

func TestMCPRefresh(t *testing.T) {
	ctx := t.Context()
	repo, dir := t.TempDir(), t.TempDir()
	fakeScan(t, repo)
	c := useFakeClock(t)
	sources = subnets("subnet-1")
	w := workspace{dir: dir, repo: repo}
	a, b := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- w.serve(ctx, a, 5*time.Minute) }()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.next(t, 5*time.Minute)
	<-c.waits
	// A discover call and the refresh loop share the scan lock.
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "discover", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("discover = %v, %v", result, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
	// The two scans of the loop and the discover call each write one entry.
	entries := readLog(t, dir)
	if len(entries) != 3 || len(entries[0].Added) != 1 || entries[1].Unchanged != 1 || entries[2].Unchanged != 1 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestMCPRefreshErrorStopsTheServer(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	fakeScan(t, repo)
	useFakeClock(t)
	sources = subnets("subnet-1")
	if err := os.MkdirAll(filepath.Join(dir, watch.LogFile), 0o700); err != nil {
		t.Fatal(err)
	}
	a, _ := mcp.NewInMemoryTransports()
	err := (workspace{dir: dir, repo: repo}).serve(t.Context(), a, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "scan log") {
		t.Fatalf("serve = %v", err)
	}
}
