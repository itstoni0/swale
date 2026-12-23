package watch_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/watch"
)

func TestAppendWritesOneLinePerEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), watch.LogFile)
	first := watch.NewEntry(start, scanSummary("aws_vpc/vpc-1"), nil)
	second := watch.NewEntry(start.Add(time.Minute), scanSummary(), errString("source s3 failed"))
	for _, e := range []watch.Entry{first, second} {
		if err := watch.Append(path, e); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %v", perm)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var got []watch.Entry
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var e watch.Entry
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			t.Fatalf("line %q: %v", lines.Text(), err)
		}
		got = append(got, e)
	}
	if len(got) != 2 || got[0].Added[0] != "aws_vpc/vpc-1" || got[1].Error != "source s3 failed" || !got[1].Time.Equal(start.Add(time.Minute)) {
		t.Fatalf("log = %+v", got)
	}
}

func TestAppendReportsErrors(t *testing.T) {
	dir := t.TempDir()
	if err := watch.Append(dir, watch.Entry{Time: start}); err == nil {
		t.Fatal("accepted a directory as the log")
	}
	// JSON cannot encode a year after 9999.
	if err := watch.Append(filepath.Join(dir, watch.LogFile), watch.Entry{Time: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); err == nil {
		t.Fatal("accepted a time that JSON cannot encode")
	}
	if _, err := os.Stat(filepath.Join(dir, watch.LogFile)); !os.IsNotExist(err) {
		t.Fatalf("a failed encode created the log: %v", err)
	}
}

func TestLastComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, watch.LogFile)
	last := func(want time.Time) {
		t.Helper()
		if got, err := watch.LastComplete(path); err != nil || !got.Equal(want) {
			t.Fatalf("LastComplete = %v, %v, want %v", got, err, want)
		}
	}
	last(time.Time{})
	partial := scanSummary()
	partial.Failed = []string{"s3"}
	for i, e := range []watch.Entry{
		watch.NewEntry(start, scanSummary(), errString("source s3 failed")),
		watch.NewEntry(start.Add(time.Minute), scanSummary(), nil),
		watch.NewEntry(start.Add(2*time.Minute), partial, nil),
		watch.NewEntry(start.Add(3*time.Minute), scanSummary(), errString("source s3 failed")),
	} {
		if err := watch.Append(path, e); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			last(time.Time{})
		} else {
			last(start.Add(time.Minute))
		}
	}
	if _, err := watch.LastComplete(dir); err == nil {
		t.Fatal("read a directory as the log")
	}
	for _, line := range []string{"not JSON\n", "{}\n", `{"time":"2026-12`} {
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := watch.LastComplete(path); err == nil || !strings.Contains(err.Error(), "line 1 is not valid") {
			t.Fatalf("LastComplete of %q = %v", line, err)
		}
	}
}
