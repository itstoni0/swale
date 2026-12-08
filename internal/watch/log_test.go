package watch_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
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
