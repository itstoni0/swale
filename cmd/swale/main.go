// Command swale discovers cloud resources and prepares local import units.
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
	"syscall"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
	"github.com/itstoni0/swale/internal/report"
	"github.com/itstoni0/swale/internal/scan"
	"github.com/itstoni0/swale/internal/watch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// workspace is the output directory, the repository, and the settings of one command.
// provider is the cloud of a scan, and project is the Google Cloud project of a scan.
// stateProfile is the AWS profile that reads remote state. It is empty when the user gives no -state-profile.
// stateHost is the host of HCP Terraform that reads remote state. It is empty when the user gives no -state-host.
type workspace struct{ dir, repo, stateProfile, stateHost, provider, project string }

// storeDir is the inventory store directory under the output directory.
const storeDir = "inventory"

var sources = scan.AWSSources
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
		read, err := watch.LastRead(filepath.Join(w.dir, watch.LogFile))
		if err != nil {
			return nil, err
		}
		findings := report.Grade(inv, read, time.Now())
		return findings, report.Write(w.dir, findings)
	case "generate":
		return generate.Write(filepath.Join(w.dir, "units"), inv, catalog.Public())
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

// discover runs one scan into the store at path.
// discover returns the scan summary also when a source fails.
// discover appends one entry to the scan log, so that a reader knows the time of the last scan.
func (w workspace) discover(ctx context.Context, path string) (any, error) {
	when := time.Now()
	summary, err := w.scan(ctx, path, when)
	if summary.Source == "" {
		return nil, err
	}
	return summary, errors.Join(err, watch.Append(filepath.Join(w.dir, watch.LogFile), watch.NewEntry(when, summary, err)))
}

// scan runs one scan into the store at path at the time when.
// A zero time makes the scan use the current time.
// scan holds scanLock, so that two scans in this process never run at the same time.
func (w workspace) scan(ctx context.Context, path string, when time.Time) (scan.Summary, error) {
	scanLock.Lock()
	defer scanLock.Unlock()
	from, scope, err := w.target(ctx)
	if err != nil {
		return scan.Summary{}, err
	}
	store, err := inventory.Open(path)
	if err != nil {
		return scan.Summary{}, err
	}
	return scan.Run(ctx, scan.Request{
		Store:   store,
		Sources: from,
		Mark:    w.mark,
		Scope:   scope,
		Time:    when,
	})
}

// mark sets the managed status of each resource from the state of the units in the repository.
// mark reads the state in a private copy of the repository, so that the repository stays unchanged.
// mark removes the copy also when the state read fails.
// Only the state-read commands get the state profile.
// When the state of a Terragrunt unit could not be read and the user gave no state profile, the error tells that Swale did not read remote state.
func (w workspace) mark(ctx context.Context, inv inventory.Inventory) (marked inventory.Inventory, err error) {
	repo, err := managed.CopyRepo(ctx, w.repo)
	if err != nil {
		return inv, fmt.Errorf("mark resources: %w", err)
	}
	defer func() { err = errors.Join(err, repo.Remove()) }()
	runner := managed.ExecRunner{StateProfile: w.stateProfile, PluginCacheDir: repo.PluginCacheDir}
	marked, err = managed.Mark(ctx, runner, repo.Root, inv, managed.Remote{Profile: w.stateProfile, Host: w.stateHost})
	var unread *managed.UnreadError
	if w.stateProfile == "" && errors.As(err, &unread) && len(unread.Units) > len(unread.Roots) {
		err = fmt.Errorf("%w; remote state was not read: no -state-profile was given, so Swale gave Terragrunt no AWS credentials", err)
	}
	return marked, err
}

// current reads the present resources from the store at path.
// current does not create a store.
func current(ctx context.Context, path string) (inventory.Inventory, error) {
	store, err := openExisting(path)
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
	for _, tool := range []struct{ name, description string }{{"discover", "Scan the resources of an AWS account and Region or of a Google Cloud project into the versioned inventory store and record removals."}, {"report", "Grade the current inventory and write JSON and Markdown reports."}, {"generate", "Generate Terragrunt units for unmanaged resources."}} {
		mcp.AddTool(server, &mcp.Tool{Name: tool.name, Description: tool.description}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			result, err := w.run(ctx, tool.name)
			return nil, result, err
		})
	}
	w.addLedgerTools(server)
	w.addQueryTools(server)
	w.addCheckTool(server)
	w.addContextTool(server)
	return server
}
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: swale {discover|report|generate|watch|list|show|history|blame|changes|check|context|ledger|mcp} [-provider aws|gcp] [-project id] [-dir output] [-repo repository] [-state-profile profile] [-state-host host] [-interval duration] [-refresh duration]")
	}
	op := args[0]
	if op == "ledger" {
		return runLedger(ctx, args[1:], out)
	}
	if op == "check" {
		return runCheck(ctx, args[1:], out)
	}
	if op == "context" {
		return runContext(ctx, args[1:], out)
	}
	if queryOps[op] {
		return runQuery(ctx, op, args[1:], out)
	}
	switch op {
	case "discover", "report", "generate", "watch", "mcp":
	default:
		return fmt.Errorf("unknown command %q", op)
	}
	var w workspace
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.StringVar(&w.dir, "dir", report.DefaultDir, "local inventory and output directory")
	if op == "discover" || op == "watch" || op == "mcp" {
		fs.StringVar(&w.repo, "repo", ".", "Terragrunt or Terraform repository")
		fs.StringVar(&w.stateProfile, "state-profile", "", "AWS `profile` that reads remote Terraform state; only the commands that read state get it")
		fs.StringVar(&w.stateHost, "state-host", "", "HCP Terraform `host` that reads the remote state of a cloud block, for example app.terraform.io; the token is in the environment variable TF_TOKEN_app_terraform_io")
		w.providerFlags(fs)
	}
	interval := intervalFlag(fs, op)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if err := errors.Join(managed.CheckProfile(w.stateProfile), managed.CheckHost(w.stateHost)); err != nil {
		return err
	}
	if err := w.checkProvider(); err != nil {
		return err
	}
	switch op {
	case "watch":
		return w.watch(ctx, *interval, out)
	case "mcp":
		return w.serve(ctx, &mcp.StdioTransport{}, *interval)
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// The first signal starts a clean stop.
	// cancel restores the default signal action, so that a second signal stops the process at once.
	context.AfterFunc(ctx, cancel)
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		exitProcess(1)
	}
}
