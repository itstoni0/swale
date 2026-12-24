package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/check"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// checkPlan returns a plan with one change of aws_subnet.old.
func checkPlan(actions, before, after string) string {
	return `{"format_version":"1.2","planned_values":{"root_module":{}},"applyable":true,"complete":true,"errored":false,
"resource_changes":[{"address":"aws_subnet.old","mode":"managed","type":"aws_subnet","name":"old","change":{"actions":` + actions + `,"before":` + before + `,"after":` + after + `}}]}`
}

const (
	checkIntent  = `{"purpose":"demo","protected":[],"rules":[]}`
	checkRequest = `{"changes":[{"address":"aws_subnet.old","action":"delete"}]}`
	subnetObject = `{"id":"subnet-1","auth_token":"` + secretValue + `"}`
)

// logScan adds one complete scan at when to the scan log in dir.
func logScan(t *testing.T, dir string, when time.Time) {
	t.Helper()
	if err := watch.Append(filepath.Join(dir, watch.LogFile), watch.Entry{Time: when}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCommand(t *testing.T) {
	in, store := t.TempDir(), t.TempDir()
	seedQueryStore(t, store)
	logScan(t, store, time.Now().Add(-2*time.Hour))
	noScan := t.TempDir()
	seedStore(t, noScan)
	badLog := t.TempDir()
	seedStore(t, badLog)
	writeFile(t, badLog, watch.LogFile, "bad\n")
	badStore := t.TempDir()
	seedStore(t, badStore)
	writeFile(t, filepath.Join(badStore, storeDir), "bad.jsonl", "bad\n")

	noop := writeFile(t, in, "noop.json", checkPlan(`["no-op"]`, `{"id":"subnet-9"}`, `{"id":"subnet-9"}`))
	gone := writeFile(t, in, "gone.json", checkPlan(`["no-op"]`, subnetObject, subnetObject))
	remove := writeFile(t, in, "delete.json", checkPlan(`["delete"]`, subnetObject, "null"))
	secretPlan := writeFile(t, in, "bad.json", secretValue)
	intent := writeFile(t, in, "swale.json", checkIntent)
	request := writeFile(t, in, "request.json", checkRequest)
	raw, err := os.ReadFile(noop)
	if err != nil {
		t.Fatal(err)
	}
	hash := check.Hash(raw)

	for _, tc := range []struct {
		name string
		args []string
		rule string
	}{
		{"pass", []string{"-plan", noop}, ""},
		{"expected hash", []string{"-plan", noop, "-expect", strings.ToUpper(hash)}, ""},
		{"different hash", []string{"-plan", gone, "-expect", hash}, check.RulePlanHash},
		{"delete", []string{"-plan", remove}, check.RuleDestroy},
		{"named delete", []string{"-plan", remove, "-request", request}, ""},
		{"not a plan", []string{"-plan", secretPlan}, check.RulePlanUnknown},
		{"inventory", []string{"-plan", noop, "-dir", store}, ""},
		{"removed resource", []string{"-plan", gone, "-dir", store}, check.RuleRemoved},
		{"old inventory", []string{"-plan", noop, "-dir", store, "-max-age", "1h"}, check.RuleInventoryAge},
		{"no scan log", []string{"-plan", noop, "-dir", noScan}, check.RuleInventoryAge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(t.Context(), append([]string{"check", "-intent", intent}, tc.args...), &out)
			var v check.Verdict
			if err := json.Unmarshal(out.Bytes(), &v); err != nil {
				t.Fatalf("output %q: %v", out.String(), err)
			}
			if strings.Contains(out.String(), secretValue) || strings.Contains(out.String(), "subnet-1") {
				t.Fatalf("the verdict holds a value from the plan: %s", out.String())
			}
			if tc.rule == "" {
				if err != nil || v.Result != check.Pass || !strings.Contains(out.String(), `"findings":[]`) {
					t.Fatalf("verdict = %s, %v", out.String(), err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "the plan failed the check: number of findings: 1") || v.Result != check.Fail || len(v.Findings) != 1 || v.Findings[0].RuleID != tc.rule {
				t.Fatalf("verdict = %s, %v", out.String(), err)
			}
		})
	}

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no plan", []string{"-intent", intent}, "plan is required"},
		{"no intent", []string{"-plan", noop}, "intent is required"},
		{"missing plan", []string{"-plan", filepath.Join(in, "none"), "-intent", intent}, "read the plan"},
		{"missing intent", []string{"-plan", noop, "-intent", filepath.Join(in, "none")}, "read the intent file"},
		{"bad intent", []string{"-plan", noop, "-intent", request}, `unknown field "changes"`},
		{"bad request", []string{"-plan", noop, "-intent", intent, "-request", intent}, `unknown field "purpose"`},
		{"empty request", []string{"-plan", noop, "-intent", intent, "-request", ""}, "read the request file"},
		{"empty hash", []string{"-plan", noop, "-intent", intent, "-expect", ""}, "not a SHA-256 hash"},
		{"short hash", []string{"-plan", noop, "-intent", intent, "-expect", hash[:12]}, "not a SHA-256 hash"},
		{"empty directory", []string{"-plan", noop, "-intent", intent, "-dir", ""}, "the directory is empty"},
		{"no store", []string{"-plan", noop, "-intent", intent, "-dir", in}, "run swale discover first"},
		{"bad scan log", []string{"-plan", noop, "-intent", intent, "-dir", badLog}, "read the scan log"},
		{"bad store", []string{"-plan", noop, "-intent", intent, "-dir", badStore}, "store file is not valid"},
		{"age without a store", []string{"-plan", noop, "-intent", intent, "-max-age", "1h"}, "max-age needs -dir"},
		{"zero age", []string{"-plan", noop, "-intent", intent, "-dir", store, "-max-age", "0"}, "max-age is not a time"},
		{"bad age", []string{"-plan", noop, "-intent", intent, "-dir", store, "-max-age", "day"}, "max-age is not a time"},
		{"argument", []string{"-plan", noop, "-intent", intent, "more"}, "unexpected positional argument"},
		{"unknown flag", []string{"-force"}, "flag provided but not defined"},
	} {
		var out bytes.Buffer
		err := run(t.Context(), append([]string{"check"}, tc.args...), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Errorf("%s: output %q, error %v, want %q", tc.name, out.String(), err, tc.want)
		}
	}
	if err := run(t.Context(), []string{"check", "-plan", noop, "-intent", intent}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("encode error = %v", err)
	}
}

// TestDiscoverRecordsTheScan proves that a check knows the time of a scan that swale discover did.
func TestDiscoverRecordsTheScan(t *testing.T) {
	repo, dir, in := t.TempDir(), t.TempDir(), t.TempDir()
	fakeScan(t, repo)
	sources = subnets("subnet-9")
	noop := writeFile(t, in, "noop.json", checkPlan(`["no-op"]`, `{"id":"subnet-9"}`, `{"id":"subnet-9"}`))
	intent := writeFile(t, in, "swale.json", checkIntent)
	discover := []string{"discover", "-dir", dir, "-repo", repo}
	if err := run(t.Context(), discover, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"check", "-plan", noop, "-intent", intent, "-dir", dir}, &out); err != nil || strings.Contains(out.String(), `"last_scan":null`) {
		t.Fatalf("check after a scan = %s, %v", out.String(), err)
	}
	if entries := readLog(t, dir); len(entries) != 1 || len(entries[0].Added) != 1 {
		t.Fatalf("scan log = %+v", entries)
	}
	if err := os.Remove(filepath.Join(dir, watch.LogFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, watch.LogFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), discover, io.Discard); err == nil || !strings.Contains(err.Error(), "scan log") {
		t.Fatalf("discover with a blocked scan log = %v", err)
	}
}

func TestCheckExitStatus(t *testing.T) {
	dir := t.TempDir()
	plan := writeFile(t, dir, "plan.json", checkPlan(`["delete"]`, subnetObject, "null"))
	intent := writeFile(t, dir, "swale.json", checkIntent)
	origArgs, origExit, origStdout := os.Args, exitProcess, os.Stdout
	defer func() { os.Args, exitProcess, os.Stdout = origArgs, origExit, origStdout }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	os.Args = []string{"swale", "check", "-plan", plan, "-intent", intent}
	code := 0
	exitProcess = func(c int) { code = c }
	main()
	w.Close()
	out, _ := io.ReadAll(r)
	if code != 1 || !strings.Contains(string(out), `"result":"fail"`) {
		t.Fatalf("exit status %d, output %q", code, out)
	}
}

func TestCheckMCPTool(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	seedQueryStore(t, w.dir)
	logScan(t, w.dir, time.Now().Add(-time.Hour))
	in := t.TempDir()
	noop := writeFile(t, in, "noop.json", checkPlan(`["no-op"]`, `{"id":"subnet-9"}`, `{"id":"subnet-9"}`))
	gone := writeFile(t, in, "gone.json", checkPlan(`["no-op"]`, subnetObject, subnetObject))
	intent := writeFile(t, in, "swale.json", checkIntent)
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
	for _, tc := range []struct {
		name    string
		args    map[string]any
		isError bool
		want    string
	}{
		{"pass", map[string]any{"plan": noop, "intent": intent}, false, `"result":"pass"`},
		{"fail", map[string]any{"plan": gone, "intent": intent}, true, `"rule_id":"SWL-CHK-008"`},
		{"old", map[string]any{"plan": noop, "intent": intent, "max_age": "1m"}, true, `"rule_id":"SWL-CHK-009"`},
		{"empty hash", map[string]any{"plan": noop, "intent": intent, "expect": ""}, true, "not a SHA-256 hash"},
		{"no intent", map[string]any{"plan": noop, "intent": ""}, true, "intent is required"},
	} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "check", Arguments: tc.args})
		if err != nil || len(result.Content) != 1 {
			t.Fatalf("%s: %v %v", tc.name, result, err)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		if result.IsError != tc.isError || !strings.Contains(text, tc.want) || strings.Contains(text, secretValue) {
			t.Errorf("%s: error %v, text %s", tc.name, result.IsError, text)
		}
		// A verdict is also structured content, also when it is a fail.
		if structured, _ := json.Marshal(result.StructuredContent); strings.HasPrefix(tc.want, `"r`) && !strings.Contains(string(structured), tc.want) {
			t.Errorf("%s: structured content %s", tc.name, structured)
		}
	}
}
