package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedQueryStore writes a store with a VPC that changed once and a removed subnet.
func seedQueryStore(t *testing.T, dir string) {
	t.Helper()
	st, err := inventory.Open(filepath.Join(dir, storeDir))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	put := func(res inventory.Resource, reason string, when time.Time) {
		t.Helper()
		if _, _, err := st.Put(t.Context(), inventory.Change{Resource: res, Author: "swale", Reason: reason, Source: inventory.SourcePoll, Time: when}); err != nil {
			t.Fatal(err)
		}
	}
	vpc := inventory.Resource{Type: "aws_vpc", ID: "vpc-1", Managed: inventory.StatusManaged, Tags: map[string]string{"Name": "main"}}
	put(vpc, "startup", base)
	put(inventory.Resource{Type: "aws_subnet", ID: "subnet-1", Managed: inventory.StatusUnmanaged, Attributes: map[string]string{"auth_token": "s3cr3t"}}, "startup", base)
	vpc.Tags = map[string]string{"Name": "renamed"}
	put(vpc, "rename", base.Add(time.Hour))
	if _, _, err := st.Remove(t.Context(), inventory.Removal{ID: "aws_subnet/subnet-1", Author: "swale", Reason: "gone", Source: inventory.SourcePoll, Time: base.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func TestQueryCommands(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	seedQueryStore(t, dir)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"list"}, []string{`{"resources":[{"id":"aws_vpc/vpc-1","version":2,`}},
		{[]string{"list", "-type", "aws_subnet"}, []string{`{"resources":[]}`}},
		{[]string{"list", "-managed", "managed", "-type", "aws_vpc"}, []string{`"id":"aws_vpc/vpc-1"`}},
		{[]string{"show", "-id", "aws_vpc/vpc-1"}, []string{`"version":2`, `"Name":"renamed"`}},
		{[]string{"show", "-id", "aws_subnet/subnet-1"}, []string{`"removed":true`, `"auth_token":"[REDACTED]"`}},
		{[]string{"history", "-id", "aws_subnet/subnet-1"}, []string{`"reason":"startup"`, `"reason":"gone"`, `"removed":true`}},
		{[]string{"blame", "-id", "aws_vpc/vpc-1"}, []string{`{"field":"tags/Name","version":2,"author":"swale","reason":"rename"}`}},
		{[]string{"changes", "-since", "2026-12-01T11:00:00Z"}, []string{`"since":"2026-12-01T11:00:00Z"`, `"id":"aws_vpc/vpc-1","version":2`, `"reason":"gone"`}},
	} {
		var first, second bytes.Buffer
		args := append(tc.args, "-dir", dir)
		if err := run(ctx, args, &first); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if err := run(ctx, args, &second); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !bytes.Equal(first.Bytes(), second.Bytes()) {
			t.Fatalf("%v: output changed:\n%s\n%s", args, first.String(), second.String())
		}
		for _, want := range tc.want {
			if !strings.Contains(first.String(), want) {
				t.Fatalf("%v = %s, want %s", args, first.String(), want)
			}
		}
		if strings.Contains(first.String(), "s3cr3t") {
			t.Fatalf("%v printed a secret value", args)
		}
	}
	// changes reports the versions in the order of their time.
	var out bytes.Buffer
	if err := run(ctx, []string{"changes", "-dir", dir, "-since", "2026-12-01T00:00:00Z"}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Index(out.String(), `"reason":"rename"`) > strings.Index(out.String(), `"reason":"gone"`) {
		t.Fatalf("changes order = %s", out.String())
	}
}

func TestQueryCommandErrors(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	missing := t.TempDir()
	seedQueryStore(t, dir)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"show", "-dir", dir, "-id", "aws_vpc/vpc-missing"}, `unknown resource id "aws_vpc/vpc-missing"`},
		{[]string{"history", "-dir", dir, "-id", "aws_vpc/vpc-missing"}, `unknown resource id "aws_vpc/vpc-missing"`},
		{[]string{"blame", "-dir", dir, "-id", "aws_vpc/vpc-missing"}, `unknown resource id "aws_vpc/vpc-missing"`},
		{[]string{"show", "-dir", dir}, "resource id is empty"},
		{[]string{"changes", "-dir", dir}, "time is not RFC 3339"},
		{[]string{"changes", "-dir", dir, "-since", "yesterday"}, "time is not RFC 3339"},
		{[]string{"list", "-dir", dir, "-managed", "maybe"}, "invalid managed status"},
		{[]string{"list", "-dir", missing}, "run swale discover first"},
		{[]string{"list", "-dir", dir, "-id", "x"}, "flag provided but not defined"},
		{[]string{"show", "-dir", dir, "extra"}, "unexpected positional argument"},
	} {
		var out bytes.Buffer
		err := run(ctx, tc.args, &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v error = %v, want %q", tc.args, err, tc.want)
		}
		if out.Len() != 0 {
			t.Fatalf("%v printed %s on an error", tc.args, out.String())
		}
	}
	if _, err := (workspace{dir: dir}).query(ctx, "missing", queryArgs{}); err == nil {
		t.Fatal("accepted an unknown query")
	}
	if err := run(ctx, []string{"list", "-dir", dir}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("encode error = %v", err)
	}
}

func TestQueryUnknownIDExitStatus(t *testing.T) {
	dir := t.TempDir()
	seedQueryStore(t, dir)
	origArgs, origExit, origStderr := os.Args, exitProcess, os.Stderr
	defer func() { os.Args, exitProcess, os.Stderr = origArgs, origExit, origStderr }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	os.Args = []string{"swale", "show", "-dir", dir, "-id", "aws_vpc/vpc-missing"}
	code := 0
	exitProcess = func(c int) { code = c }
	main()
	w.Close()
	msg, _ := io.ReadAll(r)
	if code != 1 || !strings.Contains(string(msg), `unknown resource id "aws_vpc/vpc-missing"`) {
		t.Fatalf("exit status %d, stderr %q", code, msg)
	}
}

func TestQueryMCPTools(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	seedQueryStore(t, w.dir)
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
	text := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || len(result.Content) != 1 {
			t.Fatalf("%s: %v %v", name, result, err)
		}
		return result.Content[0].(*mcp.TextContent).Text, result.IsError
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"list", map[string]any{}, `"id":"aws_vpc/vpc-1"`},
		{"list", map[string]any{"type": "aws_vpc", "managed": "managed"}, `"id":"aws_vpc/vpc-1"`},
		{"show", map[string]any{"id": "aws_vpc/vpc-1"}, `"version":2`},
		{"history", map[string]any{"id": "aws_subnet/subnet-1"}, `"removed":true`},
		{"blame", map[string]any{"id": "aws_vpc/vpc-1"}, `"field":"tags/Name"`},
		{"changes", map[string]any{"since": "2026-12-01T11:00:00Z"}, `"reason":"gone"`},
	} {
		first, isErr := text(tc.name, tc.args)
		if isErr || !strings.Contains(first, tc.want) || strings.Contains(first, "s3cr3t") {
			t.Fatalf("%s(%v) = %s", tc.name, tc.args, first)
		}
		if second, _ := text(tc.name, tc.args); second != first {
			t.Fatalf("%s output changed:\n%s\n%s", tc.name, first, second)
		}
	}
	for _, name := range []string{"show", "history", "blame"} {
		msg, isErr := text(name, map[string]any{"id": "aws_vpc/vpc-missing"})
		if !isErr || !strings.Contains(msg, `unknown resource id "aws_vpc/vpc-missing"`) {
			t.Fatalf("%s unknown id = %v %s", name, isErr, msg)
		}
	}
	if msg, isErr := text("changes", map[string]any{"since": "yesterday"}); !isErr || !strings.Contains(msg, "time is not RFC 3339") {
		t.Fatalf("changes bad time = %v %s", isErr, msg)
	}
}
