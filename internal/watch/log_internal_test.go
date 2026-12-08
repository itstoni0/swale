package watch

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// faultyFile fails the step that its fields name.
type faultyFile struct {
	write, sync, close error
}

func (f faultyFile) Write(p []byte) (int, error) {
	if f.write != nil {
		return 0, f.write
	}
	return len(p), nil
}
func (f faultyFile) Sync() error  { return f.sync }
func (f faultyFile) Close() error { return f.close }

func TestAppendReportsFileErrors(t *testing.T) {
	orig := openLog
	defer func() { openLog = orig }()
	fail := errors.New("fault")
	path := filepath.Join(t.TempDir(), LogFile)
	e := Entry{Time: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	for _, f := range []faultyFile{{write: fail}, {sync: fail}, {close: fail}} {
		openLog = func(string) (logFile, error) { return f, nil }
		if err := Append(path, e); !errors.Is(err, fail) {
			t.Fatalf("%+v: Append = %v", f, err)
		}
	}
}
