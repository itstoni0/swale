package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/query"
	"github.com/itstoni0/swale/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// queryOps are the commands that read the live inventory.
// Each command is also an MCP tool with the same name.
var queryOps = map[string]bool{"list": true, "show": true, "history": true, "blame": true, "changes": true}

// queryArgs are the inputs of one query.
// Each command uses only some of the fields.
type queryArgs struct {
	Type, Managed, ID, Since string
}

// runQuery runs one query command and writes the JSON result to out.
func runQuery(ctx context.Context, op string, args []string, out io.Writer) error {
	var w workspace
	var in queryArgs
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.StringVar(&w.dir, "dir", report.DefaultDir, "local inventory and output directory")
	switch op {
	case "list":
		fs.StringVar(&in.Type, "type", "", "resource type, for example aws_vpc")
		fs.StringVar(&in.Managed, "managed", "", "managed status: managed, unmanaged, or unknown")
	case "changes":
		fs.StringVar(&in.Since, "since", "", "RFC 3339 time, for example 2026-12-01T10:00:00Z")
	default:
		fs.StringVar(&in.ID, "id", "", "stable resource id, for example aws_vpc/vpc-0a1b2c3d")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	result, err := w.query(ctx, op, in)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

// query runs one query against the store in the workspace.
// query does not create a store.
func (w workspace) query(ctx context.Context, op string, in queryArgs) (any, error) {
	store, err := openExisting(filepath.Join(w.dir, storeDir))
	if err != nil {
		return nil, err
	}
	e := query.New(store)
	switch op {
	case "list":
		return either(e.List(ctx, in.Type, in.Managed))
	case "show":
		return either(e.Show(ctx, in.ID))
	case "history":
		return either(e.History(ctx, in.ID))
	case "blame":
		return either(e.Blame(ctx, in.ID))
	case "changes":
		return either(e.Changes(ctx, in.Since))
	}
	return nil, fmt.Errorf("unknown query %q", op)
}

// either returns v, or a nil result when err is not nil.
func either[T any](v T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// openExisting opens the store at path.
// openExisting does not create a store.
func openExisting(path string) (*inventory.FileStore, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no inventory store at %s: run swale discover first", path)
	}
	return inventory.Open(path)
}

// listInput is the input of the list MCP tool.
type listInput struct {
	Type    string `json:"type,omitempty" jsonschema:"resource type, for example aws_vpc; empty matches each type"`
	Managed string `json:"managed,omitempty" jsonschema:"managed status: managed, unmanaged, or unknown; empty matches each status"`
}

// idInput is the input of the show, history, and blame MCP tools.
type idInput struct {
	ID string `json:"id" jsonschema:"stable resource id, for example aws_vpc/vpc-0a1b2c3d"`
}

// changesInput is the input of the changes MCP tool.
type changesInput struct {
	Since string `json:"since" jsonschema:"RFC 3339 time, for example 2026-12-01T10:00:00Z"`
}

// addQueryTools adds one MCP tool for each query command.
func (w workspace) addQueryTools(server *mcp.Server) {
	addQueryTool(server, w, "list", "List the current resources in the inventory store. Filter by type and managed status.", func(in listInput) queryArgs {
		return queryArgs{Type: in.Type, Managed: in.Managed}
	})
	idArgs := func(in idInput) queryArgs { return queryArgs{ID: in.ID} }
	addQueryTool(server, w, "show", "Show the current version of one resource.", idArgs)
	addQueryTool(server, w, "history", "Show each version of one resource, removals included.", idArgs)
	addQueryTool(server, w, "blame", "Show the version, the author, and the reason of the last change of each field of one resource.", idArgs)
	addQueryTool(server, w, "changes", "List the versions written at or after a time.", func(in changesInput) queryArgs {
		return queryArgs{Since: in.Since}
	})
}

func addQueryTool[In any](server *mcp.Server, w workspace, name, description string, args func(In) queryArgs) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		result, err := w.query(ctx, name, args(in))
		return nil, result, err
	})
}
