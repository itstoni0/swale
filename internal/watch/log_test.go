package watch_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/scan"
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

func TestLastRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, watch.LogFile)
	want := func(want map[string][]string) {
		t.Helper()
		got, err := watch.LastRead(path)
		if err != nil || len(got) != len(want) {
			t.Fatalf("LastRead = %v, %v, want %v", got, err, want)
		}
		for project, types := range want {
			if read, ok := got[project]; !ok || !slices.Equal(read, types) {
				t.Fatalf("LastRead = %v, want %v", got, want)
			}
		}
	}
	add := func(scope scan.Scope, types ...string) {
		t.Helper()
		summary := scanSummary()
		summary.Scope, summary.Read = scope, types
		if err := watch.Append(path, watch.NewEntry(start, summary, nil)); err != nil {
			t.Fatal(err)
		}
	}
	line := func(text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	want(nil)

	// The entry of an AWS scan has no new field.
	add(scan.Scope{Account: "123456789012", Region: "eu-west-1"}, "aws_vpc")
	want(nil)
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "project") || strings.Contains(string(data), "read") {
		t.Fatalf("the entry of an AWS scan = %s, %v", data, err)
	}

	one, two := scan.Scope{Account: "sample-one"}, scan.Scope{Account: "sample-two"}
	add(one, "google_project", "google_apikeys_key")
	add(two, "google_project")
	want(map[string][]string{"sample-one": {"google_project", "google_apikeys_key"}, "sample-two": {"google_project"}})

	// The last scan of a project replaces its earlier scan, also when it read nothing.
	add(one)
	want(map[string][]string{"sample-one": nil, "sample-two": {"google_project"}})

	// A line that is not valid can hide a scan of each project.
	line("not JSON\n{}\n")
	want(map[string][]string{"sample-one": nil, "sample-two": nil})
	add(one, "google_project")
	want(map[string][]string{"sample-one": {"google_project"}, "sample-two": nil})

	if _, err := watch.LastRead(dir); err == nil {
		t.Fatal("read a directory as the log")
	}
}
