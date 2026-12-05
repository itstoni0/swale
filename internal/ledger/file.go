package ledger

import (
	"encoding/json"
	"io"
	"os"
)

// syncFile is one ledger file.
// Sync makes a write durable.
type syncFile interface {
	io.WriteCloser
	Sync() error
}

// encodeValue encodes one JSON value.
var encodeValue = json.Marshal

// encodeIndent encodes one JSON value for an evidence file.
var encodeIndent = func(v any) ([]byte, error) {
	return json.MarshalIndent(v, "", "  ")
}

// openAppend opens the chain file for an append.
var openAppend = func(path string) (syncFile, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

// openWrite opens one new evidence file.
var openWrite = func(path string) (syncFile, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
}

// readDir lists one directory.
var readDir = os.ReadDir

// mkdirAll creates a directory.
var mkdirAll = os.MkdirAll

// writeSynced writes payload, syncs the file, and closes the file.
// A successful write returns the close error.
func writeSynced(path string, payload []byte, open func(string) (syncFile, error)) error {
	file, err := open(path)
	if err != nil {
		return err
	}
	if _, err := file.Write(payload); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
