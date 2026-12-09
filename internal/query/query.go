// Package query reads the live inventory from the versioned store.
//
// The CLI and the MCP server call the same Engine.
// The engine only reads the store.
// The engine does not call AWS.
//
// Each result holds no secret value.
// The engine redacts each resource again before it returns it.
//
// Each result is ordered, so that the JSON output for the same store is the same, byte for byte.
package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why a query failed.
var (
	ErrEmptyID = errors.New("resource id is empty")
	ErrBadTime = errors.New("time is not RFC 3339")
)

// Engine reads the live inventory from one store.
type Engine struct {
	store inventory.Store
}

// New returns an Engine that reads st.
func New(st inventory.Store) Engine {
	return Engine{store: st}
}

// Version is one version of one resource.
// Time is in UTC, in RFC 3339 format.
// Removed is true when discovery no longer found the resource.
type Version struct {
	ID       string             `json:"id"`
	Version  int                `json:"version"`
	Author   string             `json:"author"`
	Reason   string             `json:"reason"`
	Source   string             `json:"source"`
	Time     string             `json:"time"`
	Removed  bool               `json:"removed"`
	Resource inventory.Resource `json:"resource"`
}

// ListResult is the current version of each present resource, ordered by resource ID.
type ListResult struct {
	Resources []Version `json:"resources"`
}

// HistoryResult is each version of one resource, from the oldest version to the newest version.
type HistoryResult struct {
	ID       string    `json:"id"`
	Versions []Version `json:"versions"`
}

// FieldChange is the last change of one field.
type FieldChange struct {
	Field   string `json:"field"`
	Version int    `json:"version"`
	Author  string `json:"author"`
	Reason  string `json:"reason"`
}

// BlameResult is the last change of each current field of one resource, ordered by field name.
type BlameResult struct {
	ID     string        `json:"id"`
	Fields []FieldChange `json:"fields"`
}

// ChangesResult is each version written at or after Since.
// The versions are ordered by time, then by resource ID, then by version number.
type ChangesResult struct {
	Since    string    `json:"since"`
	Versions []Version `json:"versions"`
}

// List returns the current version of each present resource.
// An empty typ matches each type.
// An empty managed matches each managed status.
// List skips a removed resource.
func (e Engine) List(ctx context.Context, typ, managed string) (ListResult, error) {
	var recs []inventory.Record
	var err error
	if managed == "" {
		recs, err = inventory.Current(ctx, e.store)
	} else {
		recs, err = e.store.List(ctx, inventory.ManagedStatus(managed))
	}
	if err != nil {
		return ListResult{}, err
	}
	out := ListResult{Resources: make([]Version, 0, len(recs))}
	for _, rec := range recs {
		if typ == "" || rec.Resource.Type == typ {
			out.Resources = append(out.Resources, view(rec))
		}
	}
	return out, nil
}

// Show returns the latest version of id.
// The latest version can be a removal.
func (e Engine) Show(ctx context.Context, id string) (Version, error) {
	if err := checkID(id); err != nil {
		return Version{}, err
	}
	rec, err := e.store.Get(ctx, id)
	if err != nil {
		return Version{}, lookupError(id, err)
	}
	return view(rec), nil
}

// History returns each version of id, removals included.
func (e Engine) History(ctx context.Context, id string) (HistoryResult, error) {
	if err := checkID(id); err != nil {
		return HistoryResult{}, err
	}
	recs, err := e.store.History(ctx, id)
	if err != nil {
		return HistoryResult{}, lookupError(id, err)
	}
	return HistoryResult{ID: id, Versions: views(recs)}, nil
}

// Blame returns the version, the author, and the reason of the last change of each current field of id.
func (e Engine) Blame(ctx context.Context, id string) (BlameResult, error) {
	if err := checkID(id); err != nil {
		return BlameResult{}, err
	}
	blames, err := e.store.Blame(ctx, id)
	if err != nil {
		return BlameResult{}, lookupError(id, err)
	}
	out := BlameResult{ID: id, Fields: make([]FieldChange, 0, len(blames))}
	for _, b := range blames {
		out.Fields = append(out.Fields, FieldChange{Field: b.Field, Version: b.Version, Author: b.Author, Reason: b.Reason})
	}
	return out, nil
}

// Changes returns each version written at or after since.
// since is an RFC 3339 time, for example 2026-12-01T10:00:00Z.
func (e Engine) Changes(ctx context.Context, since string) (ChangesResult, error) {
	when, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(since))
	if err != nil {
		return ChangesResult{}, fmt.Errorf("%w: %q: use a time such as 2026-12-01T10:00:00Z", ErrBadTime, since)
	}
	recs, err := e.store.Since(ctx, when)
	if err != nil {
		return ChangesResult{}, err
	}
	return ChangesResult{Since: formatTime(when), Versions: views(recs)}, nil
}

func checkID(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrEmptyID
	}
	return nil
}

// lookupError gives a clear message when the store has no resource with id.
func lookupError(id string, err error) error {
	if errors.Is(err, inventory.ErrNotFound) {
		return fmt.Errorf("unknown resource id %q: %w", id, inventory.ErrNotFound)
	}
	return err
}

func views(recs []inventory.Record) []Version {
	out := make([]Version, 0, len(recs))
	for _, rec := range recs {
		out = append(out, view(rec))
	}
	return out
}

func view(rec inventory.Record) Version {
	return Version{
		ID:       rec.ID,
		Version:  rec.Version.Number,
		Author:   rec.Version.Author,
		Reason:   rec.Version.Reason,
		Source:   rec.Version.Source,
		Time:     formatTime(rec.Version.Time),
		Removed:  rec.Removed,
		Resource: inventory.Redact(rec.Resource),
	}
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
