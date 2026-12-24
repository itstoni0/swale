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
	"regexp"
	"strings"
	"time"

	"github.com/itstoni0/swale/internal/check"
	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// defaultMaxAge is the maximum age of the inventory when the user gives no -max-age.
const defaultMaxAge = 24 * time.Hour

var planHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checkArgs is the input of one check.
// A nil pointer means that the user did not give the option.
// An empty value is an error, so that an empty variable in a pipeline does not turn off a rule.
type checkArgs struct {
	Plan    string  `json:"plan" jsonschema:"path of the plan JSON file from terraform show -json"`
	Intent  string  `json:"intent" jsonschema:"path of the intent file"`
	Request *string `json:"request,omitempty" jsonschema:"path of the request file; when it is given, each change must be in the request"`
	Expect  *string `json:"expect,omitempty" jsonschema:"SHA-256 hash that the plan JSON must have"`
	MaxAge  *string `json:"max_age,omitempty" jsonschema:"maximum age of the inventory, for example 24h, which is the default"`
}

// check checks one plan.
// When w has an output directory, check also uses the inventory store and the scan log in it.
// check returns an error when it cannot read an input. An unsafe plan is not an error.
func (w workspace) check(ctx context.Context, args checkArgs) (check.Verdict, error) {
	fail := func(err error) (check.Verdict, error) { return check.Verdict{}, err }
	if args.Plan == "" {
		return fail(errors.New("plan is required"))
	}
	if args.Intent == "" {
		return fail(errors.New("intent is required"))
	}
	var in check.Input
	var err error
	if args.Expect != nil {
		in.Expect = strings.ToLower(*args.Expect)
		if !planHash.MatchString(in.Expect) {
			return fail(errors.New("expect is not a SHA-256 hash of 64 hex characters"))
		}
	}
	if in.Intent, err = intent.Load(args.Intent); err != nil {
		return fail(err)
	}
	if args.Request != nil {
		req, err := intent.LoadRequest(*args.Request)
		if err != nil {
			return fail(err)
		}
		in.Request = &req
	}
	maxAge := defaultMaxAge
	if args.MaxAge != nil {
		if maxAge, err = time.ParseDuration(*args.MaxAge); err != nil || maxAge <= 0 {
			return fail(errors.New("max-age is not a time of more than zero, for example 24h"))
		}
		if w.dir == "" {
			return fail(errors.New("max-age needs -dir"))
		}
	}
	if w.dir != "" {
		if in.Inventory, err = w.checkInventory(ctx, maxAge); err != nil {
			return fail(err)
		}
	}
	if in.Plan, err = os.ReadFile(args.Plan); err != nil {
		return fail(fmt.Errorf("read the plan: %w", err))
	}
	return check.Run(in), nil
}

// checkInventory reads the removed resources and the time of the last complete scan.
// checkInventory does not create a store.
func (w workspace) checkInventory(ctx context.Context, maxAge time.Duration) (*check.Inventory, error) {
	store, err := openExisting(filepath.Join(w.dir, storeDir))
	if err != nil {
		return nil, err
	}
	last, err := watch.LastComplete(filepath.Join(w.dir, watch.LogFile))
	if err != nil {
		return nil, err
	}
	removed, err := inventory.Removed(ctx, store)
	if err != nil {
		return nil, err
	}
	return &check.Inventory{Removed: removed, LastScan: last, MaxAge: maxAge, Now: time.Now()}, nil
}

// failed returns an error when the verdict is not a pass.
func failed(v check.Verdict) error {
	if v.Result == check.Pass {
		return nil
	}
	return fmt.Errorf("the plan failed the check: number of findings: %d", len(v.Findings))
}

// runCheck runs swale check and writes the verdict to out.
// A verdict that is not a pass gives an error, so that the command exits with status 1.
func runCheck(ctx context.Context, args []string, out io.Writer) error {
	var w workspace
	var in checkArgs
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.StringVar(&in.Plan, "plan", "", "plan JSON `file` from terraform show -json")
	fs.StringVar(&in.Intent, "intent", "", "intent `file`")
	option := func(dst **string) func(string) error {
		return func(value string) error {
			*dst = &value
			return nil
		}
	}
	fs.Func("request", "request `file`; when it is given, each change must be in the request", option(&in.Request))
	fs.Func("expect", "SHA-256 `hash` that the plan JSON must have", option(&in.Expect))
	fs.Func("max-age", "maximum age of the inventory as a `duration`; the default is 24h", option(&in.MaxAge))
	fs.Func("dir", "output `directory` of swale discover; when it is given, the check uses the inventory", func(value string) error {
		if value == "" {
			return errors.New("the directory is empty")
		}
		w.dir = value
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	v, err := w.check(ctx, in)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(out).Encode(v), failed(v))
}

// addCheckTool adds the check tool to server.
// The tool always uses the inventory in the output directory of the server.
// The tool marks a verdict that is not a pass as an error, as the command does with its exit status.
func (w workspace) addCheckTool(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "check", Description: "Check one Terraform plan against the intent file, an optional request file, and the inventory. The verdict is for the one plan that has the returned hash. Swale does not run apply."}, func(ctx context.Context, _ *mcp.CallToolRequest, in checkArgs) (*mcp.CallToolResult, check.Verdict, error) {
		v, err := w.check(ctx, in)
		if err != nil || failed(v) == nil {
			return nil, v, err
		}
		// The library adds no content to a result with IsError. A verdict holds only text, so Marshal cannot fail.
		text, _ := json.Marshal(v)
		return &mcp.CallToolResult{IsError: true, StructuredContent: v, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, v, nil
	})
}
