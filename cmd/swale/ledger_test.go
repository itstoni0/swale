package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/ledger"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// secretValue is a fake secret in a test plan.
const secretValue = "example-db-password-value"

// testPlan is Terraform plan JSON with two secret values.
// Terraform marks one value as sensitive.
// The field name marks the other value.
const testPlan = `{
  "format_version": "1.2",
  "resource_changes": [{
    "address": "aws_db_instance.main",
    "change": {
      "actions": ["update"],
      "before": {"engine": "postgres", "password": "old-` + secretValue + `"},
      "after": {"engine": "postgres", "password": "` + secretValue + `", "master_user_secret": "` + secretValue + `"},
      "after_sensitive": {"password": true}
    }
  }]
}`

// requestJSON returns one change request file body.
func requestJSON(id, requester, approver string) string {
	return `{
  "id": "` + id + `",
  "request": {"ticket_id": "CHG-1", "reason": "rotate the database password"},
  "requester": "` + requester + `",
  "approver": "` + approver + `",
  "commit_sha": "0123456789abcdef0123456789abcdef01234567",
  "policy": [{"rule_id": "RDS-1", "result": "pass", "reason": "storage is encrypted"}],
  "ci_run": {"id": "run-1", "url": "https://ci.example/run-1"},
  "apply": {"status": "succeeded", "detail": "the pipeline applied the plan"},
  "state": [{"resource_id": "aws_db_instance/main", "version": 2}]
}`
}

// writeFile writes body to name under dir and returns the path.
func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// appendChange runs swale ledger append and returns the decoded output.
func appendChange(t *testing.T, dir, id, requester, approver string) appendResult {
	t.Helper()
	in := t.TempDir()
	plan := writeFile(t, in, "plan.json", testPlan)
	req := writeFile(t, in, "request.json", requestJSON(id, requester, approver))
	var out bytes.Buffer
	if err := run(t.Context(), []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", req}, &out); err != nil {
		t.Fatalf("append %s: %v", id, err)
	}
	var res appendResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("append output %q: %v", out.String(), err)
	}
	return res
}

func chainPath(dir string) string {
	return filepath.Join(dir, ledgerDir, "chain.jsonl")
}

func TestLedgerAppendRedactsPlan(t *testing.T) {
	dir := t.TempDir()
	res := appendChange(t, dir, "chg-1", "ada", "ben")
	if res.ID != "chg-1" || res.Sequence != 1 || res.PrevHash != "" || len(res.Hash) != 64 || res.SamePerson {
		t.Fatalf("append result = %+v", res)
	}
	data, err := os.ReadFile(chainPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(secretValue)) {
		t.Fatalf("the ledger stores the secret value: %s", data)
	}
	if got := bytes.Count(data, []byte(inventory.Redacted)); got != 3 {
		t.Fatalf("the ledger has %d redaction markers, want 3: %s", got, data)
	}
	second := appendChange(t, dir, "chg-2", "ada", "ben")
	if second.Sequence != 2 || second.PrevHash != res.Hash {
		t.Fatalf("second append = %+v, want the previous hash %s", second, res.Hash)
	}
}

func TestLedgerVerifyReportsSamePerson(t *testing.T) {
	dir := t.TempDir()
	appendChange(t, dir, "chg-1", "ada", "ben")
	res := appendChange(t, dir, "chg-2", "ada", "ada")
	if !res.SamePerson {
		t.Fatalf("append did not report the same person: %+v", res)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"ledger", "verify", "-dir", dir}, &out); err != nil {
		t.Fatalf("verify: %v", err)
	}
	var got verifyResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Valid || got.Records != 2 || got.Head != res.Hash || got.Break != nil {
		t.Fatalf("verify result = %+v", got)
	}
	want := []dutyFinding{{ID: "chg-2", Sequence: 2, Requester: "ada", Approver: "ada"}}
	if len(got.SamePerson) != 1 || got.SamePerson[0] != want[0] {
		t.Fatalf("same person = %+v, want %+v", got.SamePerson, want)
	}
}

func TestLedgerVerifyEmptyLedger(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ledgerDir), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"ledger", "verify", "-dir", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"valid":true,"records":0,"head":"","same_person":[]}` {
		t.Fatalf("verify output = %s", got)
	}
}

func TestLedgerVerifyNamesTamperedRecord(t *testing.T) {
	for _, tc := range []struct {
		name, old, new, want string
	}{
		{name: "changed field", old: `"approver":"ben"`, new: `"approver":"eve"`, want: "ledger record chg-2 at line 2 is broken: content hash does not match"},
		{name: "broken JSON", old: `{"id":"chg-2"`, new: `{"id":"chg-2"x`, want: "ledger record at line 2 is broken: line is not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			appendChange(t, dir, "chg-1", "ada", "ben")
			appendChange(t, dir, "chg-2", "cy", "ben")
			appendChange(t, dir, "chg-3", "cy", "ben")
			data, err := os.ReadFile(chainPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.SplitAfter(string(data), "\n")
			if !strings.Contains(lines[1], tc.old) {
				t.Fatalf("line 2 has no %s: %s", tc.old, lines[1])
			}
			lines[1] = strings.Replace(lines[1], tc.old, tc.new, 1)
			if err := os.WriteFile(chainPath(dir), []byte(strings.Join(lines, "")), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err = run(t.Context(), []string{"ledger", "verify", "-dir", dir}, &out)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("verify error = %v, want %q", err, tc.want)
			}
			var got verifyResult
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Valid || got.Break == nil || got.Break.Line != 2 {
				t.Fatalf("verify result = %s", out.String())
			}
			// A broken ledger also blocks a new record and an export.
			if err := run(t.Context(), []string{"ledger", "export", "-dir", dir, "-id", "chg-1", "-out", t.TempDir()}, io.Discard); !errors.Is(err, ledger.ErrCorrupt) {
				t.Fatalf("export of a broken ledger = %v", err)
			}
		})
	}
}

func TestLedgerExport(t *testing.T) {
	dir := t.TempDir()
	appendChange(t, dir, "chg-1", "ada", "ada")
	dest := filepath.Join(t.TempDir(), "bundle")
	var out bytes.Buffer
	if err := run(t.Context(), []string{"ledger", "export", "-dir", dir, "-id", "chg-1", "-out", dest}, &out); err != nil {
		t.Fatal(err)
	}
	var got exportResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.ID != "chg-1" || got.Out != dest {
		t.Fatalf("export output = %s, %v", out.String(), err)
	}
	index, err := os.ReadFile(filepath.Join(dest, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(index, []byte(`"same_person": true`)) {
		t.Fatalf("the bundle does not report the same person: %s", index)
	}
	plan, err := os.ReadFile(filepath.Join(dest, "plan.json"))
	if err != nil || bytes.Contains(plan, []byte(secretValue)) || !bytes.Contains(plan, []byte(inventory.Redacted)) {
		t.Fatalf("bundle plan = %s, %v", plan, err)
	}
	if err := run(t.Context(), []string{"ledger", "export", "-dir", dir, "-id", "chg-1", "-out", dest}, io.Discard); !errors.Is(err, ledger.ErrNotEmpty) {
		t.Fatalf("export into a full directory = %v", err)
	}
	if err := run(t.Context(), []string{"ledger", "export", "-dir", dir, "-id", "chg-9", "-out", t.TempDir()}, io.Discard); !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("export of an unknown change = %v", err)
	}
}

func TestLedgerCLIErrors(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	in := t.TempDir()
	plan := writeFile(t, in, "plan.json", testPlan)
	req := writeFile(t, in, "request.json", requestJSON("chg-1", "ada", "ben"))
	missing := filepath.Join(in, "missing.json")
	notDir := writeFile(t, in, "file", "")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"ledger"}, want: "usage: swale ledger"},
		{args: []string{"ledger", "remove"}, want: `unknown ledger command "remove"`},
		{args: []string{"ledger", "verify", "-unknown"}, want: "flag provided but not defined"},
		{args: []string{"ledger", "verify", "-dir", dir, "extra"}, want: "unexpected positional argument"},
		{args: []string{"ledger", "verify", "-dir", dir}, want: "no ledger at"},
		{args: []string{"ledger", "verify", "-dir", notDir}, want: "not a directory"},
		{args: []string{"ledger", "export", "-dir", dir, "-id", "chg-1", "-out", t.TempDir()}, want: "no ledger at"},
		{args: []string{"ledger", "append", "-dir", dir, "-request", req}, want: "-plan is required"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan}, want: "-request is required"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", missing, "-request", req}, want: "read plan"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", missing}, want: "read request"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", writeFile(t, in, "bad-plan.json", "{"), "-request", req}, want: "plan JSON is not valid"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", writeFile(t, in, "bad.json", "{")}, want: "request file is not valid"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", writeFile(t, in, "unknown.json", `{"id":"chg-1","plan":{}}`)}, want: `unknown field "plan"`},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", writeFile(t, in, "two.json", `{"id":"a"} {"id":"b"}`)}, want: "extra data after the JSON value"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", writeFile(t, in, "trail.json", `{"id":"a"} x`)}, want: "request file is not valid"},
		{args: []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", writeFile(t, in, "empty.json", `{}`)}, want: "change id is empty"},
		{args: []string{"ledger", "append", "-dir", notDir, "-plan", plan, "-request", req}, want: "not a directory"},
	} {
		err := run(ctx, tc.args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error = %v, want %q", tc.args, err, tc.want)
		}
	}
	// A failed append writes no ledger.
	if _, err := os.Stat(filepath.Join(dir, ledgerDir, "chain.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed append wrote the chain file: %v", err)
	}
	appendChange(t, dir, "chg-1", "ada", "ben")
	if err := run(ctx, []string{"ledger", "append", "-dir", dir, "-plan", plan, "-request", req}, io.Discard); !errors.Is(err, ledger.ErrExists) {
		t.Fatalf("a duplicate change id = %v", err)
	}
	if err := run(ctx, []string{"ledger", "verify", "-dir", dir}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("verify encode error = %v", err)
	}

	// A chain file that Swale cannot read is an error, not a broken record.
	unreadable := t.TempDir()
	if err := os.MkdirAll(chainPath(unreadable), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := run(ctx, []string{"ledger", "verify", "-dir", unreadable}, &out)
	if err == nil || errors.As(err, new(chainBreak)) || out.Len() != 0 {
		t.Fatalf("verify of an unreadable chain = %v, %q", err, out.String())
	}
}

func TestLedgerMCPTools(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	a, b := mcp.NewInMemoryTransports()
	server, err := w.server().Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	text := func(res *mcp.CallToolResult) string {
		t.Helper()
		var parts []string
		for _, c := range res.Content {
			parts = append(parts, c.(*mcp.TextContent).Text)
		}
		return strings.Join(parts, "\n")
	}

	if res := call("ledger_verify", map[string]any{}); !res.IsError || !strings.Contains(text(res), "no ledger at") {
		t.Fatalf("verify without a ledger = %s", text(res))
	}
	in := t.TempDir()
	plan := writeFile(t, in, "plan.json", testPlan)
	req := writeFile(t, in, "request.json", requestJSON("chg-1", "ada", "ada"))
	res := call("ledger_append", map[string]any{"plan": plan, "request": req})
	if res.IsError || !strings.Contains(text(res), `"same_person":true`) {
		t.Fatalf("append = %s", text(res))
	}
	if res := call("ledger_append", map[string]any{"plan": plan, "request": req}); !res.IsError || !strings.Contains(text(res), "change id already exists") {
		t.Fatalf("duplicate append = %s", text(res))
	}
	res = call("ledger_verify", map[string]any{})
	if res.IsError || !strings.Contains(text(res), `"valid":true`) || !strings.Contains(text(res), `"id":"chg-1"`) {
		t.Fatalf("verify = %s", text(res))
	}
	dest := filepath.Join(t.TempDir(), "bundle")
	res = call("ledger_export", map[string]any{"id": "chg-1", "out": dest})
	if res.IsError {
		t.Fatalf("export = %s", text(res))
	}
	if _, err := os.Stat(filepath.Join(dest, "index.json")); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(chainPath(w.dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chainPath(w.dir), bytes.Replace(data, []byte(`"ticket_id":"CHG-1"`), []byte(`"ticket_id":"CHG-2"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := call("ledger_verify", map[string]any{}); !res.IsError || !strings.Contains(text(res), "ledger record chg-1 at line 1 is broken") {
		t.Fatalf("verify of a tampered ledger = %s", text(res))
	}
}
