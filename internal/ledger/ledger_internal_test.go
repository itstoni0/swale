package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

// These tests replace package variables.
// Do not call t.Parallel in this file.

const internalSecret = "example-password-value"

func TestChainErrorUnwraps(t *testing.T) {
	err := &chainError{reason: "line is not JSON"}
	if !errors.Is(err, ErrCorrupt) {
		t.Fatal("a chain error does not match ErrCorrupt")
	}
}

func TestEmptyChainFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, chainFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	lg, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	br, bad, err := lg.Verify(context.Background())
	if err != nil || bad || br != (Break{}) {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
}

// TestSecretNameMatchesInventory fails when the ledger name rule and the inventory name rule differ.
// The test checks behavior, so it also fails when the ledger gets its own copy of the rule.
func TestSecretNameMatchesInventory(t *testing.T) {
	names := []string{
		"", "   ", "___", "cidr_block", "engine", "user", "name",
		"password", "PASSWORD", "master_password", "master-password", "db_password_hash",
		"passphrase", "secret", "user_secret", "secret_string", "client_secret",
		"token", "session.token", "session_token", "session token", "api_token",
		"credential", "credentials", "repository_credentials",
		"private", "private_id", "private_key", "private_key_data", "privatekey", "PrivateKey",
		"access", "my_access", "access_id", "access_key", "accesskey", "AccessKey", "secret_access_key",
		"access_key_id", "ACCESS_KEY_ID", "aws_access_key_id", "AWS_ACCESS_KEY_ID",
		"aws-access-key-id", "aws.access.key.id", "access key id", "AccessKeyId", "accessKeyID", "awsaccesskeyid",
		"access_key_id_ref", "access_key_ids", "access_key_idle", "key_id", "kms_key_id", "KmsKeyId", "access_id_key",
	}
	for _, name := range names {
		res := inventory.Redact(inventory.Resource{Attributes: map[string]string{name: "plain-value"}})
		inStore := res.Attributes[name] == Redacted
		payload, err := json.Marshal(map[string]string{name: "plain-value"})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := redactPlan(payload)
		if err != nil {
			t.Fatal(err)
		}
		inLedger := !bytes.Contains(plan, []byte("plain-value"))
		if inStore != inLedger {
			t.Errorf("name %q: inventory redacts %v, ledger redacts %v", name, inStore, inLedger)
		}
	}
}

func TestValidHash(t *testing.T) {
	if validHash("") || validHash(strings.Repeat("a", 63)) || validHash(strings.Repeat("a", 65)) {
		t.Fatal("a short or long value is valid")
	}
	if validHash(strings.Repeat("A", 64)) || validHash(strings.Repeat("g", 64)) {
		t.Fatal("an uppercase or non-hex value is valid")
	}
	if !validHash(strings.Repeat("0", 64)) || !validHash(strings.Repeat("a", 64)) {
		t.Fatal("a hex digest is not valid")
	}
	mixed := strings.Repeat("0", 32) + strings.Repeat("a", 32)
	if !validHash(mixed) {
		t.Fatal("a mixed digest is not valid")
	}
}

func TestRedactPlan(t *testing.T) {
	cases := map[string]string{
		"":                                      "null",
		"   ":                                   "null",
		"null":                                  "null",
		`{"engine":"postgres"}`:                 `{"engine":"postgres"}`,
		`{"password":"` + internalSecret + `"}`: `{"password":"` + Redacted + `"}`,
		`{"password":""}`:                       `{"password":""}`,
		`{"password":"` + Redacted + `"}`:       `{"password":"` + Redacted + `"}`,
		`{"password":{"nested":"x"}}`:           `{"password":"` + Redacted + `"}`,
		`{"items":[{"name":"db","token":"` + internalSecret + `"}]}`: `{"items":[{"name":"db","token":"` + Redacted + `"}]}`,
		`{"count":1}`:                                   `{"count":1}`,
		`{"public":false,"note":null}`:                  `{"note":null,"public":false}`,
		`{"tags":{"Name":"orders"}}`:                    `{"tags":{"Name":"orders"}}`,
		`{"actions":["create"]}`:                        `{"actions":["create"]}`,
		`{"values":{"engine":"postgres"}}`:              `{"values":{"engine":"postgres"}}`,
		`{"sensitive_values":true,"engine":"postgres"}`: `{"engine":"postgres","sensitive_values":true}`,
		`{"sensitive_values":true,"values":{"password":"` + internalSecret + `"}}`:                                                                                      `{"sensitive_values":true,"values":"` + Redacted + `"}`,
		`{"sensitive_values":false,"values":{"engine":"postgres"}}`:                                                                                                     `{"sensitive_values":false,"values":{"engine":"postgres"}}`,
		`{"sensitive_values":{"note":false,"password":true},"values":{"engine":"postgres","note":"ok","password":"` + internalSecret + `"}}`:                            `{"sensitive_values":{"note":false,"password":true},"values":{"engine":"postgres","note":"ok","password":"` + Redacted + `"}}`,
		`{"sensitive_values":{"password":false},"values":{"password":"` + internalSecret + `"}}`:                                                                        `{"sensitive_values":{"password":false},"values":{"password":"` + Redacted + `"}}`,
		`{"sensitive_values":{"ips":[false,true]},"values":{"ips":["10.0.0.1","10.0.0.2","10.0.0.3"]}}`:                                                                 `{"sensitive_values":{"ips":[false,true]},"values":{"ips":["10.0.0.1","` + Redacted + `","10.0.0.3"]}}`,
		`{"sensitive_values":{"engine":false},"values":{"engine":"postgres","extra":{"password":"` + internalSecret + `"}}}`:                                            `{"sensitive_values":{"engine":false},"values":{"engine":"postgres","extra":{"password":"` + Redacted + `"}}}`,
		`{"after":{"engine":"postgres","password":"` + internalSecret + `"},"after_sensitive":{"engine":false,"password":true},"before":null,"before_sensitive":false}`: `{"after":{"engine":"postgres","password":"` + Redacted + `"},"after_sensitive":{"engine":false,"password":true},"before":null,"before_sensitive":false}`,
		`{"before":{"password":"` + internalSecret + `"},"before_sensitive":true}`:                                                                                      `{"before":"` + Redacted + `","before_sensitive":true}`,
		`{"name":"db","sensitive":true,"value":"` + internalSecret + `"}`:                                                                                               `{"name":"db","sensitive":true,"value":"` + Redacted + `"}`,
		`{"sensitive":false,"value":"visible"}`:                                                                                                                         `{"sensitive":false,"value":"visible"}`,
		`{"name":"db","sensitive":true}`:                                                                                                                                `{"name":"db","sensitive":true}`,
		`{"sensitive":"true","value":"visible"}`:                                                                                                                        `{"sensitive":"true","value":"visible"}`,
		`{"after":"plain-text","after_sensitive":{"password":true}}`:                                                                                                    `{"after":"` + Redacted + `","after_sensitive":{"password":true}}`,
		`{"after":"plain-text","after_sensitive":{"password":false}}`:                                                                                                   `{"after":"plain-text","after_sensitive":{"password":false}}`,
		`{"after":"plain-text","after_sensitive":{"password":"yes"}}`:                                                                                                   `{"after":"plain-text","after_sensitive":{"password":"` + Redacted + `"}}`,
		`{"after":"plain-text","after_sensitive":"yes"}`:                                                                                                                `{"after":"plain-text","after_sensitive":"yes"}`,
		`{"after":"plain-text","after_sensitive":{}}`:                                                                                                                   `{"after":"plain-text","after_sensitive":{}}`,
		`{"after":["a"],"after_sensitive":{"x":true}}`:                                                                                                                  `{"after":"` + Redacted + `","after_sensitive":{"x":true}}`,
		`{"after":"plain-text","after_sensitive":[true]}`:                                                                                                               `{"after":"` + Redacted + `","after_sensitive":[true]}`,
		`{"after":"plain-text","after_sensitive":[false]}`:                                                                                                              `{"after":"plain-text","after_sensitive":[false]}`,
		`{"access_key":"` + internalSecret + `","access_key_id":"AKIAEXAMPLE"}`:                                                                                         `{"access_key":"` + Redacted + `","access_key_id":"` + Redacted + `"}`,
		`{"AWS_ACCESS_KEY_ID":"AKIAEXAMPLE","kms_key_id":"key-1"}`:                                                                                                      `{"AWS_ACCESS_KEY_ID":"` + Redacted + `","kms_key_id":"key-1"}`,
		`{"after":{"AccessKeyId":"AKIAEXAMPLE","user":"ci"},"after_sensitive":{"user":false}}`:                                                                          `{"after":{"AccessKeyId":"` + Redacted + `","user":"ci"},"after_sensitive":{"user":false}}`,
	}
	for in, want := range cases {
		got, err := redactPlan([]byte(in))
		if err != nil {
			t.Fatalf("redactPlan(%s): %v", in, err)
		}
		if string(got) != want {
			t.Fatalf("redactPlan(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRedactPlanRejectsBadJSON(t *testing.T) {
	for _, raw := range []string{"{", `{"a":1}{"b":2}`, `{"a":1} !!!`} {
		_, err := redactPlan([]byte(raw))
		if !errors.Is(err, ErrBadPlan) {
			t.Fatalf("redactPlan(%s): %v", raw, err)
		}
	}
	orig := encodeValue
	t.Cleanup(func() { encodeValue = orig })
	encodeValue = func(any) ([]byte, error) {
		return nil, errors.New("encode failed")
	}
	_, err := redactPlan([]byte(`{"engine":"postgres"}`))
	if err == nil || !strings.Contains(err.Error(), "encode failed") {
		t.Fatalf("redactPlan: %v", err)
	}
}

func TestParseLineRejectsBadRecords(t *testing.T) {
	base := diskMap(t, hashed(t, sampleLine()))
	cases := []struct {
		name   string
		mutate func(map[string]any)
		reason string
	}{
		{name: "id", mutate: func(m map[string]any) { m["id"] = " " }, reason: "change id is empty"},
		{name: "sequence", mutate: func(m map[string]any) { m["sequence"] = 0 }, reason: "sequence is not valid"},
		{name: "time", mutate: func(m map[string]any) { m["time"] = "yesterday" }, reason: "time is not RFC3339"},
		{name: "ticket", mutate: func(m map[string]any) { m["request"].(map[string]any)["ticket_id"] = "" }, reason: "ticket id is empty"},
		{name: "reason", mutate: func(m map[string]any) { m["request"].(map[string]any)["reason"] = " " }, reason: "reason is empty"},
		{name: "requester", mutate: func(m map[string]any) { m["requester"] = "" }, reason: "requester is empty"},
		{name: "approver", mutate: func(m map[string]any) { m["approver"] = "" }, reason: "approver is empty"},
		{name: "commit", mutate: func(m map[string]any) { m["commit_sha"] = "" }, reason: "commit sha is empty"},
		{name: "hash", mutate: func(m map[string]any) { m["hash"] = strings.Repeat("A", 64) }, reason: "content hash is not valid"},
		{name: "prev", mutate: func(m map[string]any) { m["prev_hash"] = "abc" }, reason: "previous hash is not valid"},
		{name: "state id", mutate: func(m map[string]any) {
			m["state"] = []any{map[string]any{"resource_id": " ", "version": 1}}
		}, reason: "inventory link 0 is not valid"},
		{name: "state version", mutate: func(m map[string]any) {
			m["state"] = []any{map[string]any{"resource_id": "aws_vpc/vpc-1", "version": 0}}
		}, reason: "inventory link 0 is not valid"},
		{name: "unknown", mutate: func(m map[string]any) { m["extra"] = true }, reason: "line is not JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := cloneMap(t, base)
			tc.mutate(m)
			_, err := parseLine(mustJSON(t, m))
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("parseLine: %v", err)
			}
		})
	}

	for _, key := range []string{"policy", "state", "plan"} {
		m := cloneMap(t, base)
		delete(m, key)
		ln, err := parseLine(mustJSON(t, m))
		if err != nil {
			t.Fatalf("parseLine without %s: %v", key, err)
		}
		if ln.Policy == nil || ln.State == nil || len(ln.Plan) == 0 {
			t.Fatalf("missing %s left a nil field: %+v", key, ln)
		}
	}

	if _, err := parseLine("{"); err == nil || !strings.Contains(err.Error(), "line is not JSON") {
		t.Fatalf("parseLine: %v", err)
	}
	if _, err := parseLine(`{"id":"x"}{"id":"y"}`); err == nil {
		t.Fatal("parseLine accepted extra JSON")
	}
	if _, err := parseLine(`{"id":"x"} !!!`); err == nil {
		t.Fatal("parseLine accepted a bad tail")
	}
}

func TestCheckReportsCraftedBreaks(t *testing.T) {
	dir := t.TempDir()
	lg, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("previous hash", func(t *testing.T) {
		ln := sampleLine()
		ln.PrevHash = strings.Repeat("ab", 32)
		writeChain(t, dir, hashed(t, ln))
		expectReason(t, lg, 1, ReasonPrevHash)
	})

	t.Run("sequence", func(t *testing.T) {
		first := hashed(t, sampleLine())
		second := sampleLine()
		second.ID = "chg-200"
		second.Sequence = 9
		second.PrevHash = first.Hash
		writeChain(t, dir, first, hashed(t, second))
		expectReason(t, lg, 2, ReasonSequence)
	})

	t.Run("duplicate", func(t *testing.T) {
		first := hashed(t, sampleLine())
		second := sampleLine()
		second.Sequence = 2
		second.PrevHash = first.Hash
		writeChain(t, dir, first, hashed(t, second))
		expectReason(t, lg, 2, ReasonDuplicateID)
	})

	t.Run("content hash", func(t *testing.T) {
		ln := hashed(t, sampleLine())
		ln.Hash = strings.Repeat("0", 64)
		writeChain(t, dir, ln)
		expectReason(t, lg, 1, ReasonContentHash)
	})

	t.Run("empty line", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, chainFile), []byte("\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		br, bad, err := lg.Verify(context.Background())
		if err != nil || !bad || br.Position != 1 || br.Reason != "line is empty" {
			t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
		}
	})

	t.Run("partial tail", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, chainFile), []byte("abc\n{"), 0o600); err != nil {
			t.Fatal(err)
		}
		br, bad, err := lg.Verify(context.Background())
		if err != nil || !bad || br.Position != 2 || br.Reason != "file does not end with a newline" {
			t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
		}
	})
}

func TestRecordDiskFillsEmptyFields(t *testing.T) {
	disk := recordDisk(Record{})
	if string(disk.Plan) != "null" || disk.Policy == nil || disk.State == nil {
		t.Fatalf("disk %+v", disk)
	}
	full := recordDisk(Record{
		Plan:   json.RawMessage(`{"engine":"postgres"}`),
		Policy: []PolicyResult{{RuleID: "NET-1", Result: "pass"}},
		State:  []StateLink{{ResourceID: "aws_vpc/vpc-1", Version: 1}},
	})
	if string(full.Plan) == "null" || len(full.Policy) != 1 || len(full.State) != 1 {
		t.Fatalf("full %+v", full)
	}
}

func TestAppendReturnsFileErrors(t *testing.T) {
	t.Run("open", func(t *testing.T) {
		restore := swapOpen(t, func(string) (syncFile, error) {
			return nil, errors.New("open failed")
		})
		defer restore()
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "open failed") {
			t.Fatalf("Append: %v", err)
		}
	})
	t.Run("write", func(t *testing.T) {
		restore := swapOpen(t, func(string) (syncFile, error) { return failWrite{}, nil })
		defer restore()
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "write failed") {
			t.Fatalf("Append: %v", err)
		}
	})
	t.Run("sync", func(t *testing.T) {
		restore := swapOpen(t, func(string) (syncFile, error) { return failSync{}, nil })
		defer restore()
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "sync failed") {
			t.Fatalf("Append: %v", err)
		}
	})
	t.Run("close", func(t *testing.T) {
		restore := swapOpen(t, func(string) (syncFile, error) { return failClose{}, nil })
		defer restore()
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "close failed") {
			t.Fatalf("Append: %v", err)
		}
	})
}

func TestEncodeFailures(t *testing.T) {
	orig := encodeValue
	t.Cleanup(func() { encodeValue = orig })

	failOn := func(n int) {
		t.Helper()
		calls := 0
		encodeValue = func(v any) ([]byte, error) {
			calls++
			if calls == n {
				return nil, errors.New("encode failed")
			}
			return orig(v)
		}
	}

	t.Run("new hash", func(t *testing.T) {
		failOn(1)
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "encode failed") {
			t.Fatalf("Append: %v", err)
		}
	})

	t.Run("disk", func(t *testing.T) {
		failOn(2)
		lg, _ := openTemp(t)
		_, err := lg.Append(context.Background(), plainInput())
		if err == nil || !strings.Contains(err.Error(), "encode failed") {
			t.Fatalf("Append: %v", err)
		}
	})

	t.Run("check", func(t *testing.T) {
		encodeValue = orig
		lg, _ := openTemp(t)
		if _, err := lg.Append(context.Background(), plainInput()); err != nil {
			t.Fatal(err)
		}
		encodeValue = func(any) ([]byte, error) {
			return nil, errors.New("encode failed")
		}
		in := plainInput()
		in.ID = "chg-200"
		_, err := lg.Append(context.Background(), in)
		if err == nil || !strings.Contains(err.Error(), "encode failed") {
			t.Fatalf("Append: %v", err)
		}
		_, _, err = lg.Verify(context.Background())
		if err == nil || !strings.Contains(err.Error(), "encode failed") {
			t.Fatalf("Verify: %v", err)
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
		if _, err := lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedInternal, fixedInternal.Add(time.Hour)); err == nil {
			t.Fatal("ExportRange: got no error")
		}
	})
}

func TestExportWriteFailures(t *testing.T) {
	lg, _ := openTemp(t)
	if _, err := lg.Append(context.Background(), plainInput()); err != nil {
		t.Fatal(err)
	}
	same := plainInput()
	same.ID = "chg-200"
	same.Requester = "ada"
	same.Approver = "ada"
	same.Time = fixedInternal.Add(time.Hour)
	if _, err := lg.Append(context.Background(), same); err != nil {
		t.Fatal(err)
	}

	t.Run("open", func(t *testing.T) {
		restore := swapWrite(t, func(string) (syncFile, error) {
			return nil, errors.New("open failed")
		})
		defer restore()
		err := lg.Export(context.Background(), filepath.Join(t.TempDir(), "out"), "chg-100")
		if err == nil || !strings.Contains(err.Error(), "open failed") {
			t.Fatalf("Export: %v", err)
		}
		_, err = lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedInternal, fixedInternal.Add(2*time.Hour))
		if err == nil || !strings.Contains(err.Error(), "open failed") {
			t.Fatalf("ExportRange: %v", err)
		}
	})

	t.Run("indent", func(t *testing.T) {
		orig := encodeIndent
		calls := 0
		encodeIndent = func(v any) ([]byte, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("indent failed")
			}
			return orig(v)
		}
		t.Cleanup(func() { encodeIndent = orig })
		err := lg.Export(context.Background(), filepath.Join(t.TempDir(), "out"), "chg-100")
		if err == nil || !strings.Contains(err.Error(), "indent failed") {
			t.Fatalf("Export: %v", err)
		}
	})

	t.Run("range index", func(t *testing.T) {
		orig := encodeIndent
		calls := 0
		encodeIndent = func(v any) ([]byte, error) {
			calls++
			if calls == 2 {
				return nil, errors.New("indent failed")
			}
			return orig(v)
		}
		t.Cleanup(func() { encodeIndent = orig })
		_, err := lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedInternal, fixedInternal.Add(time.Hour))
		if err == nil || !strings.Contains(err.Error(), "indent failed") {
			t.Fatalf("ExportRange: %v", err)
		}
	})

	t.Run("subdir", func(t *testing.T) {
		orig := mkdirAll
		calls := 0
		mkdirAll = func(path string, perm os.FileMode) error {
			calls++
			if calls == 2 {
				return errors.New("mkdir failed")
			}
			return orig(path, perm)
		}
		t.Cleanup(func() { mkdirAll = orig })
		_, err := lg.ExportRange(context.Background(), filepath.Join(t.TempDir(), "range"), fixedInternal, fixedInternal.Add(time.Hour))
		if err == nil || !strings.Contains(err.Error(), "mkdir failed") {
			t.Fatalf("ExportRange: %v", err)
		}
	})
}

type failWrite struct{}

func (failWrite) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func (failWrite) Sync() error               { return nil }
func (failWrite) Close() error              { return nil }

type failSync struct{}

func (failSync) Write(p []byte) (int, error) { return len(p), nil }
func (failSync) Sync() error                 { return errors.New("sync failed") }
func (failSync) Close() error                { return nil }

type failClose struct{}

func (failClose) Write(p []byte) (int, error) { return len(p), nil }
func (failClose) Sync() error                 { return nil }
func (failClose) Close() error                { return errors.New("close failed") }

func swapOpen(t *testing.T, open func(string) (syncFile, error)) func() {
	t.Helper()
	orig := openAppend
	openAppend = open
	return func() { openAppend = orig }
}

func swapWrite(t *testing.T, open func(string) (syncFile, error)) func() {
	t.Helper()
	orig := openWrite
	openWrite = open
	return func() { openWrite = orig }
}

var fixedInternal = time.Date(2026, 12, 4, 21, 15, 0, 0, time.UTC)

func plainInput() Input {
	return Input{
		ID:        "chg-100",
		Time:      fixedInternal,
		Request:   Request{TicketID: "CHG-1001", Reason: "add a private subnet"},
		Requester: "ada",
		Approver:  "ben",
		CommitSHA: "0123456789abcdef0123456789abcdef01234567",
	}
}

func sampleLine() line {
	return line{
		ID:        "chg-100",
		Sequence:  1,
		Time:      "2026-12-04T21:15:00Z",
		When:      fixedInternal,
		Request:   Request{TicketID: "CHG-1001", Reason: "add a private subnet"},
		Requester: "ada",
		Approver:  "ben",
		CommitSHA: "0123456789abcdef0123456789abcdef01234567",
		Plan:      json.RawMessage("null"),
		Policy:    []PolicyResult{},
		State:     []StateLink{},
	}
}

func hashed(t *testing.T, ln line) line {
	t.Helper()
	sum, err := contentHash(ln.canon())
	if err != nil {
		t.Fatal(err)
	}
	ln.Hash = sum
	return ln
}

func writeChain(t *testing.T, dir string, lines ...line) {
	t.Helper()
	var buf bytes.Buffer
	for _, ln := range lines {
		payload, err := json.Marshal(ln.disk())
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(payload)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, chainFile), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectReason(t *testing.T, lg *Ledger, position int, reason string) {
	t.Helper()
	br, bad, err := lg.Verify(context.Background())
	if err != nil || !bad {
		t.Fatalf("Verify: broken=%v %+v err=%v", bad, br, err)
	}
	if br.Position != position || br.Reason != reason || br.ID == "" {
		t.Fatalf("break %+v", br)
	}
}

func openTemp(t *testing.T) (*Ledger, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ledger")
	lg, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return lg, dir
}

func diskMap(t *testing.T, ln line) map[string]any {
	t.Helper()
	buf, err := json.Marshal(ln.disk())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(buf, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func cloneMap(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	buf, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	buf, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(buf)
}
