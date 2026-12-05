package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	planFile  = "plan.json"
	indexFile = "index.json"
)

// Control maps ledger fields to one audit control.
type Control struct {
	Control string   `json:"control"`
	Item    string   `json:"item"`
	Fields  []string `json:"fields"`
}

type fileRef struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

type bundleIndex struct {
	ChangeID   string    `json:"change_id"`
	Time       string    `json:"time"`
	Hash       string    `json:"hash"`
	PrevHash   string    `json:"prev_hash"`
	SamePerson bool      `json:"same_person"`
	Record     diskLine  `json:"record"`
	Files      []fileRef `json:"files"`
	Controls   []Control `json:"controls"`
}

type rangeIndex struct {
	Start   string      `json:"start"`
	End     string      `json:"end"`
	Changes []rangeItem `json:"changes"`
}

type rangeItem struct {
	ID        string `json:"id"`
	Time      string `json:"time"`
	Hash      string `json:"hash"`
	Directory string `json:"directory"`
}

// Controls returns the PCI DSS and SOC 2 field map.
// PCI-DSS-6.5.1 is the change procedure.
// PCI-DSS-6.5.4 is separation of duties for a deployed change.
// SOC2-CC8.1 is the change-management control.
func Controls() []Control {
	return []Control{
		{
			Control: "PCI-DSS-6.5.1",
			Item:    "reason for the change",
			Fields:  []string{"request.ticket_id", "request.reason"},
		},
		{
			Control: "PCI-DSS-6.5.1",
			Item:    "security impact",
			Fields:  []string{"policy"},
		},
		{
			Control: "PCI-DSS-6.5.1",
			Item:    "approval by an authorized party",
			Fields:  []string{"approver"},
		},
		{
			Control: "PCI-DSS-6.5.1",
			Item:    "test of the change",
			Fields:  []string{"ci_run", "policy"},
		},
		{
			Control: "PCI-DSS-6.5.1",
			Item:    "action after a failure",
			Fields:  []string{"apply"},
		},
		{
			Control: "PCI-DSS-6.5.4",
			Item:    "separate requester and approver",
			Fields:  []string{"requester", "approver", "same_person"},
		},
		{
			Control: "PCI-DSS-6.5.4",
			Item:    "approval before deployment",
			Fields:  []string{"approver", "commit_sha", "ci_run", "apply"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "authorization of the change",
			Fields:  []string{"requester", "request.ticket_id", "request.reason"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "design of the change",
			Fields:  []string{"commit_sha", "plan"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "record of the change",
			Fields:  []string{"id", "hash", "prev_hash"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "test of the change",
			Fields:  []string{"ci_run", "policy"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "approval of the change",
			Fields:  []string{"approver"},
		},
		{
			Control: "SOC2-CC8.1",
			Item:    "implementation of the change",
			Fields:  []string{"apply", "state"},
		},
	}
}

// Export writes one evidence bundle for id into dir.
// The bundle is a directory with index.json and plan.json.
// The directory mode is 0700.
// Each file mode is 0600.
func (l *Ledger) Export(ctx context.Context, dir, id string) error {
	if err := ready(ctx); err != nil {
		return fmt.Errorf("export change: %w", err)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("export change: %w", ErrEmptyID)
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	recs, err := l.load()
	if err != nil {
		return fmt.Errorf("export change: %w", err)
	}
	var found *Record
	for i := range recs {
		if recs[i].ID == id {
			found = &recs[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("export change: %w", ErrNotFound)
	}
	if err := ensureEmpty(dir); err != nil {
		return fmt.Errorf("export change: %w", err)
	}
	if err := writeBundle(dir, *found); err != nil {
		return fmt.Errorf("export change: %w", err)
	}
	return nil
}

// ExportRange writes one bundle for each change in the time range.
// The range is half-open.
// A record is in range when its time is not before start and its time is before end.
// The times are UTC.
// ExportRange returns the records in chain order.
func (l *Ledger) ExportRange(ctx context.Context, dir string, start, end time.Time) ([]Record, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("export range: %w", err)
	}
	start = start.UTC()
	end = end.UTC()
	if !start.Before(end) {
		return nil, fmt.Errorf("export range: %w", ErrBadRange)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	recs, err := l.load()
	if err != nil {
		return nil, fmt.Errorf("export range: %w", err)
	}
	matched := make([]Record, 0)
	for _, rec := range recs {
		if inRange(rec.Time, start, end) {
			matched = append(matched, rec)
		}
	}
	if err := ensureEmpty(dir); err != nil {
		return nil, fmt.Errorf("export range: %w", err)
	}
	items := make([]rangeItem, 0, len(matched))
	for _, rec := range matched {
		name := bundleName(rec.ID)
		sub := filepath.Join(dir, name)
		if err := makeDir(sub); err != nil {
			return nil, fmt.Errorf("export range: %w", err)
		}
		if err := writeBundle(sub, rec); err != nil {
			return nil, fmt.Errorf("export range: %w", err)
		}
		items = append(items, rangeItem{
			ID:        rec.ID,
			Time:      formatTime(rec.Time),
			Hash:      rec.Hash,
			Directory: name,
		})
	}
	index := rangeIndex{
		Start:   formatTime(start),
		End:     formatTime(end),
		Changes: items,
	}
	if err := writeJSON(filepath.Join(dir, indexFile), index); err != nil {
		return nil, fmt.Errorf("export range: %w", err)
	}
	return matched, nil
}

func inRange(when, start, end time.Time) bool {
	when = when.UTC()
	return !when.Before(start) && when.Before(end)
}

func writeBundle(dir string, rec Record) error {
	plan := append([]byte(nil), rec.Plan...)
	plan = append(plan, '\n')
	if err := writeSynced(filepath.Join(dir, planFile), plan, openWrite); err != nil {
		return err
	}
	sum := sha256.Sum256(plan)
	index := bundleIndex{
		ChangeID:   rec.ID,
		Time:       formatTime(rec.Time),
		Hash:       rec.Hash,
		PrevHash:   rec.PrevHash,
		SamePerson: len(SamePerson([]Record{rec})) == 1,
		Record:     recordDisk(rec),
		Files: []fileRef{{
			Name:   planFile,
			SHA256: hex.EncodeToString(sum[:]),
		}},
		Controls: Controls(),
	}
	return writeJSON(filepath.Join(dir, indexFile), index)
}

func recordDisk(rec Record) diskLine {
	policy := rec.Policy
	if policy == nil {
		policy = []PolicyResult{}
	}
	state := rec.State
	if state == nil {
		state = []StateLink{}
	}
	plan := rec.Plan
	if len(plan) == 0 {
		plan = []byte("null")
	}
	return diskLine{
		ID:        rec.ID,
		Sequence:  rec.Sequence,
		Time:      formatTime(rec.Time),
		Request:   rec.Request,
		Requester: rec.Requester,
		Approver:  rec.Approver,
		CommitSHA: rec.CommitSHA,
		Plan:      plan,
		Policy:    policy,
		CI:        rec.CI,
		Apply:     rec.Apply,
		State:     state,
		PrevHash:  rec.PrevHash,
		Hash:      rec.Hash,
	}
}

func writeJSON(path string, value any) error {
	buf, err := encodeIndent(value)
	if err != nil {
		return err
	}
	buf = append(buf, '\n')
	return writeSynced(path, buf, openWrite)
}

func bundleName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func ensureEmpty(dir string) error {
	if err := makeDir(dir); err != nil {
		return err
	}
	entries, err := readDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("%w: %s", ErrNotEmpty, dir)
	}
	return nil
}

func makeDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return ErrEmptyPath
	}
	info, err := os.Stat(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		return mkdirAll(dir, 0o700)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotDirectory, dir)
	}
	return nil
}
