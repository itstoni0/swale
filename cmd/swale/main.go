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
	"github.com/itstoni0/swale/internal/scan"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type workspace struct{ dir, repo string }

// storeDir is the inventory store directory under the output directory.
const storeDir = "inventory"

var sources = scan.DefaultSources
var callerOf = func(ctx context.Context, session *awsread.Session) (awsread.Caller, error) {
	return session.Caller(ctx)
}
var exitProcess = os.Exit

func (w workspace) run(ctx context.Context, op string) (any, error) {
	path := filepath.Join(w.dir, storeDir)
	if op == "discover" {
		return w.discover(ctx, path)
	}
	inv, err := current(ctx, path)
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

// discover runs one scan into the store at path.
// discover returns the scan summary also when a source fails.
func (w workspace) discover(ctx context.Context, path string) (any, error) {
	session, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		return nil, err
	}
	caller, err := callerOf(ctx, session)
	if err != nil {
		return nil, err
	}
	store, err := inventory.Open(path)
	if err != nil {
		return nil, err
	}
	summary, err := scan.Run(ctx, scan.Request{
		Session: session,
		Store:   store,
		Sources: sources(),
		Mark: func(ctx context.Context, inv inventory.Inventory) (inventory.Inventory, error) {
			return managed.Mark(ctx, managed.ExecRunner{}, w.repo, inv)
		},
		Scope: scan.Scope{Account: caller.AccountID, Region: caller.Region},
	})
	if summary.Source == "" {
		return nil, err
	}
	return summary, err
}

// current reads the present resources from the store at path.
// current does not create a store.
func current(ctx context.Context, path string) (inventory.Inventory, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return inventory.Inventory{}, fmt.Errorf("no inventory store at %s: run swale discover first", path)
	}
	store, err := inventory.Open(path)
	if err != nil {
		return inventory.Inventory{}, err
	}
	recs, err := inventory.Current(ctx, store)
	if err != nil {
		return inventory.Inventory{}, err
	}
	inv := inventory.Inventory{Resources: make([]inventory.Resource, 0, len(recs))}
	for _, rec := range recs {
		inv.Resources = append(inv.Resources, rec.Resource)
	}
	return inv, nil
}

func (w workspace) server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "swale", Version: "0.1.0"}, nil)
	for _, tool := range []struct{ name, description string }{{"discover", "Scan AWS resources into the versioned inventory store and record removals."}, {"report", "Grade the current inventory and write JSON and Markdown reports."}, {"generate", "Generate Terragrunt units for unmanaged resources."}} {
		mcp.AddTool(server, &mcp.Tool{Name: tool.name, Description: tool.description}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			result, err := w.run(ctx, tool.name)
			return nil, result, err
		})
	}
	w.addLedgerTools(server)
	return server
}
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: swale {discover|report|generate|ledger|mcp} [-dir output] [-repo repository]")
	}
	op := args[0]
	if op == "ledger" {
		return runLedger(ctx, args[1:], out)
	}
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
	if result != nil {
		if encErr := json.NewEncoder(out).Encode(result); encErr != nil {
			return errors.Join(err, encErr)
		}
	}
	return err
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		exitProcess(1)
	}
}
