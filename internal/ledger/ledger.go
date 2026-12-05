// Package ledger records one append-only record for each infrastructure change.
//
// The ledger does not run plan.
// The ledger does not run apply.
// The ledger does not call AWS.
//
// A record holds no secret value.
// The ledger redacts plan JSON before it stores the record.
//
// Each record stores the SHA-256 hash of its canonical content.
// The canonical content holds the hash of the previous record.
// The first record has an empty previous hash.
// Verify reads each record and reports the first broken record.
package ledger

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why a ledger call failed.
var (
	ErrEmptyPath      = errors.New("ledger path is empty")
	ErrNotDirectory   = errors.New("ledger path is not a directory")
	ErrNotEmpty       = errors.New("export path is not empty")
	ErrNilContext     = errors.New("context is nil")
	ErrEmptyID        = errors.New("change id is empty")
	ErrExists         = errors.New("change id already exists")
	ErrEmptyTicket    = errors.New("ticket id is empty")
	ErrEmptyReason    = errors.New("reason is empty")
	ErrEmptyRequester = errors.New("requester is empty")
	ErrEmptyApprover  = errors.New("approver is empty")
	ErrEmptyCommit    = errors.New("commit sha is empty")
	ErrBadPlan        = errors.New("plan JSON is not valid")
	ErrBadState       = errors.New("inventory link is not valid")
	ErrBadRange       = errors.New("time range is not valid")
	ErrCorrupt        = errors.New("ledger file is not valid")
	ErrNotFound       = errors.New("change not found")
)

// These reasons identify the first broken record.
const (
	ReasonContentHash = "content hash does not match"
	ReasonPrevHash    = "previous hash does not match"
	ReasonSequence    = "sequence is not in order"
	ReasonDuplicateID = "change id is not unique"
)

const chainFile = "chain.jsonl"

// Ledger is an append-only change ledger.
// Ledger appends a line.
// Ledger does not change a line.
// Ledger does not delete a line.
type Ledger struct {
	dir string
	mu  sync.Mutex
}

// Input is one change to record.
// Plan is Terraform plan JSON.
// The ledger redacts Plan before storage.
// State links the post-apply inventory versions.
type Input struct {
	ID        string
	Time      time.Time
	Request   Request
	Requester string
	Approver  string
	CommitSHA string
	Plan      []byte
	Policy    []PolicyResult
	CI        CIRun
	Apply     ApplyResult
	State     []StateLink
}

// Request is the ticket and the reason for one change.
type Request struct {
	TicketID string `json:"ticket_id"`
	Reason   string `json:"reason"`
}

// PolicyResult is one policy check result.
type PolicyResult struct {
	RuleID string `json:"rule_id"`
	Result string `json:"result"`
	Reason string `json:"reason"`
}

// CIRun is the CI run that tested the change.
type CIRun struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// ApplyResult is the recorded result of apply.
// The ledger does not run apply.
type ApplyResult struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// StateLink points at one inventory version.
// ResourceID is the stable ID from the inventory store.
// An example is aws_vpc/vpc-0a1b2c3d.
// Version is the version number from that store.
type StateLink struct {
	ResourceID string `json:"resource_id"`
	Version    int    `json:"version"`
}

// Record is one stored change.
// Hash is the SHA-256 hex digest of the canonical content.
// PrevHash is the Hash of the previous record.
// PrevHash is empty on the first record.
type Record struct {
	ID        string
	Sequence  int
	Time      time.Time
	Request   Request
	Requester string
	Approver  string
	CommitSHA string
	Plan      json.RawMessage
	Policy    []PolicyResult
	CI        CIRun
	Apply     ApplyResult
	State     []StateLink
	PrevHash  string
	Hash      string
}

// Break is the first record that fails a chain check.
// Position is the line number in the ledger file.
// The first line is line 1.
// ID is empty when the line has no change ID.
type Break struct {
	Position int
	ID       string
	Reason   string
}

// DutyFinding is one record whose requester and approver are equal.
type DutyFinding struct {
	ID        string
	Sequence  int
	Requester string
	Approver  string
}

// canon is the hashed content of one record.
// The field order is part of the hash.
// A change to this order changes every hash.
type canon struct {
	ID        string          `json:"id"`
	Sequence  int             `json:"sequence"`
	Time      string          `json:"time"`
	Request   Request         `json:"request"`
	Requester string          `json:"requester"`
	Approver  string          `json:"approver"`
	CommitSHA string          `json:"commit_sha"`
	Plan      json.RawMessage `json:"plan"`
	Policy    []PolicyResult  `json:"policy"`
	CI        CIRun           `json:"ci_run"`
	Apply     ApplyResult     `json:"apply"`
	State     []StateLink     `json:"state"`
	PrevHash  string          `json:"prev_hash"`
}

// diskLine is one JSON line in the ledger file.
type diskLine struct {
	ID        string          `json:"id"`
	Sequence  int             `json:"sequence"`
	Time      string          `json:"time"`
	Request   Request         `json:"request"`
	Requester string          `json:"requester"`
	Approver  string          `json:"approver"`
	CommitSHA string          `json:"commit_sha"`
	Plan      json.RawMessage `json:"plan"`
	Policy    []PolicyResult  `json:"policy"`
	CI        CIRun           `json:"ci_run"`
	Apply     ApplyResult     `json:"apply"`
	State     []StateLink     `json:"state"`
	PrevHash  string          `json:"prev_hash"`
	Hash      string          `json:"hash"`
}

// line is one record in memory.
type line struct {
	ID        string
	Sequence  int
	Time      string
	When      time.Time
	Request   Request
	Requester string
	Approver  string
	CommitSHA string
	Plan      json.RawMessage
	Policy    []PolicyResult
	CI        CIRun
	Apply     ApplyResult
	State     []StateLink
	PrevHash  string
	Hash      string
}

// chainError is one broken line.
type chainError struct {
	pos    int
	id     string
	reason string
}

func (e *chainError) Error() string {
	return e.reason
}

func (e *chainError) Unwrap() error {
	return ErrCorrupt
}

// Open opens a ledger at dir.
// Open creates dir when dir is absent.
// The directory mode is 0700.
func Open(dir string) (*Ledger, error) {
	if err := makeDir(dir); err != nil {
		return nil, fmt.Errorf("open ledger: %w", err)
	}
	return &Ledger{dir: dir}, nil
}

// Append adds one record at the end of the ledger.
// Append does not change an old record.
// Append does not delete an old record.
// Append returns an error when the change ID already exists.
// Append returns an error when the hash chain is broken.
func (l *Ledger) Append(ctx context.Context, in Input) (Record, error) {
	if err := ready(ctx); err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	normalized, err := normalizeInput(in)
	if err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	existing, err := readChain(l.chainPath())
	if err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	br, bad, err := check(existing)
	if err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	if bad {
		return Record{}, brokenError(br)
	}
	for _, ln := range existing {
		if ln.ID == normalized.ID {
			return Record{}, fmt.Errorf("append change: %w", ErrExists)
		}
	}

	prev := ""
	if len(existing) > 0 {
		prev = existing[len(existing)-1].Hash
	}
	ln := line{
		ID:        normalized.ID,
		Sequence:  len(existing) + 1,
		Time:      formatTime(normalized.Time),
		When:      normalized.Time,
		Request:   normalized.Request,
		Requester: normalized.Requester,
		Approver:  normalized.Approver,
		CommitSHA: normalized.CommitSHA,
		Plan:      normalized.Plan,
		Policy:    normalized.Policy,
		CI:        normalized.CI,
		Apply:     normalized.Apply,
		State:     normalized.State,
		PrevHash:  prev,
	}
	sum, err := contentHash(ln.canon())
	if err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	ln.Hash = sum
	payload, err := encodeValue(ln.disk())
	if err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	payload = append(payload, '\n')
	if err := writeSynced(l.chainPath(), payload, openAppend); err != nil {
		return Record{}, fmt.Errorf("append change: %w", err)
	}
	return ln.record(), nil
}

// Get returns the record with id.
func (l *Ledger) Get(ctx context.Context, id string) (Record, error) {
	if err := ready(ctx); err != nil {
		return Record{}, fmt.Errorf("get change: %w", err)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return Record{}, fmt.Errorf("get change: %w", ErrEmptyID)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	recs, err := l.load()
	if err != nil {
		return Record{}, fmt.Errorf("get change: %w", err)
	}
	for _, rec := range recs {
		if rec.ID == id {
			return rec, nil
		}
	}
	return Record{}, fmt.Errorf("get change: %w", ErrNotFound)
}

// List returns every record in chain order.
func (l *Ledger) List(ctx context.Context) ([]Record, error) {
	if err := ready(ctx); err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	recs, err := l.load()
	if err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	return recs, nil
}

// Verify checks the hash chain.
// The bool is true when Verify finds a broken record.
// The bool is false when the chain is valid.
// Break is the first broken record.
func (l *Ledger) Verify(ctx context.Context) (Break, bool, error) {
	if err := ready(ctx); err != nil {
		return Break{}, false, fmt.Errorf("verify ledger: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	lines, err := readChain(l.chainPath())
	if err != nil {
		var ce *chainError
		if errors.As(err, &ce) {
			return Break{Position: ce.pos, ID: ce.id, Reason: ce.reason}, true, nil
		}
		return Break{}, false, fmt.Errorf("verify ledger: %w", err)
	}
	br, bad, err := check(lines)
	if err != nil {
		return Break{}, false, fmt.Errorf("verify ledger: %w", err)
	}
	return br, bad, nil
}

// SamePerson reports each record whose requester and approver are equal.
// SamePerson does not reject a record.
// An empty requester is not a finding.
func SamePerson(records []Record) []DutyFinding {
	out := []DutyFinding{}
	for _, rec := range records {
		if rec.Requester == "" || rec.Requester != rec.Approver {
			continue
		}
		out = append(out, DutyFinding{
			ID:        rec.ID,
			Sequence:  rec.Sequence,
			Requester: rec.Requester,
			Approver:  rec.Approver,
		})
	}
	return out
}

func (l *Ledger) load() ([]Record, error) {
	lines, err := readChain(l.chainPath())
	if err != nil {
		return nil, err
	}
	br, bad, err := check(lines)
	if err != nil {
		return nil, err
	}
	if bad {
		return nil, brokenError(br)
	}
	recs := make([]Record, 0, len(lines))
	for _, ln := range lines {
		recs = append(recs, ln.record())
	}
	return recs, nil
}

func (l *Ledger) chainPath() string {
	return filepath.Join(l.dir, chainFile)
}

func normalizeInput(in Input) (Input, error) {
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		return Input{}, ErrEmptyID
	}
	in.Request.TicketID = strings.TrimSpace(in.Request.TicketID)
	if in.Request.TicketID == "" {
		return Input{}, ErrEmptyTicket
	}
	in.Request.Reason = strings.TrimSpace(in.Request.Reason)
	if in.Request.Reason == "" {
		return Input{}, ErrEmptyReason
	}
	in.Requester = strings.TrimSpace(in.Requester)
	if in.Requester == "" {
		return Input{}, ErrEmptyRequester
	}
	in.Approver = strings.TrimSpace(in.Approver)
	if in.Approver == "" {
		return Input{}, ErrEmptyApprover
	}
	in.CommitSHA = strings.TrimSpace(in.CommitSHA)
	if in.CommitSHA == "" {
		return Input{}, ErrEmptyCommit
	}
	plan, err := redactPlan(in.Plan)
	if err != nil {
		return Input{}, err
	}
	state, err := canonicalState(in.State)
	if err != nil {
		return Input{}, err
	}
	policy := canonicalPolicy(in.Policy)
	when := in.Time
	if when.IsZero() {
		when = time.Now()
	}
	return Input{
		ID:        in.ID,
		Time:      when.UTC(),
		Request:   in.Request,
		Requester: in.Requester,
		Approver:  in.Approver,
		CommitSHA: in.CommitSHA,
		Plan:      plan,
		Policy:    policy,
		CI:        in.CI,
		Apply:     in.Apply,
		State:     state,
	}, nil
}

func canonicalState(in []StateLink) ([]StateLink, error) {
	if len(in) == 0 {
		return []StateLink{}, nil
	}
	out := make([]StateLink, len(in))
	for i, link := range in {
		link.ResourceID = strings.TrimSpace(link.ResourceID)
		if link.ResourceID == "" || link.Version < 1 {
			return nil, fmt.Errorf("%w: state[%d]", ErrBadState, i)
		}
		out[i] = link
	}
	slices.SortFunc(out, func(a, b StateLink) int {
		if c := strings.Compare(a.ResourceID, b.ResourceID); c != 0 {
			return c
		}
		return cmp.Compare(a.Version, b.Version)
	})
	return out, nil
}

func canonicalPolicy(in []PolicyResult) []PolicyResult {
	if len(in) == 0 {
		return []PolicyResult{}
	}
	return append([]PolicyResult(nil), in...)
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func (ln line) canon() canon {
	return canon{
		ID:        ln.ID,
		Sequence:  ln.Sequence,
		Time:      ln.Time,
		Request:   ln.Request,
		Requester: ln.Requester,
		Approver:  ln.Approver,
		CommitSHA: ln.CommitSHA,
		Plan:      ln.Plan,
		Policy:    ln.Policy,
		CI:        ln.CI,
		Apply:     ln.Apply,
		State:     ln.State,
		PrevHash:  ln.PrevHash,
	}
}

func (ln line) disk() diskLine {
	return diskLine{
		ID:        ln.ID,
		Sequence:  ln.Sequence,
		Time:      ln.Time,
		Request:   ln.Request,
		Requester: ln.Requester,
		Approver:  ln.Approver,
		CommitSHA: ln.CommitSHA,
		Plan:      ln.Plan,
		Policy:    ln.Policy,
		CI:        ln.CI,
		Apply:     ln.Apply,
		State:     ln.State,
		PrevHash:  ln.PrevHash,
		Hash:      ln.Hash,
	}
}

func (ln line) record() Record {
	return Record{
		ID:        ln.ID,
		Sequence:  ln.Sequence,
		Time:      ln.When,
		Request:   ln.Request,
		Requester: ln.Requester,
		Approver:  ln.Approver,
		CommitSHA: ln.CommitSHA,
		Plan:      append(json.RawMessage(nil), ln.Plan...),
		Policy:    append([]PolicyResult(nil), ln.Policy...),
		CI:        ln.CI,
		Apply:     ln.Apply,
		State:     append([]StateLink(nil), ln.State...),
		PrevHash:  ln.PrevHash,
		Hash:      ln.Hash,
	}
}

func contentHash(c canon) (string, error) {
	buf, err := encodeValue(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:]), nil
}

func check(lines []line) (Break, bool, error) {
	seen := map[string]struct{}{}
	prev := ""
	for i, ln := range lines {
		sum, err := contentHash(ln.canon())
		if err != nil {
			return Break{}, false, err
		}
		if sum != ln.Hash {
			return Break{Position: i + 1, ID: ln.ID, Reason: ReasonContentHash}, true, nil
		}
		if ln.PrevHash != prev {
			return Break{Position: i + 1, ID: ln.ID, Reason: ReasonPrevHash}, true, nil
		}
		if ln.Sequence != i+1 {
			return Break{Position: i + 1, ID: ln.ID, Reason: ReasonSequence}, true, nil
		}
		if _, ok := seen[ln.ID]; ok {
			return Break{Position: i + 1, ID: ln.ID, Reason: ReasonDuplicateID}, true, nil
		}
		seen[ln.ID] = struct{}{}
		prev = ln.Hash
	}
	return Break{}, false, nil
}

func readChain(path string) ([]line, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseChain(data)
}

func parseChain(data []byte) ([]line, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if data[len(data)-1] != '\n' {
		return nil, &chainError{
			pos:    bytesCountLines(data),
			reason: "file does not end with a newline",
		}
	}
	parts := strings.Split(string(data[:len(data)-1]), "\n")
	out := make([]line, 0, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, &chainError{pos: i + 1, reason: "line is empty"}
		}
		ln, err := parseLine(part)
		if err != nil {
			ce := err.(*chainError)
			ce.pos = i + 1
			ce.id = ""
			return nil, ce
		}
		out = append(out, ln)
	}
	return out, nil
}

func parseLine(text string) (line, error) {
	var d diskLine
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return line{}, &chainError{reason: "line is not JSON"}
	}
	if _, err := dec.Token(); err == nil || !errors.Is(err, io.EOF) {
		return line{}, &chainError{reason: "line is not JSON"}
	}
	if strings.TrimSpace(d.ID) == "" {
		return line{}, &chainError{reason: "change id is empty"}
	}
	if d.Sequence < 1 {
		return line{}, &chainError{reason: "sequence is not valid"}
	}
	when, err := time.Parse(time.RFC3339Nano, d.Time)
	if err != nil {
		return line{}, &chainError{reason: "time is not RFC3339"}
	}
	if strings.TrimSpace(d.Request.TicketID) == "" {
		return line{}, &chainError{reason: "ticket id is empty"}
	}
	if strings.TrimSpace(d.Request.Reason) == "" {
		return line{}, &chainError{reason: "reason is empty"}
	}
	if strings.TrimSpace(d.Requester) == "" {
		return line{}, &chainError{reason: "requester is empty"}
	}
	if strings.TrimSpace(d.Approver) == "" {
		return line{}, &chainError{reason: "approver is empty"}
	}
	if strings.TrimSpace(d.CommitSHA) == "" {
		return line{}, &chainError{reason: "commit sha is empty"}
	}
	if !validHash(d.Hash) {
		return line{}, &chainError{reason: "content hash is not valid"}
	}
	if d.PrevHash != "" && !validHash(d.PrevHash) {
		return line{}, &chainError{reason: "previous hash is not valid"}
	}
	for i, link := range d.State {
		if strings.TrimSpace(link.ResourceID) == "" || link.Version < 1 {
			return line{}, &chainError{reason: fmt.Sprintf("inventory link %d is not valid", i)}
		}
	}
	if d.Policy == nil {
		d.Policy = []PolicyResult{}
	}
	if d.State == nil {
		d.State = []StateLink{}
	}
	if len(d.Plan) == 0 {
		d.Plan = json.RawMessage("null")
	}
	return line{
		ID:        d.ID,
		Sequence:  d.Sequence,
		Time:      d.Time,
		When:      when.UTC(),
		Request:   d.Request,
		Requester: d.Requester,
		Approver:  d.Approver,
		CommitSHA: d.CommitSHA,
		Plan:      d.Plan,
		Policy:    d.Policy,
		CI:        d.CI,
		Apply:     d.Apply,
		State:     d.State,
		PrevHash:  d.PrevHash,
		Hash:      d.Hash,
	}, nil
}

func validHash(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}

func bytesCountLines(data []byte) int {
	n := 1
	for _, b := range data {
		if b == '\n' {
			n++
		}
	}
	return n
}

func brokenError(br Break) error {
	return fmt.Errorf("%w: line %d: %s: %s", ErrCorrupt, br.Position, br.ID, br.Reason)
}

func ready(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	return ctx.Err()
}

// Redacted is the marker that replaces a secret value.
// The marker is the inventory marker.
const Redacted = inventory.Redacted
