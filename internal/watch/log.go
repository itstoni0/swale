package watch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// LogFile is the name of the scan log in the output directory.
// The scan log holds one JSON line for each scan.
const LogFile = "scan-log.jsonl"

// logFile is the scan log file.
// Sync makes a write durable.
type logFile interface {
	io.WriteCloser
	Sync() error
}

// openLog opens the scan log for an append.
// Only the owner can read the scan log.
var openLog = func(path string) (logFile, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

// Append writes e as one JSON line at the end of the scan log at path.
// Append creates the file when it is absent.
// Append syncs the file before it closes the file.
func Append(path string, e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("append to the scan log: %w", err)
	}
	line = append(line, '\n')
	file, err := openLog(path)
	if err != nil {
		return fmt.Errorf("append to the scan log: %w", err)
	}
	if _, err := file.Write(line); err != nil {
		_ = file.Close()
		return fmt.Errorf("append to the scan log: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("append to the scan log: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("append to the scan log: %w", err)
	}
	return nil
}

// LastComplete returns the start time of the last complete scan in the scan log at path.
// A scan is complete when it has no error and no failed discoverer.
// LastComplete returns the zero time when the log is absent or has no complete scan.
// LastComplete returns an error when a line of the log is not valid.
func LastComplete(path string) (time.Time, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("read the scan log: %w", err)
	}
	var last time.Time
	number := 0
	for line := range bytes.Lines(data) {
		number++
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil || e.Time.IsZero() {
			return time.Time{}, fmt.Errorf("read the scan log: line %d is not valid", number)
		}
		if e.Error == "" && len(e.Failed) == 0 {
			last = e.Time.UTC()
		}
	}
	return last, nil
}

// LastRead returns the resource types that the last scan of each Google Cloud project read.
// The key is the project ID.
// A project has an empty list when its last scan read no type.
// LastRead returns an empty map when the log is absent or has no scan of a project.
// A line that is not valid can hide the last scan of each project, so LastRead then clears the list of each project before it.
func LastRead(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read the scan log: %w", err)
	}
	last := map[string][]string{}
	for line := range bytes.Lines(data) {
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil || e.Time.IsZero() {
			for project := range last {
				last[project] = nil
			}
			continue
		}
		if e.Project != "" {
			last[e.Project] = e.Read
		}
	}
	return last, nil
}
