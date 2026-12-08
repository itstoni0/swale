package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/startup"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCLI(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	for _, args := range [][]string{nil, {"unknown"}, {"report", "-unknown"}, {"report", "extra"}, {"generate", "-dir", dir}} {
		if run(ctx, args, io.Discard) == nil {
			t.Fatal(args)
		}
	}
	file := filepath.Join(dir, "inventory.json")
	if err := os.WriteFile(file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if run(ctx, []string{"report", "-dir", dir}, io.Discard) == nil {
		t.Fatal("accepted invalid JSON")
	}
	if err := os.WriteFile(file, []byte(`{"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, op := range []string{"report", "generate"} {
		if err := run(ctx, []string{op, "-dir", dir}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (workspace{dir: dir}).run(ctx, "missing"); err == nil {
		t.Fatal("accepted invalid operation")
	}
	origArgs, origExit := os.Args, exitProcess
	defer func() { os.Args, exitProcess = origArgs, origExit }()
	os.Args = []string{"swale", "missing"}
	called := false
	exitProcess = func(code int) { called = code == 1 }
	main()
	if !called {
		t.Fatal("missing exit status")
	}
	closed, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = closed
	defer func() { os.Stdin = old; closed.Close() }()
	_ = run(ctx, []string{"mcp", "-dir", dir}, io.Discard)
}
func TestMCPTools(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(w.dir, "inventory.json"), []byte(`{"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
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
	list, err := client.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 3 {
		t.Fatalf("%v %v", list, err)
	}
	for _, name := range []string{"report", "generate"} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || result.IsError {
			t.Fatalf("%s: %v %v", name, result, err)
		}
	}
}
func TestDiscovery(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	dir := t.TempDir()
	w := workspace{dir: dir, repo: repo}
	orig, enc := discoverers, encodeInventory
	defer func() { discoverers, encodeInventory = orig, enc }()
	for _, k := range []string{"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	if _, err := w.run(ctx, "discover"); err == nil {
		t.Fatal("accepted missing region")
	}
	t.Setenv("AWS_REGION", "us-east-1")
	failure := errors.New("fixture error")
	discoverers = func() []startup.Discoverer {
		return []startup.Discoverer{func(context.Context, *awsread.Session) ([]inventory.Resource, error) { return nil, failure }}
	}
	if _, err := w.run(ctx, "discover"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	discoverers = func() []startup.Discoverer {
		return []startup.Discoverer{func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return []inventory.Resource{{Type: "aws_subnet", ID: "subnet"}}, nil
		}}
	}
	badRepo := workspace{dir: dir, repo: filepath.Join(dir, "missing")}
	if _, err := badRepo.run(ctx, "discover"); err == nil {
		t.Fatal("accepted missing repository")
	}
	if err := os.WriteFile(filepath.Join(repo, "terragrunt"), []byte("#!/bin/sh\necho '[]'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", repo+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := w.run(ctx, "discover"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "inventory.json")
	if _, err := (workspace{dir: file, repo: repo}).run(ctx, "discover"); err == nil {
		t.Fatal("accepted output file")
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		_, err := w.run(ctx, "discover")
		if e := os.Chmod(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if err == nil {
			t.Fatal("wrote to read-only output")
		}
	}
	encodeInventory = func(io.Writer, inventory.Inventory) error { return failure }
	if _, err := w.run(ctx, "discover"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	old, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(old), "subnet") {
		t.Fatal("lost prior inventory")
	}
}
