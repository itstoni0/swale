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
	"time"

	"github.com/itstoni0/swale/internal/brief"
	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/ledger"
	"github.com/itstoni0/swale/internal/query"
	"github.com/itstoni0/swale/internal/report"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// contextArgs is the input of the context command and the context tool.
type contextArgs struct {
	Intent string `json:"intent" jsonschema:"path of the intent file"`
	JSON   bool   `json:"json,omitempty" jsonschema:"true writes the page as JSON; the default is Markdown"`
}

// contextPage returns the context page of the stack as text.
// contextPage does not create a store and does not create a ledger.
func (w workspace) contextPage(ctx context.Context, args contextArgs) (string, error) {
	if args.Intent == "" {
		return "", errors.New("intent is required")
	}
	in := brief.Input{Dir: w.dir, IntentPath: args.Intent, MaxAge: defaultMaxAge, Now: time.Now()}
	var err error
	if in.Intent, err = intent.Load(args.Intent); err != nil {
		return "", err
	}
	store, err := openExisting(filepath.Join(w.dir, storeDir))
	if err != nil {
		return "", err
	}
	all, err := query.New(store).Changes(ctx, time.Time{}.Format(time.RFC3339))
	if err != nil {
		return "", err
	}
	in.Versions = all.Versions
	if in.LastScan, err = watch.LastComplete(filepath.Join(w.dir, watch.LogFile)); err != nil {
		return "", err
	}
	if in.Ledger, err = w.ledgerRecords(ctx); err != nil {
		return "", err
	}
	page, err := brief.Build(in)
	if err != nil {
		return "", err
	}
	if !args.JSON {
		return page.Markdown(), nil
	}
	// A page holds only text and numbers, so Marshal cannot fail.
	text, _ := json.Marshal(page)
	return string(text) + "\n", nil
}

// ledgerRecords returns the records of the ledger, or nil when there is no ledger.
// A broken hash chain is an error.
func (w workspace) ledgerRecords(ctx context.Context) ([]ledger.Record, error) {
	if _, err := os.Stat(filepath.Join(w.dir, ledgerDir)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	lg, err := w.openLedger()
	if err != nil {
		return nil, err
	}
	recs, err := lg.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("the ledger is not valid, run swale ledger verify: %w", err)
	}
	return recs, nil
}

// runContext runs swale context and writes the page to out.
func runContext(ctx context.Context, args []string, out io.Writer) error {
	var w workspace
	var in contextArgs
	fs := flag.NewFlagSet("context", flag.ContinueOnError)
	fs.StringVar(&w.dir, "dir", report.DefaultDir, "output `directory` of swale discover")
	fs.StringVar(&in.Intent, "intent", "", "intent `file`")
	fs.BoolVar(&in.JSON, "json", false, "write the page as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if w.dir == "" {
		return errors.New("the directory is empty")
	}
	text, err := w.contextPage(ctx, in)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, text)
	return err
}

// addContextTool adds the context tool to server.
// The tool returns the page only as text, so that a client does not read the same content two times.
func (w workspace) addContextTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "context", Description: "Read this before you change a stack. Return one page with the purpose, the protected addresses, the rules, the live resources, the last changes, and the steps of a change."}, func(ctx context.Context, _ *mcp.CallToolRequest, in contextArgs) (*mcp.CallToolResult, any, error) {
		text, err := w.contextPage(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	})
}
