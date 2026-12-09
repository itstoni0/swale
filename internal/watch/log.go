package watch

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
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
