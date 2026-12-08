// Command swale discovers AWS resources and prepares local import units.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
	"github.com/itstoni0/swale/internal/report"
	"github.com/itstoni0/swale/internal/startup"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type workspace struct{ dir, repo string }

var discoverers = startup.DefaultDiscoverers
var encodeInventory = inventory.Encode
var exitProcess = os.Exit

func (w workspace) run(ctx context.Context, op string) (any, error) {
	file := filepath.Join(w.dir, "inventory.json")
	if op == "discover" {
		session, err := awsread.Open(ctx, awsread.Settings{})
		if err != nil {
			return nil, err
		}
		inv := inventory.Inventory{}
		for _, read := range discoverers() {
			resources, err := read(ctx, session)
			if err != nil {
				return nil, err
			}
			inv.Resources = append(inv.Resources, resources...)
		}
		inv, err = managed.Mark(ctx, managed.ExecRunner{}, w.repo, inv)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(w.dir, 0700); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(w.dir, ".inventory-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		if err = errors.Join(encodeInventory(f, inv), f.Close()); err != nil {
			return nil, err
		}
		return map[string]int{"resources": len(inv.Resources)}, os.Rename(f.Name(), file)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	inv, err := inventory.Decode(f)
	if err != nil {
		return nil, err
	}
	switch op {
	case "report":
		findings := report.Grade(inv)
		return findings, report.Write(w.dir, findings)
	case "generate":
		return generate.Write(filepath.Join(w.dir, "units"), inv, catalog.Public())
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

func (w workspace) server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "swale", Version: "0.1.0"}, nil)
	for _, tool := range []struct{ name, description string }{{"discover", "Discover AWS resources and check their managed status."}, {"report", "Grade the saved inventory and write JSON and Markdown reports."}, {"generate", "Generate Terragrunt units for unmanaged resources."}} {
		mcp.AddTool(server, &mcp.Tool{Name: tool.name, Description: tool.description}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			result, err := w.run(ctx, tool.name)
			return nil, result, err
		})
	}
	return server
}
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: swale {discover|report|generate|mcp} [-dir output] [-repo repository]")
	}
	op := args[0]
	switch op {
	case "discover", "report", "generate", "mcp":
	default:
		return fmt.Errorf("unknown command %q", op)
	}
	var w workspace
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.StringVar(&w.dir, "dir", report.DefaultDir, "local inventory and output directory")
	if op == "discover" || op == "mcp" {
		fs.StringVar(&w.repo, "repo", ".", "Terragrunt repository")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if op == "mcp" {
		return w.server().Run(ctx, &mcp.StdioTransport{})
	}
	result, err := w.run(ctx, op)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		exitProcess(1)
	}
}
