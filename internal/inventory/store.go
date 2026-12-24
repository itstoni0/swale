package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// These source names record why a version was written.
const (
	SourceStartupDiscovery = "startup-discovery"
	SourcePoll             = "poll"
	SourceDriftRefresh     = "drift-refresh"
)

// These errors tell why a store call failed.
var (
	ErrNotFound     = errors.New("resource not found")
	ErrEmptyPath    = errors.New("store path is empty")
	ErrNotDirectory = errors.New("store path is not a directory")
	ErrNilContext   = errors.New("context is nil")
	ErrEmptyAuthor  = errors.New("author is empty")
	ErrEmptyReason  = errors.New("reason is empty")
	ErrEmptySource  = errors.New("source is empty")
	ErrCorrupt      = errors.New("store file is not valid")
)

const versionSuffix = ".jsonl"

// Store is the inventory with versions.
// A different backend can replace FileStore.
// Put writes one resource.
// Put appends a version only when the document changes.
// Get returns the latest version of one resource.
// Remove appends a removal version when discovery no longer finds a resource.
// List returns the latest version of each present resource with one managed status.
// History returns every version of one resource, from the oldest version to the newest version.
// Blame returns the last change of each current field.
// Since returns each version written at or after a time, from every resource.
type Store interface {
	Put(ctx context.Context, change Change) (Record, bool, error)
	Remove(ctx context.Context, removal Removal) (Record, bool, error)
	Get(ctx context.Context, id string) (Record, error)
	List(ctx context.Context, status ManagedStatus) ([]Record, error)
	History(ctx context.Context, id string) ([]Record, error)
	Blame(ctx context.Context, id string) ([]FieldBlame, error)
	Since(ctx context.Context, since time.Time) ([]Record, error)
}

// Change is one write request.
// Resource is one discovered resource.
// The caller sets Author, Reason, and Source.
// A zero Time makes the store use the current time in UTC.
type Change struct {
	Resource Resource
	Author   string
	Reason   string
	Source   string
	Time     time.Time
}

// Removal is one request to record that a resource is gone.
// ID is the stable resource ID.
// The caller sets Author, Reason, and Source.
// A zero Time makes the store use the current time in UTC.
type Removal struct {
	ID     string
	Author string
	Reason string
	Source string
	Time   time.Time
}

// Version is the audit data for one write.
type Version struct {
	Number int
	Author string
	Reason string
	Source string
	Time   time.Time
}

// Record is one stored version of one resource.
// Removed is true when discovery no longer found the resource.
// A removal version keeps the last resource document.
type Record struct {
	ID       string
	Version  Version
	Resource Resource
	Removed  bool
}

// FieldBlame is the last change of one field.
type FieldBlame struct {
	Field   string
	Version int
	Author  string
	Reason  string
}

// versionLine is one JSON line in a resource file.
type versionLine struct {
	Number   int      `json:"number"`
	Author   string   `json:"author"`
	Reason   string   `json:"reason"`
	Source   string   `json:"source"`
	Time     string   `json:"time"`
	Removed  bool     `json:"removed,omitempty"`
	Resource Resource `json:"resource"`
}

// FileStore keeps one JSON lines file for each resource.
// The file name is the SHA-256 hash of the stable resource ID.
// Each line is one version.
// FileStore appends a line.
// FileStore does not change an old line.
// FileStore does not delete a line.
type FileStore struct {
	dir string
	mu  sync.Mutex
}

// ResourceID returns the stable ID for res.
// The ID is the resource type, a slash, and the native ID.
// An example is aws_vpc/vpc-0a1b2c3d.
func ResourceID(res Resource) (string, error) {
	if res.Type == "" {
		return "", fmt.Errorf("resource id: %w", ErrMissingType)
	}
	if res.ID == "" {
		return "", fmt.Errorf("resource id: %w", ErrMissingID)
	}
	return resourceID(res), nil
}

// resourceID returns the stable ID.
// The caller checks that the type and the native ID are present.
func resourceID(res Resource) string {
	return res.Type + "/" + res.ID
}

// Open opens a file store at dir.
// Open creates dir when dir is absent.
func Open(dir string) (*FileStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("open store: %w", ErrEmptyPath)
	}
	info, err := os.Stat(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("open store: %w", err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("open store: %w", err)
		}
		return &FileStore{dir: dir}, nil
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("open store: %w: %s", ErrNotDirectory, dir)
	}
	return &FileStore{dir: dir}, nil
}

// Put stores change.
// Put returns the stored record.
// The bool is true when Put appends a new version.
// The bool is false when the document is unchanged.
func (s *FileStore) Put(ctx context.Context, change Change) (Record, bool, error) {
	if err := ready(ctx); err != nil {
		return Record{}, false, fmt.Errorf("put resource: %w", err)
	}
	if err := validate(change.Resource); err != nil {
		return Record{}, false, fmt.Errorf("put resource: %w", err)
	}
	audit, err := normalizeAudit(change.Author, change.Reason, change.Source, change.Time)
	if err != nil {
		return Record{}, false, fmt.Errorf("put resource: %w", err)
	}
	res := normalize(change.Resource)
	id := resourceID(res)

	s.mu.Lock()
	defer s.mu.Unlock()

	recs, err := s.load(id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Record{}, false, fmt.Errorf("put resource: %w", err)
	}
	// A resource that comes back after a removal gets a new version, also when its fields are the same.
	if len(recs) > 0 && !recs[len(recs)-1].Removed && sameFields(fieldsOf(recs[len(recs)-1].Resource), fieldsOf(res)) {
		return recs[len(recs)-1], false, nil
	}
	audit.Number = len(recs) + 1
	rec := Record{ID: id, Version: audit, Resource: res}
	if err := writeVersion(filepath.Join(s.dir, fileName(id)), rec); err != nil {
		return Record{}, false, fmt.Errorf("put resource: %w", err)
	}
	return rec, true, nil
}

// Remove records that removal.ID is gone.
// The removal version keeps the last resource document.
// Remove returns ErrNotFound when the store has no version of the resource.
// The bool is true when Remove appends a new version.
// The bool is false when the latest version is already a removal.
func (s *FileStore) Remove(ctx context.Context, removal Removal) (Record, bool, error) {
	if err := ready(ctx); err != nil {
		return Record{}, false, fmt.Errorf("remove resource: %w", err)
	}
	audit, err := normalizeAudit(removal.Author, removal.Reason, removal.Source, removal.Time)
	if err != nil {
		return Record{}, false, fmt.Errorf("remove resource: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	recs, err := s.load(removal.ID)
	if err != nil {
		return Record{}, false, fmt.Errorf("remove resource: %w", err)
	}
	latest := recs[len(recs)-1]
	if latest.Removed {
		return latest, false, nil
	}
	audit.Number = len(recs) + 1
	rec := Record{ID: latest.ID, Version: audit, Resource: latest.Resource, Removed: true}
	if err := writeVersion(filepath.Join(s.dir, fileName(rec.ID)), rec); err != nil {
		return Record{}, false, fmt.Errorf("remove resource: %w", err)
	}
	return rec, true, nil
}

// Get returns the latest version of id.
func (s *FileStore) Get(ctx context.Context, id string) (Record, error) {
	if err := ready(ctx); err != nil {
		return Record{}, fmt.Errorf("get resource: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load(id)
	if err != nil {
		return Record{}, fmt.Errorf("get resource: %w", err)
	}
	return recs[len(recs)-1], nil
}

// List returns the latest version of each present resource with status.
// List skips a resource whose latest version is a removal.
// The result is ordered by resource ID.
func (s *FileStore) List(ctx context.Context, status ManagedStatus) ([]Record, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("list resources: %w", err)
	}
	switch status {
	case StatusManaged, StatusUnmanaged, StatusUnknown:
	default:
		return nil, fmt.Errorf("list resources: %w: %q", ErrInvalidStatus, status)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	all, err := s.loadAll()
	if err != nil {
		return nil, fmt.Errorf("list resources: %w", err)
	}
	out := make([]Record, 0)
	for _, recs := range all {
		latest := recs[len(recs)-1]
		if !latest.Removed && latest.Resource.Managed == status {
			out = append(out, latest)
		}
	}
	slices.SortFunc(out, func(a, b Record) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Current returns the latest version of each present resource in st, for each managed status.
// Current skips a resource whose latest version is a removal.
// The result is ordered by resource ID.
func Current(ctx context.Context, st Store) ([]Record, error) {
	var out []Record
	for _, status := range []ManagedStatus{StatusManaged, StatusUnmanaged, StatusUnknown} {
		recs, err := st.List(ctx, status)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	slices.SortFunc(out, func(a, b Record) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Removed returns the latest version of each resource in st whose latest version is a removal.
// The result is ordered by resource ID.
func Removed(ctx context.Context, st Store) ([]Record, error) {
	all, err := st.Since(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	latest := map[string]Record{}
	for _, rec := range all {
		if rec.Version.Number > latest[rec.ID].Version.Number {
			latest[rec.ID] = rec
		}
	}
	out := make([]Record, 0)
	for _, id := range slices.Sorted(maps.Keys(latest)) {
		if latest[id].Removed {
			out = append(out, latest[id])
		}
	}
	return out, nil
}

// History returns every version of id, from the oldest version to the newest version.
func (s *FileStore) History(ctx context.Context, id string) ([]Record, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load(id)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	return recs, nil
}

// Blame returns the last change of each current field of id.
// The result is ordered by field name.
func (s *FileStore) Blame(ctx context.Context, id string) ([]FieldBlame, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("read blame: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load(id)
	if err != nil {
		return nil, fmt.Errorf("read blame: %w", err)
	}
	return blameFor(recs), nil
}

// Since returns each version of each resource that the store wrote at or after since.
// The result includes removal versions.
// The result is ordered by time, then by resource ID, then by version number.
func (s *FileStore) Since(ctx context.Context, since time.Time) ([]Record, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("read changes: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadAll()
	if err != nil {
		return nil, fmt.Errorf("read changes: %w", err)
	}
	out := make([]Record, 0)
	for _, recs := range all {
		for _, rec := range recs {
			if !rec.Version.Time.Before(since) {
				out = append(out, rec)
			}
		}
	}
	slices.SortFunc(out, func(a, b Record) int {
		if c := a.Version.Time.Compare(b.Version.Time); c != 0 {
			return c
		}
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return a.Version.Number - b.Version.Number
	})
	return out, nil
}

// loadAll reads every resource file in the store.
// Each item holds every version of one resource.
// The caller holds the lock.
func (s *FileStore) loadAll() ([][]Record, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var out [][]Record
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, versionSuffix) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			return nil, err
		}
		recs, err := parseVersions(data)
		if err != nil {
			return nil, err
		}
		if fileName(recs[0].ID) != name {
			return nil, fmt.Errorf("%w: file name does not match the resource id", ErrCorrupt)
		}
		out = append(out, recs)
	}
	return out, nil
}

// normalizeAudit checks the audit values of one write and returns them as a Version.
// The caller sets the version number.
func normalizeAudit(author, reason, source string, when time.Time) (Version, error) {
	author = strings.TrimSpace(author)
	if author == "" {
		return Version{}, ErrEmptyAuthor
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Version{}, ErrEmptyReason
	}
	source = strings.TrimSpace(source)
	if source == "" {
		return Version{}, ErrEmptySource
	}
	if when.IsZero() {
		when = time.Now()
	}
	return Version{Author: author, Reason: reason, Source: source, Time: when.UTC()}, nil
}

func ready(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (s *FileStore) load(id string) ([]Record, error) {
	path := filepath.Join(s.dir, fileName(id))
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	recs, err := parseVersions(data)
	if err != nil {
		return nil, err
	}
	if recs[0].ID != id {
		return nil, fmt.Errorf("%w: resource id does not match the file", ErrCorrupt)
	}
	return recs, nil
}

func parseVersions(data []byte) ([]Record, error) {
	text := strings.TrimRight(string(data), "\n")
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: file is empty", ErrCorrupt)
	}
	lines := strings.Split(text, "\n")
	recs := make([]Record, 0, len(lines))
	var id string
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			return nil, fmt.Errorf("%w: line %d is empty", ErrCorrupt, i+1)
		}
		rec, err := decodeLine(line, i+1)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			id = rec.ID
		} else if rec.ID != id {
			return nil, fmt.Errorf("%w: version %d resource id changed", ErrCorrupt, rec.Version.Number)
		}
		recs = append(recs, rec)
	}
	return recs, nil
}

func decodeLine(line string, wantNumber int) (Record, error) {
	var raw versionLine
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return Record{}, fmt.Errorf("%w: line is not JSON", ErrCorrupt)
	}
	if raw.Number != wantNumber {
		return Record{}, fmt.Errorf("%w: version number is not in order", ErrCorrupt)
	}
	if strings.TrimSpace(raw.Author) == "" {
		return Record{}, fmt.Errorf("%w: author is empty", ErrCorrupt)
	}
	if strings.TrimSpace(raw.Reason) == "" {
		return Record{}, fmt.Errorf("%w: reason is empty", ErrCorrupt)
	}
	if strings.TrimSpace(raw.Source) == "" {
		return Record{}, fmt.Errorf("%w: source is empty", ErrCorrupt)
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw.Time)
	if err != nil {
		return Record{}, fmt.Errorf("%w: time is not RFC3339", ErrCorrupt)
	}
	if err := validate(raw.Resource); err != nil {
		return Record{}, fmt.Errorf("%w: resource is not valid", ErrCorrupt)
	}
	return Record{
		ID: resourceID(raw.Resource),
		Version: Version{
			Number: raw.Number,
			Author: raw.Author,
			Reason: raw.Reason,
			Source: raw.Source,
			Time:   parsed.UTC(),
		},
		Resource: raw.Resource,
		Removed:  raw.Removed,
	}, nil
}

// marshalVersion encodes one version line.
var marshalVersion = func(line versionLine) ([]byte, error) {
	return json.Marshal(line)
}

// syncFile is one version file.
// Sync makes a write durable.
type syncFile interface {
	io.WriteCloser
	Sync() error
}

// openAppend opens a resource file for an append.
var openAppend = func(path string) (syncFile, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

func writeVersion(path string, rec Record) error {
	line := versionLine{
		Number:   rec.Version.Number,
		Author:   rec.Version.Author,
		Reason:   rec.Version.Reason,
		Source:   rec.Version.Source,
		Time:     rec.Version.Time.Format(time.RFC3339Nano),
		Removed:  rec.Removed,
		Resource: rec.Resource,
	}
	payload, err := marshalVersion(line)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return appendFile(path, payload)
}

// appendFile appends one version line.
// appendFile syncs the file before it closes the file.
// A successful call returns the close error.
func appendFile(path string, payload []byte) error {
	file, err := openAppend(path)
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

func fileName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:]) + versionSuffix
}

// Confirm that FileStore implements Store.
var _ Store = (*FileStore)(nil)
