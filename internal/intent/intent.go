// Package intent reads the intent file and the request file.
//
// The intent file is in the infrastructure repository.
// It holds what a person wants from a stack: the purpose, the protected addresses, and the rules for a change.
// The request file names the changes that a person asked for.
//
// An error in a file is an error for the caller.
// The package does not fill in a missing field.
package intent

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/strictjson"
)

// These are the actions that a request can name.
const (
	ActionCreate  Action = "create"
	ActionUpdate  Action = "update"
	ActionDelete  Action = "delete"
	ActionReplace Action = "replace"
	// ActionForget removes a resource from the state. The real object stays.
	ActionForget Action = "forget"
	// ActionReplaceForget creates a new object and removes the old object from the state. The old object stays.
	ActionReplaceForget Action = "replace-forget"
)

var actions = []Action{ActionCreate, ActionUpdate, ActionDelete, ActionReplace, ActionForget, ActionReplaceForget}

// Action is one action on one address.
type Action string

// Intent is the content of the intent file.
type Intent struct {
	// Purpose tells what the stack is for.
	Purpose string `json:"purpose"`
	// Protected holds the addresses that a change must not delete, replace, or forget.
	Protected []Protected `json:"protected"`
	// Rules holds the rules for a change as free text.
	Rules []string `json:"rules"`
}

// Protected is one protected address with the reason for the protection.
type Protected struct {
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

// Request is the content of the request file.
type Request struct {
	Changes []Change `json:"changes"`
}

// Change is one change that a person asked for.
type Change struct {
	Address string `json:"address"`
	Action  Action `json:"action"`
}

// Names reports whether the request names address with action.
// The address must be exactly the same text.
// A nil request names nothing.
func (r *Request) Names(address string, action Action) bool {
	return r != nil && slices.Contains(r.Changes, Change{Address: address, Action: action})
}

// Load reads the intent file at path.
func Load(path string) (Intent, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Intent{}, fmt.Errorf("read the intent file: %w", err)
	}
	return Decode(raw)
}

// Decode decodes and checks one intent file.
// Each field must be present. A list can be empty.
func Decode(raw []byte) (Intent, error) {
	var in Intent
	err := strictjson.Decode(raw, &in, strictjson.Fold)
	if err == nil {
		err = in.check()
	}
	if err != nil {
		return Intent{}, fmt.Errorf("the intent file is not valid: %w", err)
	}
	return in, nil
}

func (in Intent) check() error {
	if blank(in.Purpose) {
		return errors.New("purpose is empty")
	}
	if in.Protected == nil {
		return errors.New("protected is missing: use an empty list when no address is protected")
	}
	if in.Rules == nil {
		return errors.New("rules is missing: use an empty list when the stack has no rule")
	}
	seen := map[string]bool{}
	for i, p := range in.Protected {
		if _, err := ParseAddress(p.Address); err != nil {
			return fmt.Errorf("protected[%d]: address %q: %w", i, p.Address, err)
		}
		if blank(p.Reason) {
			return fmt.Errorf("protected[%d]: reason is empty", i)
		}
		if seen[p.Address] {
			return fmt.Errorf("protected[%d]: address %q is in the list two times", i, p.Address)
		}
		seen[p.Address] = true
	}
	if i := slices.IndexFunc(in.Rules, blank); i >= 0 {
		return fmt.Errorf("rules[%d] is empty", i)
	}
	return nil
}

// LoadRequest reads the request file at path.
func LoadRequest(path string) (Request, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Request{}, fmt.Errorf("read the request file: %w", err)
	}
	return DecodeRequest(raw)
}

// DecodeRequest decodes and checks one request file.
// An empty list of changes is valid and permits no change.
func DecodeRequest(raw []byte) (Request, error) {
	var req Request
	err := strictjson.Decode(raw, &req, strictjson.Fold)
	if err == nil {
		err = req.check()
	}
	if err != nil {
		return Request{}, fmt.Errorf("the request file is not valid: %w", err)
	}
	return req, nil
}

func (r Request) check() error {
	if r.Changes == nil {
		return errors.New("changes is missing")
	}
	seen := map[Change]bool{}
	for i, c := range r.Changes {
		addr, err := ParseAddress(c.Address)
		if err != nil {
			return fmt.Errorf("changes[%d]: address %q: %w", i, c.Address, err)
		}
		if addr.Kind != KindResource && addr.Kind != KindOutput {
			return fmt.Errorf("changes[%d]: address %q is not one resource or one output: name each resource", i, c.Address)
		}
		if !slices.Contains(actions, c.Action) {
			return fmt.Errorf("changes[%d]: action %q is not one of %q", i, c.Action, actions)
		}
		if seen[c] {
			return fmt.Errorf("changes[%d]: %s %q is in the list two times", i, c.Action, c.Address)
		}
		seen[c] = true
	}
	return nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }
