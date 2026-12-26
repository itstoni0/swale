// Package managed marks each inventory resource from the Terraform state of a repository.
// The repository can hold Terragrunt units and plain Terraform roots.
// Mark reads state as JSON.
// Mark does not write state.
package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Mark refused the call or could not read state.
var (
	ErrNilRunner    = errors.New("runner is nil")
	ErrNilContext   = errors.New("context is nil")
	ErrEmptyRoot    = errors.New("repository path is empty")
	ErrNotDirectory = errors.New("repository path is not a directory")
	ErrStateUnread  = errors.New("state could not be read")
)

// UnreadError names the units whose state Mark could not read.
// Units holds each path relative to the repository root, with slashes, in sorted order.
// Units holds Terragrunt units and plain Terraform roots.
// The repository root itself is ".".
// Roots holds the paths in Units that are plain Terraform roots.
// Err holds one error for each unit.
// An UnreadError matches ErrStateUnread.
type UnreadError struct {
	Units []string
	Roots []string
	Err   error
}

// Error names the number of units, each unit, and the cause.
func (e *UnreadError) Error() string {
	noun := "units"
	if len(e.Units) == 1 {
		noun = "unit"
	}
	return fmt.Sprintf("%s for %d %s: %s: %v", ErrStateUnread, len(e.Units), noun, strings.Join(e.Units, ", "), e.Err)
}

// Unwrap returns ErrStateUnread and the cause.
func (e *UnreadError) Unwrap() []error {
	return []error{ErrStateUnread, e.Err}
}

// Mark sets Managed on each resource in inv.
// Mark reads Terragrunt units under root with Terragrunt.
// Mark reads the local state file of each plain Terraform root under root with no command.
// Mark reads the remote state of a plain Terraform root only when remote permits it.
// Mark returns a new resource list.
// Mark leaves inv unchanged.
// A resource is managed when its ID or its ARN is in state.
// A Google Cloud resource is managed when its type and its ID are in state.
// A resource is unmanaged when every unit state was read and the ID and the ARN are absent from state.
// A resource is unknown when it has no ID and no ARN.
// A resource is unknown when a unit state could not be read and the resource did not match other state.
// When a unit state could not be read, the error is an *UnreadError that names each such unit.
func Mark(ctx context.Context, run Runner, root string, inv inventory.Inventory, remote Remote) (inventory.Inventory, error) {
	if run == nil {
		return inv, fmt.Errorf("mark resources: %w", ErrNilRunner)
	}
	if ctx == nil {
		return inv, fmt.Errorf("mark resources: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return inv, fmt.Errorf("mark resources: %w", err)
	}
	if strings.TrimSpace(root) == "" {
		return inv, fmt.Errorf("mark resources: %w", ErrEmptyRoot)
	}
	root = filepath.Clean(root)
	info, err := os.Stat(root)
	if err != nil {
		return inv, fmt.Errorf("mark resources: %w", err)
	}
	if !info.IsDir() {
		return inv, fmt.Errorf("mark resources: %w: %s", ErrNotDirectory, root)
	}

	out := inv
	out.Resources = slices.Clone(inv.Resources)

	findOut, err := run.Run(ctx, root, "terragrunt", "find", "--json")
	if err != nil {
		assign(out.Resources, nil, true)
		return out, fmt.Errorf("mark resources: %w: find units: %w", ErrStateUnread, err)
	}
	dirs, err := parseFind(root, findOut)
	if err != nil {
		assign(out.Resources, nil, true)
		return out, fmt.Errorf("mark resources: %w: find units: %w", ErrStateUnread, err)
	}

	known := make(map[string]struct{})
	var unread error
	// Find the plain roots first, because a Terragrunt command can write files into a unit directory.
	states, err := findStates(root, dirs)
	if err != nil {
		assign(out.Resources, nil, true)
		return out, fmt.Errorf("mark resources: %w: find Terraform roots: %w", ErrStateUnread, err)
	}
	var units, roots []string
	for _, state := range states {
		if err := state.read(ctx, remote, known); err != nil {
			unread = errors.Join(unread, fmt.Errorf("read state of Terraform root %s: %w", state.root, err))
			units, roots = append(units, state.root), append(roots, state.root)
		}
	}
	for _, dir := range dirs {
		showOut, runErr := run.Run(ctx, dir, "terragrunt", "show", "-json")
		if runErr == nil {
			ids, parseErr := parseShow(showOut)
			if parseErr == nil {
				for id := range ids {
					known[id] = struct{}{}
				}
				continue
			}
			runErr = parseErr
		}
		// The error names the unit relative to root, because root can be a copy that is removed after the read.
		unit := relUnit(root, dir)
		unread = errors.Join(unread, fmt.Errorf("show %s: %w", unit, runErr))
		units = append(units, unit)
	}
	assign(out.Resources, known, unread != nil)
	if unread != nil {
		slices.Sort(units)
		return out, fmt.Errorf("mark resources: %w", &UnreadError{Units: units, Roots: roots, Err: unread})
	}
	return out, nil
}

// foundComponent is one item from `terragrunt find --json`.
type foundComponent struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// parseFind returns the unit directories under root.
// parseFind skips a stack.
// parseFind returns each unit directory once.
func parseFind(root string, data []byte) ([]string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("find JSON is empty")
	}
	var items []foundComponent
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("parse find JSON: %w", err)
	}
	dirs := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Type != "unit" {
			continue
		}
		dir, err := unitDir(root, item.Path)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// unitDir joins rel to root.
// unitDir rejects a path that leaves root.
func unitDir(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", errors.New("unit path is empty")
	}
	// filepath.Join places an absolute rel under root.
	// Reject an absolute rel before Join.
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("unit path %q escapes the repository", rel)
	}
	root = filepath.Clean(root)
	full := filepath.Clean(filepath.Join(root, rel))
	sep := string(filepath.Separator)
	if full != root && !strings.HasPrefix(full, root+sep) {
		return "", fmt.Errorf("unit path %q escapes the repository", rel)
	}
	return full, nil
}

// relUnit returns dir relative to root, with slashes.
// unitDir makes sure that dir is root or is under root.
func relUnit(root, dir string) string {
	if dir == root {
		return "."
	}
	return filepath.ToSlash(strings.TrimPrefix(dir, root+string(filepath.Separator)))
}

// showDocument is the JSON document from `terraform show -json`.
type showDocument struct {
	Values *showValues `json:"values"`
}

// showValues holds the root module from show JSON.
type showValues struct {
	RootModule *moduleState `json:"root_module"`
}

// moduleState is one Terraform module in show JSON.
type moduleState struct {
	Resources    []resourceState `json:"resources"`
	ChildModules []moduleState   `json:"child_modules"`
}

// resourceState is one resource in show JSON.
type resourceState struct {
	Mode   string         `json:"mode"`
	Type   string         `json:"type"`
	Values map[string]any `json:"values"`
}

// parseShow returns the ID and ARN values for managed resources.
func parseShow(data []byte) (map[string]struct{}, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("state JSON is empty")
	}
	var doc showDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse state JSON: %w", err)
	}
	if doc.Values == nil {
		return nil, errors.New("state JSON has no values")
	}
	ids := make(map[string]struct{})
	if doc.Values.RootModule != nil {
		collect(doc.Values.RootModule, ids)
	}
	return ids, nil
}

// collect adds each managed ID and each managed ARN.
// collect walks each child module.
func collect(mod *moduleState, ids map[string]struct{}) {
	for _, res := range mod.Resources {
		if res.Mode != "managed" {
			continue
		}
		addResource(ids, res.Type, res.Values)
	}
	for i := range mod.ChildModules {
		collect(&mod.ChildModules[i], ids)
	}
}

// addResource adds the identities of one managed resource in state.
func addResource(ids map[string]struct{}, typ string, values map[string]any) {
	addIdentity(ids, typ, values["id"])
	addIdentity(ids, typ, values["arn"])
	addMembers(ids, typ, values)
}

// addIdentity stores a text ID or ARN.
// addIdentity ignores a value that is not text.
// addIdentity ignores blank text.
func addIdentity(ids map[string]struct{}, typ string, value any) {
	text, ok := value.(string)
	if !ok {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	ids[identity(typ, text)] = struct{}{}
}

// identity returns the key that matches a resource with its state.
// Two Google Cloud types can have the same ID, for example google_project and google_firebase_project.
// The key of a Google Cloud resource thus holds the type.
func identity(typ, id string) string {
	switch typ {
	case typeIAMMember:
		// The provider keeps the project as the code gives it, with or without this prefix.
		id = strings.TrimPrefix(id, "projects/")
	case typeAccountKey:
		// The provider creates a key through projects/-, so the project in the ID can be a wildcard.
		// The email address and the key ID are sufficient.
		if _, rest, ok := strings.Cut(id, "/serviceAccounts/"); ok {
			id = rest
		}
	}
	if strings.HasPrefix(typ, "google_") {
		return typ + "/" + id
	}
	return id
}

// assign sets Managed on each resource.
func assign(resources []inventory.Resource, known map[string]struct{}, unread bool) {
	for i := range resources {
		resources[i].Managed = resourceStatus(resources[i], known, unread)
	}
}

// resourceStatus returns the managed status for one resource.
func resourceStatus(res inventory.Resource, known map[string]struct{}, unread bool) inventory.ManagedStatus {
	id := strings.TrimSpace(res.ID)
	arn := strings.TrimSpace(res.ARN)
	if id == "" && arn == "" {
		return inventory.StatusUnknown
	}
	if id != "" {
		if _, ok := known[identity(res.Type, id)]; ok {
			return inventory.StatusManaged
		}
	}
	if arn != "" {
		if _, ok := known[arn]; ok {
			return inventory.StatusManaged
		}
	}
	if unread {
		return inventory.StatusUnknown
	}
	return inventory.StatusUnmanaged
}
