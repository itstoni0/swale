package ledger_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/ledger"
)

const (
	secretValue = "example-password-value"
	accountID   = "111122223333"
)

var fixedTime = time.Date(2026, 12, 4, 21, 15, 0, 0, time.UTC)

func sampleInput() ledger.Input {
	return ledger.Input{
		ID:   "chg-100",
		Time: fixedTime,
		Request: ledger.Request{
			TicketID: "CHG-1001",
			Reason:   "add a private subnet",
		},
		Requester: "ada",
		Approver:  "ben",
		CommitSHA: "0123456789abcdef0123456789abcdef01234567",
		Plan: []byte(`{
			"engine": "postgres",
			"password": "` + secretValue + `",
			"note": "a<b",
			"account": "` + accountID + `"
		}`),
		Policy: []ledger.PolicyResult{{
			RuleID: "NET-1",
			Result: "pass",
			Reason: "the subnet is private",
		}},
		CI:    ledger.CIRun{ID: "run-100", URL: "https://ci.example/run-100"},
		Apply: ledger.ApplyResult{Status: "succeeded", Detail: "apply finished"},
		State: []ledger.StateLink{{
			ResourceID: "aws_vpc/vpc-b",
			Version:    1,
		}, {
			ResourceID: "aws_subnet/subnet-a",
			Version:    2,
		}, {
			ResourceID: "aws_subnet/subnet-a",
			Version:    1,
		}},
	}
}

func openLedger(t *testing.T) (*ledger.Ledger, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ledger")
	lg, err := ledger.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return lg, dir
}

func mustAppend(t *testing.T, lg *ledger.Ledger, in ledger.Input) ledger.Record {
	t.Helper()
	rec, err := lg.Append(context.Background(), in)
	if err != nil {
		t.Fatalf("Append(%s): %v", in.ID, err)
	}
	return rec
}

func chainPath(dir string) string {
	return filepath.Join(dir, "chain.jsonl")
}

func chainBytes(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(chainPath(dir))
	if err != nil {
		t.Fatalf("read chain: %v", err)
	}
	return data
}

func TestOpenRejectsBadPath(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		_, err := ledger.Open("  ")
		if !errors.Is(err, ledger.ErrEmptyPath) {
			t.Fatalf("Open: %v", err)
		}
	})

	t.Run("file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ledger.Open(path)
		if !errors.Is(err, ledger.ErrNotDirectory) {
			t.Fatalf("Open: %v", err)
		}
	})

	t.Run("stat error", func(t *testing.T) {
		blocked := filepath.Join(t.TempDir(), "blocked")
		if err := os.Mkdir(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		hidden := filepath.Join(blocked, "ledger")
		if err := os.Mkdir(hidden, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(blocked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
		_, err := ledger.Open(hidden)
		if err == nil {
			t.Fatal("Open: got no error")
		}
		if errors.Is(err, ledger.ErrEmptyPath) || errors.Is(err, ledger.ErrNotDirectory) {
			t.Fatalf("Open: %v", err)
		}
	})

	t.Run("create error", func(t *testing.T) {
		blocked := filepath.Join(t.TempDir(), "blocked")
		if err := os.Mkdir(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(blocked, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
		_, err := ledger.Open(filepath.Join(blocked, "ledger"))
		if err == nil {
			t.Fatal("Open: got no error")
		}
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Open: %v", err)
		}
	})
}

func TestOpenExistingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ledger")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Open(dir); err != nil {
		t.Fatalf("Open: %v", err)
	}
}

func TestStoreModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not record a POSIX file mode")
	}
	lg, dir := openLedger(t)
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %o, want 700", info.Mode().Perm())
	}
	mustAppend(t, lg, sampleInput())
	fileInfo, err := os.Stat(chainPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %o, want 600", fileInfo.Mode().Perm())
	}
}

func TestAppendRecordsChange(t *testing.T) {
	lg, dir := openLedger(t)
	in := sampleInput()
	in.ID = "  chg-100  "
	in.Requester = "  ada  "
	in.Approver = "  ben  "
	in.CommitSHA = "  0123456789abcdef0123456789abcdef01234567  "
	in.Request.TicketID = "  CHG-1001  "
	in.Request.Reason = "  add a private subnet  "
	in.Time = time.Date(2026, 12, 4, 23, 15, 0, 0, time.FixedZone("EEST", 2*60*60))
	callerPlan := append([]byte(nil), in.Plan...)
	callerState := append([]ledger.StateLink(nil), in.State...)
	callerPolicy := append([]ledger.PolicyResult(nil), in.Policy...)

	rec := mustAppend(t, lg, in)
	if !bytes.Equal(in.Plan, callerPlan) {
		t.Fatal("Append changed the caller plan")
	}
	if !reflect.DeepEqual(in.State, callerState) || !reflect.DeepEqual(in.Policy, callerPolicy) {
		t.Fatal("Append changed the caller slices")
	}
	callerPolicy[0].Result = "fail"
	if rec.Policy[0].Result != "pass" {
		t.Fatal("the stored policy shares the caller slice")
	}

	if rec.ID != "chg-100" || rec.Sequence != 1 {
		t.Fatalf("record id %s sequence %d", rec.ID, rec.Sequence)
	}
	if rec.Requester != "ada" || rec.Approver != "ben" {
		t.Fatalf("people %s %s", rec.Requester, rec.Approver)
	}
	if rec.Request.TicketID != "CHG-1001" || rec.Request.Reason != "add a private subnet" {
		t.Fatalf("request %+v", rec.Request)
	}
	if rec.CommitSHA != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("commit %s", rec.CommitSHA)
	}
	if !rec.Time.Equal(fixedTime) || rec.Time.Location() != time.UTC {
		t.Fatalf("time %s", rec.Time)
	}
	if rec.PrevHash != "" {
		t.Fatalf("prev hash %q, want empty", rec.PrevHash)
	}
	if len(rec.Hash) != 64 {
		t.Fatalf("hash %q", rec.Hash)
	}
	wantState := []ledger.StateLink{
		{ResourceID: "aws_subnet/subnet-a", Version: 1},
		{ResourceID: "aws_subnet/subnet-a", Version: 2},
		{ResourceID: "aws_vpc/vpc-b", Version: 1},
	}
	if !reflect.DeepEqual(rec.State, wantState) {
		t.Fatalf("state %+v", rec.State)
	}
	if bytes.Contains(rec.Plan, []byte(secretValue)) {
		t.Fatalf("plan holds the secret: %s", rec.Plan)
	}
	if !bytes.Contains(rec.Plan, []byte(ledger.Redacted)) {
		t.Fatalf("plan has no redaction marker: %s", rec.Plan)
	}
	if !bytes.Contains(rec.Plan, []byte(`"engine":"postgres"`)) {
		t.Fatalf("plan lost a plain field: %s", rec.Plan)
	}
	if !bytes.Contains(rec.Plan, []byte(`"account":"`+accountID+`"`)) {
		t.Fatalf("plan lost the account: %s", rec.Plan)
	}
	if !bytes.Contains(rec.Plan, []byte(`\u003c`)) {
		t.Fatalf("plan did not escape <: %s", rec.Plan)
	}

	data := chainBytes(t, dir)
	if bytes.Contains(data, []byte(secretValue)) {
		t.Fatalf("chain holds the secret:\n%s", data)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("chain does not end with a newline")
	}
	if bytes.Contains(data, []byte("+02:00")) {
		t.Fatalf("chain keeps the input offset:\n%s", data)
	}
	if !bytes.Contains(data, []byte("2026-12-04T21:15:00Z")) {
		t.Fatalf("chain time is not UTC:\n%s", data)
	}

	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad || br.Position != 0 {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}

	again, err := ledger.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := again.Get(context.Background(), " chg-100 ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash != rec.Hash || !got.Time.Equal(rec.Time) {
		t.Fatalf("reopen %+v", got)
	}
}

func TestAppendUsesCurrentTime(t *testing.T) {
	lg, _ := openLedger(t)
	in := sampleInput()
	in.Time = time.Time{}
	start := time.Now().Add(-time.Second)
	rec := mustAppend(t, lg, in)
	if rec.Time.Location() != time.UTC {
		t.Fatalf("zone %s", rec.Time.Location())
	}
	if rec.Time.Before(start) || rec.Time.After(time.Now().Add(time.Second)) {
		t.Fatalf("time %s", rec.Time)
	}
}

func TestAppendRejectsInvalidInput(t *testing.T) {
	lg, dir := openLedger(t)
	base := sampleInput()
	cases := []struct {
		name    string
		input   ledger.Input
		wantErr error
	}{
		{name: "id", input: func() ledger.Input { in := base; in.ID = " "; return in }(), wantErr: ledger.ErrEmptyID},
		{name: "ticket", input: func() ledger.Input { in := base; in.Request.TicketID = ""; return in }(), wantErr: ledger.ErrEmptyTicket},
		{name: "reason", input: func() ledger.Input { in := base; in.Request.Reason = " "; return in }(), wantErr: ledger.ErrEmptyReason},
		{name: "requester", input: func() ledger.Input { in := base; in.Requester = ""; return in }(), wantErr: ledger.ErrEmptyRequester},
		{name: "approver", input: func() ledger.Input { in := base; in.Approver = ""; return in }(), wantErr: ledger.ErrEmptyApprover},
		{name: "commit", input: func() ledger.Input { in := base; in.CommitSHA = ""; return in }(), wantErr: ledger.ErrEmptyCommit},
		{name: "plan", input: func() ledger.Input { in := base; in.Plan = []byte("{"); return in }(), wantErr: ledger.ErrBadPlan},
		{name: "plan extra", input: func() ledger.Input { in := base; in.Plan = []byte(`{"a":1}{"b":2}`); return in }(), wantErr: ledger.ErrBadPlan},
		{name: "plan tail", input: func() ledger.Input { in := base; in.Plan = []byte(`{"a":1} !!!`); return in }(), wantErr: ledger.ErrBadPlan},
		{name: "state id", input: func() ledger.Input {
			in := base
			in.State = []ledger.StateLink{{ResourceID: "  ", Version: 1}}
			return in
		}(), wantErr: ledger.ErrBadState},
		{name: "state version", input: func() ledger.Input {
			in := base
			in.State = []ledger.StateLink{{ResourceID: "aws_vpc/vpc-1", Version: 0}}
			return in
		}(), wantErr: ledger.ErrBadState},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lg.Append(context.Background(), tc.input)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Append: %v, want %v", err, tc.wantErr)
			}
		})
	}
	if _, err := os.Stat(chainPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("chain file exists: %v", err)
	}
}

func TestAppendDoesNotChangeOrDelete(t *testing.T) {
	lg, dir := openLedger(t)
	first := sampleInput()
	second := sampleInput()
	second.ID = "chg-200"
	second.Time = fixedTime.Add(time.Hour)
	second.Request.Reason = "reason-token-two"
	third := sampleInput()
	third.ID = "chg-300"
	third.Time = fixedTime.Add(2 * time.Hour)
	third.Request.Reason = "reason-token-three"

	one := mustAppend(t, lg, first)
	two := mustAppend(t, lg, second)
	if two.Sequence != 2 || two.PrevHash != one.Hash {
		t.Fatalf("second record %+v", two)
	}
	prefix := chainBytes(t, dir)
	three := mustAppend(t, lg, third)
	if three.Sequence != 3 || three.PrevHash != two.Hash {
		t.Fatalf("third record %+v", three)
	}
	full := chainBytes(t, dir)
	if !bytes.HasPrefix(full, prefix) {
		t.Fatal("Append changed an old record")
	}
	lines := bytes.Split(bytes.TrimSuffix(full, []byte("\n")), []byte("\n"))
	if len(lines) != 3 {
		t.Fatalf("lines %d, want 3", len(lines))
	}

	again := chainBytes(t, dir)
	dup := second
	dup.Request.Reason = "a different reason"
	_, err := lg.Append(context.Background(), dup)
	if !errors.Is(err, ledger.ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if !bytes.Equal(chainBytes(t, dir), again) {
		t.Fatal("a duplicate id changed the chain")
	}

	list, err := lg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != "chg-100" || list[2].ID != "chg-300" {
		t.Fatalf("list %+v", list)
	}
}

func TestSamePersonDoesNotReject(t *testing.T) {
	lg, _ := openLedger(t)
	same := sampleInput()
	same.Requester = "ada"
	same.Approver = "ada"
	rec := mustAppend(t, lg, same)
	findings := ledger.SamePerson([]ledger.Record{rec})
	if len(findings) != 1 || findings[0].ID != rec.ID || findings[0].Requester != "ada" {
		t.Fatalf("findings %+v", findings)
	}
	dest := filepath.Join(t.TempDir(), "bundle")
	if err := lg.Export(context.Background(), dest, rec.ID); err != nil {
		t.Fatal(err)
	}
	var index struct {
		SamePerson bool `json:"same_person"`
	}
	readJSON(t, filepath.Join(dest, "index.json"), &index)
	if !index.SamePerson {
		t.Fatal("same_person is false")
	}

	other := sampleInput()
	other.ID = "chg-200"
	other.Requester = "ada"
	other.Approver = "ben"
	second := mustAppend(t, lg, other)
	if len(ledger.SamePerson([]ledger.Record{second})) != 0 {
		t.Fatal("different people produced a finding")
	}
	if len(ledger.SamePerson(nil)) != 0 {
		t.Fatal("nil records produced a finding")
	}
	empty := ledger.SamePerson([]ledger.Record{{ID: "x", Requester: "", Approver: ""}})
	if len(empty) != 0 {
		t.Fatalf("empty requester produced %+v", empty)
	}
	two := ledger.SamePerson([]ledger.Record{rec, rec})
	if len(two) != 2 {
		t.Fatalf("findings %d", len(two))
	}
}

func TestVerifyDetectsTampering(t *testing.T) {
	lg, dir := openLedger(t)
	first := sampleInput()
	second := sampleInput()
	second.ID = "chg-200"
	second.Request.Reason = "reason-token-two"
	second.Time = fixedTime.Add(time.Hour)
	third := sampleInput()
	third.ID = "chg-300"
	third.Request.Reason = "reason-token-three"
	third.Time = fixedTime.Add(2 * time.Hour)
	mustAppend(t, lg, first)
	mustAppend(t, lg, second)
	mustAppend(t, lg, third)

	original := chainBytes(t, dir)
	lines := bytes.Split(bytes.TrimSuffix(original, []byte("\n")), []byte("\n"))

	t.Run("change", func(t *testing.T) {
		edited := append([][]byte(nil), lines...)
		edited[1] = bytes.Replace(edited[1], []byte("reason-token-two"), []byte("reason-token-xxx"), 1)
		writeLines(t, dir, edited)
		expectBreak(t, lg, dir, 2, "chg-200", ledger.ReasonContentHash)
		expectReadRejected(t, lg)
	})

	t.Run("delete", func(t *testing.T) {
		kept := [][]byte{lines[0], lines[2]}
		writeLines(t, dir, kept)
		expectBreak(t, lg, dir, 2, "chg-300", ledger.ReasonPrevHash)
	})

	t.Run("reorder", func(t *testing.T) {
		swapped := [][]byte{lines[0], lines[2], lines[1]}
		writeLines(t, dir, swapped)
		expectBreak(t, lg, dir, 2, "chg-300", ledger.ReasonPrevHash)
	})

	writeLines(t, dir, lines)
	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad {
		t.Fatalf("restored chain: broken=%v %+v err=%v", bad, br, err)
	}
}

func TestVerifyRejectsABrokenLine(t *testing.T) {
	lg, dir := openLedger(t)
	mustAppend(t, lg, sampleInput())
	data := chainBytes(t, dir)
	if err := os.WriteFile(chainPath(dir), append(data, []byte("{\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	br, bad, err := lg.Verify(context.Background())
	if err != nil || !bad {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	if br.Position != 2 || br.Reason != "line is not JSON" {
		t.Fatalf("break %+v", br)
	}

	if err := os.WriteFile(chainPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	br, bad, err = lg.Verify(context.Background())
	if err != nil || !bad || br.Position != 1 {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	if br.Reason != "file does not end with a newline" {
		t.Fatalf("reason %q", br.Reason)
	}
}

func TestEmptyLedger(t *testing.T) {
	lg, _ := openLedger(t)
	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad || br != (ledger.Break{}) {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	list, err := lg.List(context.Background())
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("list %#v err %v", list, err)
	}
	_, err = lg.Get(context.Background(), "chg-100")
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("Get: %v", err)
	}
	_, err = lg.Get(context.Background(), " ")
	if !errors.Is(err, ledger.ErrEmptyID) {
		t.Fatalf("Get empty: %v", err)
	}
}

func TestStateLinkUsesInventoryID(t *testing.T) {
	resourceID, err := inventory.ResourceID(inventory.Resource{
		Type: "aws_vpc",
		ID:   "vpc-0a1b2c3d",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resourceID != "aws_vpc/vpc-0a1b2c3d" {
		t.Fatalf("resource id %s", resourceID)
	}
	lg, _ := openLedger(t)
	in := sampleInput()
	in.State = []ledger.StateLink{{
		ResourceID: "  " + resourceID + "  ",
		Version:    3,
	}}
	rec := mustAppend(t, lg, in)
	if len(rec.State) != 1 || rec.State[0].ResourceID != resourceID || rec.State[0].Version != 3 {
		t.Fatalf("state %+v", rec.State)
	}
}

func TestExportBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not record a POSIX file mode")
	}
	lg, _ := openLedger(t)
	rec := mustAppend(t, lg, sampleInput())
	dest := filepath.Join(t.TempDir(), "bundle")
	if err := lg.Export(context.Background(), dest, " chg-100 "); err != nil {
		t.Fatalf("Export: %v", err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("bundle mode %o", info.Mode().Perm())
	}
	assertBundle(t, dest, rec, false)
	if err := lg.Export(context.Background(), dest, rec.ID); !errors.Is(err, ledger.ErrNotEmpty) {
		t.Fatalf("second export: %v", err)
	}
}

func TestExportMinimalRecord(t *testing.T) {
	lg, _ := openLedger(t)
	in := sampleInput()
	in.Plan = nil
	in.Policy = nil
	in.State = nil
	in.CI = ledger.CIRun{}
	in.Apply = ledger.ApplyResult{}
	rec := mustAppend(t, lg, in)
	if string(rec.Plan) != "null" {
		t.Fatalf("plan %s", rec.Plan)
	}
	dest := filepath.Join(t.TempDir(), "bundle")
	if err := lg.Export(context.Background(), dest, rec.ID); err != nil {
		t.Fatal(err)
	}
	assertBundle(t, dest, rec, false)
}

func TestExportRejectsMissingChange(t *testing.T) {
	lg, _ := openLedger(t)
	mustAppend(t, lg, sampleInput())
	dest := filepath.Join(t.TempDir(), "bundle")
	err := lg.Export(context.Background(), dest, "missing")
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("Export: %v", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("dest exists: %v", statErr)
	}
	if err := lg.Export(context.Background(), dest, " "); !errors.Is(err, ledger.ErrEmptyID) {
		t.Fatalf("empty id: %v", err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lg.Export(context.Background(), file, "chg-100"); !errors.Is(err, ledger.ErrNotDirectory) {
		t.Fatalf("file dest: %v", err)
	}
	if err := lg.Export(context.Background(), " ", "chg-100"); !errors.Is(err, ledger.ErrEmptyPath) {
		t.Fatalf("empty dest: %v", err)
	}
}

func TestExportRange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not record a POSIX file mode")
	}
	lg, _ := openLedger(t)
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	ids := []string{"chg-1", "chg-2", "chg-3"}
	times := []time.Time{day, day.Add(12 * time.Hour), day.Add(24 * time.Hour)}
	for i, id := range ids {
		in := sampleInput()
		in.ID = id
		in.Time = times[i]
		in.Requester = "ada"
		in.Approver = "ben"
		mustAppend(t, lg, in)
	}
	start := time.Date(2026, 12, 4, 2, 0, 0, 0, time.FixedZone("EEST", 2*60*60))
	end := day.Add(24 * time.Hour)
	dest := filepath.Join(t.TempDir(), "range")
	got, err := lg.ExportRange(context.Background(), dest, start, end)
	if err != nil {
		t.Fatalf("ExportRange: %v", err)
	}
	if len(got) != 2 || got[0].ID != "chg-1" || got[1].ID != "chg-2" {
		t.Fatalf("records %+v", got)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("range mode %o", info.Mode().Perm())
	}
	var index struct {
		Start   string `json:"start"`
		End     string `json:"end"`
		Changes []struct {
			ID        string `json:"id"`
			Directory string `json:"directory"`
			Hash      string `json:"hash"`
		} `json:"changes"`
	}
	readJSON(t, filepath.Join(dest, "index.json"), &index)
	if index.Start != "2026-12-04T00:00:00Z" || index.End != "2026-12-05T00:00:00Z" {
		t.Fatalf("range %s %s", index.Start, index.End)
	}
	if len(index.Changes) != 2 || index.Changes[0].ID != "chg-1" || index.Changes[1].ID != "chg-2" {
		t.Fatalf("index %+v", index.Changes)
	}
	for _, change := range index.Changes {
		sub := filepath.Join(dest, change.Directory)
		subInfo, err := os.Stat(sub)
		if err != nil {
			t.Fatal(err)
		}
		if subInfo.Mode().Perm() != 0o700 {
			t.Fatalf("sub mode %o", subInfo.Mode().Perm())
		}
		if _, err := os.Stat(filepath.Join(sub, "index.json")); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(change.Directory, "chg-") {
			t.Fatalf("directory name %s is the change id", change.Directory)
		}
	}

	emptyDest := filepath.Join(t.TempDir(), "empty")
	none, err := lg.ExportRange(context.Background(), emptyDest, day.Add(-2*time.Hour), day.Add(-time.Hour))
	if err != nil || len(none) != 0 {
		t.Fatalf("empty range %+v err %v", none, err)
	}
	readJSON(t, filepath.Join(emptyDest, "index.json"), &index)
	if len(index.Changes) != 0 {
		t.Fatalf("empty index %+v", index.Changes)
	}
}

func TestExportRangeRejectsBadRange(t *testing.T) {
	lg, _ := openLedger(t)
	start := fixedTime
	dest := filepath.Join(t.TempDir(), "bad")
	_, err := lg.ExportRange(context.Background(), dest, start, start)
	if !errors.Is(err, ledger.ErrBadRange) {
		t.Fatalf("equal: %v", err)
	}
	_, err = lg.ExportRange(context.Background(), dest, start, start.Add(-time.Hour))
	if !errors.Is(err, ledger.ErrBadRange) {
		t.Fatalf("reverse: %v", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("dest exists: %v", statErr)
	}
	_, err = lg.ExportRange(context.Background(), " ", start, start.Add(time.Hour))
	if !errors.Is(err, ledger.ErrEmptyPath) {
		t.Fatalf("empty path: %v", err)
	}
}

func TestReadError(t *testing.T) {
	lg, dir := openLedger(t)
	mustAppend(t, lg, sampleInput())
	if err := os.Chmod(chainPath(dir), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(chainPath(dir), 0o600) })

	_, err := lg.Append(context.Background(), func() ledger.Input {
		in := sampleInput()
		in.ID = "chg-200"
		return in
	}())
	if err == nil || errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("Append: %v", err)
	}
	_, _, err = lg.Verify(context.Background())
	if err == nil {
		t.Fatal("Verify: got no error")
	}
	if _, err := lg.Get(context.Background(), "chg-100"); err == nil {
		t.Fatal("Get: got no error")
	}
	if _, err := lg.List(context.Background()); err == nil {
		t.Fatal("List: got no error")
	}
	if err := lg.Export(context.Background(), filepath.Join(t.TempDir(), "out"), "chg-100"); err == nil {
		t.Fatal("Export: got no error")
	}
	if _, err := lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedTime, fixedTime.Add(time.Hour)); err == nil {
		t.Fatal("ExportRange: got no error")
	}
}

func TestExportReadDirError(t *testing.T) {
	lg, _ := openLedger(t)
	mustAppend(t, lg, sampleInput())
	dest := filepath.Join(t.TempDir(), "bundle")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dest, 0o700) })
	err := lg.Export(context.Background(), dest, "chg-100")
	if err == nil || errors.Is(err, ledger.ErrNotEmpty) || errors.Is(err, ledger.ErrNotDirectory) {
		t.Fatalf("Export: %v", err)
	}
}

func TestNilAndCanceledContext(t *testing.T) {
	lg, dir := openLedger(t)
	start := fixedTime
	end := start.Add(time.Hour)
	calls := []struct {
		name string
		call func(context.Context) error
	}{
		{name: "append", call: func(ctx context.Context) error {
			_, err := lg.Append(ctx, sampleInput())
			return err
		}},
		{name: "get", call: func(ctx context.Context) error {
			_, err := lg.Get(ctx, "chg-100")
			return err
		}},
		{name: "list", call: func(ctx context.Context) error {
			_, err := lg.List(ctx)
			return err
		}},
		{name: "verify", call: func(ctx context.Context) error {
			_, _, err := lg.Verify(ctx)
			return err
		}},
		{name: "export", call: func(ctx context.Context) error {
			return lg.Export(ctx, filepath.Join(t.TempDir(), "bundle"), "chg-100")
		}},
		{name: "range", call: func(ctx context.Context) error {
			_, err := lg.ExportRange(ctx, filepath.Join(t.TempDir(), "range"), start, end)
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name+" nil", func(t *testing.T) {
			err := tc.call(nil)
			if !errors.Is(err, ledger.ErrNilContext) {
				t.Fatalf("%v", err)
			}
		})
		t.Run(tc.name+" canceled", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			err := tc.call(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%v", err)
			}
		})
	}
	if _, err := os.Stat(chainPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a canceled append created the chain")
	}
}

func TestConcurrentAppend(t *testing.T) {
	lg, _ := openLedger(t)
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for _, id := range []string{"chg-a", "chg-b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			in := sampleInput()
			in.ID = id
			_, err := lg.Append(context.Background(), in)
			errCh <- err
		}(id)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	list, err := lg.List(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("list %+v err %v", list, err)
	}
}

func writeLines(t *testing.T, dir string, lines [][]byte) {
	t.Helper()
	var buf bytes.Buffer
	for _, line := range lines {
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(chainPath(dir), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectBreak(t *testing.T, lg *ledger.Ledger, dir string, position int, id, reason string) {
	t.Helper()
	br, bad, err := lg.Verify(context.Background())
	if err != nil || !bad {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	if br.Position != position || br.ID != id || br.Reason != reason {
		t.Fatalf("break %+v", br)
	}
	before, err := os.ReadFile(chainPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	in := sampleInput()
	in.ID = "chg-new"
	if _, err := lg.Append(context.Background(), in); !errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("Append on a broken chain: %v", err)
	}
	after, err := os.ReadFile(chainPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatal("Append wrote on a broken chain")
	}
}

func expectReadRejected(t *testing.T, lg *ledger.Ledger) {
	t.Helper()
	if _, err := lg.Get(context.Background(), "chg-100"); !errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("Get: %v", err)
	}
	if _, err := lg.List(context.Background()); !errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("List: %v", err)
	}
	if err := lg.Export(context.Background(), filepath.Join(t.TempDir(), "out"), "chg-100"); !errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("Export: %v", err)
	}
	if _, err := lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedTime, fixedTime.Add(3*time.Hour)); !errors.Is(err, ledger.ErrCorrupt) {
		t.Fatalf("ExportRange: %v", err)
	}
}

func assertBundle(t *testing.T, dir string, rec ledger.Record, same bool) {
	t.Helper()
	if runtime.GOOS != "windows" {
		for _, name := range []string{"index.json", "plan.json"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %o", name, info.Mode().Perm())
			}
		}
	}
	plan, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plan, []byte(secretValue)) {
		t.Fatalf("bundle holds the secret: %s", plan)
	}
	sum := sha256.Sum256(plan)
	var index struct {
		ChangeID   string `json:"change_id"`
		SamePerson bool   `json:"same_person"`
		Hash       string `json:"hash"`
		PrevHash   string `json:"prev_hash"`
		Files      []struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
		Controls []ledger.Control `json:"controls"`
		Record   struct {
			ID       string `json:"id"`
			Hash     string `json:"hash"`
			Approver string `json:"approver"`
		} `json:"record"`
	}
	readJSON(t, filepath.Join(dir, "index.json"), &index)
	if index.ChangeID != rec.ID || index.Hash != rec.Hash || index.PrevHash != rec.PrevHash {
		t.Fatalf("index %+v", index)
	}
	if index.SamePerson != same {
		t.Fatalf("same_person %v", index.SamePerson)
	}
	if len(index.Files) != 1 || index.Files[0].Name != "plan.json" || index.Files[0].SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("files %+v", index.Files)
	}
	if index.Record.ID != rec.ID || index.Record.Hash != rec.Hash {
		t.Fatalf("record %+v", index.Record)
	}
	seen := map[string]bool{}
	for _, control := range index.Controls {
		seen[control.Control] = true
		if control.Item == "" || len(control.Fields) == 0 {
			t.Fatalf("control %+v", control)
		}
	}
	for _, id := range []string{"PCI-DSS-6.5.1", "PCI-DSS-6.5.4", "SOC2-CC8.1"} {
		if !seen[id] {
			t.Fatalf("index has no %s", id)
		}
	}
	if !reflect.DeepEqual(index.Controls, ledger.Controls()) {
		t.Fatal("bundle controls differ from Controls()")
	}
}

func readJSON(t *testing.T, path string, dest any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dest); err != nil {
		t.Fatalf("json %s: %v", path, err)
	}
}

// TestVerifyLedgerWrittenBeforeAccessKeyIDRule checks a chain that the ledger wrote before it redacted access_key_id.
// The fixture holds the plain value AKIAEXAMPLE in two records.
// The hash covers the stored plan, so the ledger must not change the stored plan on read.
func TestVerifyLedgerWrittenBeforeAccessKeyIDRule(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "before-access-key-id", "chain.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lg, dir := openLedger(t)
	if err := os.WriteFile(chainPath(dir), fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad {
		t.Fatalf("old chain: broken=%v %+v err=%v", bad, br, err)
	}
	recs, err := lg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || !bytes.Contains(recs[0].Plan, []byte(`"access_key_id":"AKIAEXAMPLE"`)) {
		t.Fatalf("old records changed on read: %+v", recs)
	}

	in := sampleInput()
	in.ID = "chg-3"
	in.Plan = []byte(`{"access_key_id":"AKIAEXAMPLE3","Aws_Access_Key_Id":"AKIAEXAMPLE4","kms_key_id":"key-1"}`)
	rec := mustAppend(t, lg, in)
	if rec.PrevHash != recs[1].Hash {
		t.Fatalf("prev hash %q, want %q", rec.PrevHash, recs[1].Hash)
	}
	want := `{"Aws_Access_Key_Id":"` + ledger.Redacted + `","access_key_id":"` + ledger.Redacted + `","kms_key_id":"key-1"}`
	if string(rec.Plan) != want {
		t.Fatalf("plan %s, want %s", rec.Plan, want)
	}
	data := chainBytes(t, dir)
	if bytes.Contains(data, []byte("AKIAEXAMPLE3")) || bytes.Contains(data, []byte("AKIAEXAMPLE4")) {
		t.Fatalf("chain holds a new access key id:\n%s", data)
	}
	if !bytes.HasPrefix(data, fixture) {
		t.Fatal("append changed an old record")
	}
	br, bad, err = lg.Verify(context.Background())
	if err != nil || bad {
		t.Fatalf("mixed chain: broken=%v %+v err=%v", bad, br, err)
	}
}
