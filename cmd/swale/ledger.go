package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/itstoni0/swale/internal/ledger"
	"github.com/itstoni0/swale/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ledgerDir is the change ledger directory under the output directory.
const ledgerDir = "ledger"

const ledgerUsage = "usage: swale ledger {append|verify|export} [-dir output] [-plan plan.json -request request.json] [-id change -out directory]"

// changeRequest is the request file of swale ledger append.
// The field names are the field names of a stored record.
// The file has no plan, because the plan comes from -plan.
// The file has no time, because the ledger records the time of the append.
type changeRequest struct {
	ID        string                `json:"id"`
	Request   ledger.Request        `json:"request"`
	Requester string                `json:"requester"`
	Approver  string                `json:"approver"`
	CommitSHA string                `json:"commit_sha"`
	Policy    []ledger.PolicyResult `json:"policy"`
	CI        ledger.CIRun          `json:"ci_run"`
	Apply     ledger.ApplyResult    `json:"apply"`
	State     []ledger.StateLink    `json:"state"`
}

// appendResult is the output of one append.
type appendResult struct {
	ID         string `json:"id"`
	Sequence   int    `json:"sequence"`
	Hash       string `json:"hash"`
	PrevHash   string `json:"prev_hash"`
	SamePerson bool   `json:"same_person" jsonschema:"true when the requester and the approver are the same person"`
}

// dutyFinding is one record whose requester and approver are the same person.
type dutyFinding struct {
	ID        string `json:"id"`
	Sequence  int    `json:"sequence"`
	Requester string `json:"requester"`
	Approver  string `json:"approver"`
}

// chainBreak is the first broken record.
// Line is the line number in the ledger file.
// ID is empty when the line has no change ID.
type chainBreak struct {
	Line   int    `json:"line"`
	ID     string `json:"id,omitempty"`
	Reason string `json:"reason"`
}

// verifyResult is the output of one verify.
// Head is the hash of the last record.
type verifyResult struct {
	Valid      bool          `json:"valid"`
	Records    int           `json:"records"`
	Head       string        `json:"head"`
	SamePerson []dutyFinding `json:"same_person"`
	Break      *chainBreak   `json:"break,omitempty"`
}

// exportResult is the output of one export.
type exportResult struct {
	ID  string `json:"id"`
	Out string `json:"out"`
}

func (b chainBreak) Error() string {
	if b.ID == "" {
		return fmt.Sprintf("ledger record at line %d is broken: %s", b.Line, b.Reason)
	}
	return fmt.Sprintf("ledger record %s at line %d is broken: %s", b.ID, b.Line, b.Reason)
}

// ledgerAppend reads the plan file and the request file and appends one record.
// The ledger redacts the plan before it stores the record.
func (w workspace) ledgerAppend(ctx context.Context, planPath, requestPath string) (appendResult, error) {
	if planPath == "" {
		return appendResult{}, errors.New("-plan is required")
	}
	if requestPath == "" {
		return appendResult{}, errors.New("-request is required")
	}
	plan, err := os.ReadFile(planPath)
	if err != nil {
		return appendResult{}, fmt.Errorf("read plan: %w", err)
	}
	raw, err := os.ReadFile(requestPath)
	if err != nil {
		return appendResult{}, fmt.Errorf("read request: %w", err)
	}
	req, err := decodeRequest(raw)
	if err != nil {
		return appendResult{}, err
	}
	lg, err := ledger.Open(filepath.Join(w.dir, ledgerDir))
	if err != nil {
		return appendResult{}, err
	}
	rec, err := lg.Append(ctx, ledger.Input{
		ID:        req.ID,
		Request:   req.Request,
		Requester: req.Requester,
		Approver:  req.Approver,
		CommitSHA: req.CommitSHA,
		Plan:      plan,
		Policy:    req.Policy,
		CI:        req.CI,
		Apply:     req.Apply,
		State:     req.State,
	})
	if err != nil {
		return appendResult{}, err
	}
	return appendResult{
		ID:         rec.ID,
		Sequence:   rec.Sequence,
		Hash:       rec.Hash,
		PrevHash:   rec.PrevHash,
		SamePerson: len(ledger.SamePerson([]ledger.Record{rec})) == 1,
	}, nil
}

// decodeRequest decodes one request file.
// An unknown field is an error, so that a misspelled field does not drop a value.
func decodeRequest(raw []byte) (changeRequest, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var req changeRequest
	if err := dec.Decode(&req); err != nil {
		return changeRequest{}, fmt.Errorf("request file is not valid: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return changeRequest{}, errors.New("request file is not valid: extra data after the JSON value")
		}
		return changeRequest{}, fmt.Errorf("request file is not valid: %w", err)
	}
	return req, nil
}

// ledgerVerify checks the hash chain and reports each record whose requester and approver are the same person.
// A broken chain returns the result and an error that names the first broken record.
func (w workspace) ledgerVerify(ctx context.Context) (verifyResult, error) {
	lg, err := w.openLedger()
	if err != nil {
		return verifyResult{}, err
	}
	br, bad, err := lg.Verify(ctx)
	if err == nil && bad {
		cb := chainBreak{Line: br.Position, ID: br.ID, Reason: br.Reason}
		return verifyResult{SamePerson: []dutyFinding{}, Break: &cb}, cb
	}
	var recs []ledger.Record
	if err == nil {
		recs, err = lg.List(ctx)
	}
	if err != nil {
		return verifyResult{}, err
	}
	res := verifyResult{Valid: true, Records: len(recs), SamePerson: []dutyFinding{}}
	if len(recs) > 0 {
		res.Head = recs[len(recs)-1].Hash
	}
	for _, f := range ledger.SamePerson(recs) {
		res.SamePerson = append(res.SamePerson, dutyFinding{ID: f.ID, Sequence: f.Sequence, Requester: f.Requester, Approver: f.Approver})
	}
	return res, nil
}

// ledgerExport writes the evidence bundle of one change into out.
func (w workspace) ledgerExport(ctx context.Context, id, out string) (exportResult, error) {
	lg, err := w.openLedger()
	if err != nil {
		return exportResult{}, err
	}
	if err := lg.Export(ctx, out, id); err != nil {
		return exportResult{}, err
	}
	return exportResult{ID: id, Out: out}, nil
}

// openLedger opens the ledger for a read.
// openLedger does not create a ledger, so that a wrong -dir does not verify as an empty ledger.
func (w workspace) openLedger() (*ledger.Ledger, error) {
	path := filepath.Join(w.dir, ledgerDir)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no ledger at %s: run swale ledger append first", path)
		}
		return nil, err
	}
	return ledger.Open(path)
}

// runLedger runs one swale ledger subcommand.
func runLedger(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(ledgerUsage)
	}
	op := args[0]
	switch op {
	case "append", "verify", "export":
	default:
		return fmt.Errorf("unknown ledger command %q", op)
	}
	var w workspace
	var plan, request, id, dest string
	fs := flag.NewFlagSet("ledger "+op, flag.ContinueOnError)
	fs.StringVar(&w.dir, "dir", report.DefaultDir, "local output directory that holds the ledger")
	switch op {
	case "append":
		fs.StringVar(&plan, "plan", "", "Terraform plan JSON file")
		fs.StringVar(&request, "request", "", "change request JSON file")
	case "export":
		fs.StringVar(&id, "id", "", "change id")
		fs.StringVar(&dest, "out", "", "empty directory for the evidence bundle")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	var result any
	var err error
	switch op {
	case "append":
		result, err = w.ledgerAppend(ctx, plan, request)
	case "verify":
		result, err = w.ledgerVerify(ctx)
	case "export":
		result, err = w.ledgerExport(ctx, id, dest)
	}
	// A broken chain prints the result, so that the output names the broken record.
	// Another error prints no result.
	if err != nil && !errors.As(err, new(chainBreak)) {
		return err
	}
	if encErr := json.NewEncoder(out).Encode(result); encErr != nil {
		return errors.Join(err, encErr)
	}
	return err
}

// appendArgs is the input of the ledger_append tool.
type appendArgs struct {
	Plan    string `json:"plan" jsonschema:"path of the Terraform plan JSON file"`
	Request string `json:"request" jsonschema:"path of the change request JSON file"`
}

// exportArgs is the input of the ledger_export tool.
type exportArgs struct {
	ID  string `json:"id" jsonschema:"change id"`
	Out string `json:"out" jsonschema:"empty directory for the evidence bundle"`
}

// addLedgerTools adds the ledger tools to server.
func (w workspace) addLedgerTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "ledger_append", Description: "Append one change record to the ledger. The ledger redacts the plan before it stores the record. Swale does not run apply."}, func(ctx context.Context, _ *mcp.CallToolRequest, in appendArgs) (*mcp.CallToolResult, appendResult, error) {
		res, err := w.ledgerAppend(ctx, in.Plan, in.Request)
		return nil, res, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "ledger_verify", Description: "Check the ledger hash chain, name the first broken record, and report each record whose requester and approver are the same person."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, verifyResult, error) {
		res, err := w.ledgerVerify(ctx)
		return nil, res, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "ledger_export", Description: "Write the evidence bundle of one change into an empty directory."}, func(ctx context.Context, _ *mcp.CallToolRequest, in exportArgs) (*mcp.CallToolResult, exportResult, error) {
		res, err := w.ledgerExport(ctx, in.ID, in.Out)
		return nil, res, err
	})
}
