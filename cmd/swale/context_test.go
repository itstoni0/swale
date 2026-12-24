package main

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/brief"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestContextCommand(t *testing.T) {
	dir, in := t.TempDir(), t.TempDir()
	seedQueryStore(t, dir)
	logScan(t, dir, time.Now().Add(-time.Hour))
	intent := writeFile(t, in, "swale.json", checkIntent)
	page := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(t.Context(), append([]string{"context", "-dir", dir, "-intent", intent}, args...), &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "s3cr3t") {
			t.Fatal("the page holds a secret value")
		}
		return out.String()
	}
	first := page()
	for _, want := range []string{"## Inventory: CURRENT", "- `aws_vpc/vpc-1`, name `renamed`", "There is no ledger", "removed `aws_subnet/subnet-1`"} {
		if !strings.Contains(first, want) {
			t.Errorf("the page does not hold %q:\n%s", want, first)
		}
	}
	if page() != first {
		t.Error("the page is not the same for the same input")
	}
	appendChange(t, dir, "chg-1", "ada", "ben")
	if got := page(); !strings.Contains(got, "change `chg-1`") || strings.Contains(got, "There is no ledger") {
		t.Errorf("the page does not hold the ledger record:\n%s", got)
	}
	var p brief.Page
	if err := json.Unmarshal([]byte(page("-json")), &p); err != nil {
		t.Fatal(err)
	}
	if p.Markdown() != page() {
		t.Error("the JSON does not hold the content of the Markdown page")
	}
}

// TestContextCommands proves that each swale command on the page is a real command line.
func TestContextCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	seedQueryStore(t, "out")
	logScan(t, "out", time.Now().Add(-time.Hour))
	writeFile(t, ".", "swale.json", checkIntent)
	writeFile(t, ".", "request.json", checkRequest)
	writeFile(t, ".", "plan.json", checkPlan(`["no-op"]`, `{"id":"subnet-9"}`, `{"id":"subnet-9"}`))
	var out bytes.Buffer
	if err := run(t.Context(), []string{"context", "-dir", "out", "-intent", "swale.json", "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var p brief.Page
	if err := json.Unmarshal(out.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	commands := []string{p.Inventory.Scopes.Command, p.Managed.Command, p.Unmanaged.Command, p.Unknown.Command, p.Seen.Command}
	for _, s := range p.Steps {
		commands = append(commands, s.Commands...)
	}
	ran := 0
	for _, line := range commands {
		args := strings.Fields(line)
		if args[0] != "swale" {
			continue
		}
		ran++
		if err := run(t.Context(), args[1:], io.Discard); err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
	if ran != 7 {
		t.Errorf("the test ran %d commands", ran)
	}
}

func TestContextErrors(t *testing.T) {
	in, good := t.TempDir(), t.TempDir()
	seedQueryStore(t, good)
	broken := func(dir, name string) string {
		out := t.TempDir()
		seedQueryStore(t, out)
		writeFile(t, filepath.Join(out, dir), name, "bad\n")
		return out
	}
	badLedger := t.TempDir()
	seedQueryStore(t, badLedger)
	appendChange(t, badLedger, "chg-1", "ada", "ben")
	writeFile(t, filepath.Join(badLedger, ledgerDir), "chain.jsonl", "bad\n")
	fileLedger := broken("", ledgerDir)
	intent := writeFile(t, in, "swale.json", checkIntent)
	newline := writeFile(t, in, "a\nb.json", checkIntent)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no intent", []string{"-dir", good}, "intent is required"},
		{"missing intent", []string{"-dir", good, "-intent", filepath.Join(in, "none")}, "read the intent file"},
		{"no store", []string{"-dir", in, "-intent", intent}, "run swale discover first"},
		{"empty directory", []string{"-dir", "", "-intent", intent}, "the directory is empty"},
		{"bad store", []string{"-dir", broken(storeDir, "bad.jsonl"), "-intent", intent}, "store file is not valid"},
		{"bad scan log", []string{"-dir", broken("", watch.LogFile), "-intent", intent}, "read the scan log"},
		{"bad ledger", []string{"-dir", badLedger, "-intent", intent}, "run swale ledger verify"},
		{"ledger is a file", []string{"-dir", fileLedger, "-intent", intent}, "ledger path is not a directory"},
		{"bad path", []string{"-dir", good, "-intent", newline}, "not visible"},
		{"argument", []string{"-dir", good, "-intent", intent, "more"}, "unexpected positional argument"},
		{"unknown flag", []string{"-force"}, "flag provided but not defined"},
	} {
		var out bytes.Buffer
		err := run(t.Context(), append([]string{"context"}, tc.args...), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Errorf("%s: output %q, error %v, want %q", tc.name, out.String(), err, tc.want)
		}
	}
	if err := run(t.Context(), []string{"context", "-dir", good, "-intent", intent}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Errorf("write error = %v", err)
	}
}

func TestContextMCPTool(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	seedQueryStore(t, w.dir)
	intent := writeFile(t, t.TempDir(), "swale.json", checkIntent)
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
		args    map[string]any
		isError bool
		want    string
	}{
		{map[string]any{"intent": intent}, false, "# Stack context\n"},
		{map[string]any{"intent": intent, "json": true}, false, `{"notice":[`},
		{map[string]any{"intent": ""}, true, "intent is required"},
	} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "context", Arguments: tc.args})
		if err != nil || len(result.Content) != 1 || result.StructuredContent != nil {
			t.Fatalf("%v: %v %v", tc.args, result, err)
		}
		if text := result.Content[0].(*mcp.TextContent).Text; result.IsError != tc.isError || !strings.HasPrefix(text, tc.want) {
			t.Errorf("%v: error %v, text %s", tc.args, result.IsError, text)
		}
	}
}
