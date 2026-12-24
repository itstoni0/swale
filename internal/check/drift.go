package check

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/intent"
)

// UnsetDrift is drift in attributes that the configuration of a resource does not set.
// It holds the names of the attributes and no value.
type UnsetDrift struct {
	Address    string   `json:"address"`
	Attributes []string `json:"attributes"`
}

// configModule is one module of configuration in a plan.
type configModule struct {
	Resources []struct {
		Address     string                     `json:"address"`
		Expressions map[string]json.RawMessage `json:"expressions"`
	} `json:"resources"`
	ModuleCalls map[string]struct {
		Module *configModule `json:"module"`
	} `json:"module_calls"`
}

// expressions returns the attributes and the blocks that the configuration of the resource sets.
// The bool is false when the configuration does not hold the resource.
func (m *configModule) expressions(a intent.Address) (map[string]json.RawMessage, bool) {
	modules, resource := a.Config()
	for _, name := range modules {
		if m == nil {
			return nil, false
		}
		m = m.ModuleCalls[name].Module
	}
	if m == nil {
		return nil, false
	}
	for _, res := range m.Resources {
		if res.Address == resource {
			return res.Expressions, true
		}
	}
	return nil, false
}

// checkDrift applies the rule for drift to each entry of resource_drift.
// Drift in an attribute that the configuration does not set goes to a list that does not change the result.
func (v *Verdict) checkDrift(p plan) {
	var config struct {
		RootModule *configModule `json:"root_module"`
	}
	// A configuration that cannot be read holds no resource, so each difference fails.
	if json.Unmarshal(p.Configuration, &config) != nil {
		config.RootModule = nil
	}
	for i, rc := range p.ResourceDrift {
		c, err := rc.understand()
		if err != nil {
			v.add(RulePlanUnknown, c.address, fmt.Sprintf("Swale does not understand resource_drift[%d]: %v.", i, err))
			v.add(RuleDrift, c.address, "Terraform reports that this resource changed outside Terraform.")
			continue
		}
		unset, err := rc.drift(c, config.RootModule)
		if err != nil {
			v.add(RuleDrift, c.address, fmt.Sprintf("Terraform reports that this resource changed outside Terraform: %v. Bring the change into the code or undo it, and make a new plan.", err))
			continue
		}
		if len(unset) > 0 {
			v.DriftNotConfigured = append(v.DriftNotConfigured, UnsetDrift{Address: c.address, Attributes: unset})
		}
	}
	slices.SortFunc(v.DriftNotConfigured, func(a, b UnsetDrift) int { return strings.Compare(a.Address, b.Address) })
}

// drift returns the names of the attributes that changed and that the configuration does not set.
// drift returns an error when the drift must fail the check.
func (rc resourceChange) drift(c change, config *configModule) ([]string, error) {
	if c.kind != intent.ActionUpdate && c.kind != kindNoOp {
		return nil, errors.New("the object is not there or is not the same object")
	}
	if c.deposed {
		return nil, errors.New("the object is deposed")
	}
	if bytes.Contains(rc.Change.AfterUnknown, []byte("true")) {
		return nil, errors.New("a value is not known")
	}
	if present(rc.Change.BeforeIdentity) && present(rc.Change.AfterIdentity) && !same(decode(rc.Change.BeforeIdentity), decode(rc.Change.AfterIdentity)) {
		return nil, errors.New("the identity of the object changed")
	}
	// understand made sure that a value that is not null is an object.
	before, _ := decode(rc.Change.Before).(map[string]any)
	after, _ := decode(rc.Change.After).(map[string]any)
	names := differences(before, after)
	if len(names) == 0 {
		return nil, nil
	}
	set, ok := config.expressions(c.parsed)
	if !ok {
		return nil, errors.New("the plan does not hold a configuration for it that Swale can read")
	}
	var unset, failed []string
	for _, name := range names {
		expression, isSet := set[name]
		inner, ok := []string(nil), false
		switch {
		case isSet:
			inner, ok = blockDrift(expression, before[name], after[name])
		case name != "id" && name != "arn" && !holdsObject(before[name]) && !holdsObject(after[name]):
			unset = append(unset, name)
			continue
		}
		if !ok {
			failed = append(failed, name)
		}
		for _, attribute := range inner {
			unset = append(unset, name+"."+attribute)
		}
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("the configuration sets these attributes, or Swale cannot prove that it does not: %s", strings.Join(failed, ", "))
	}
	slices.Sort(unset)
	return slices.Compact(unset), nil
}

// blockDrift compares the blocks of one type, for which the configuration has a list of blocks.
// blockDrift returns the attributes that changed and that no block of this type sets.
// The bool is false when the configuration can set a part that changed.
//
// A set of blocks has no stable order, so an attribute that one block sets counts as set in each block.
// The configuration in a plan does not hold a dynamic block.
// The number of blocks must thus be the same in the configuration, before the drift, and after the drift.
func blockDrift(expression json.RawMessage, before, after any) ([]string, bool) {
	var blocks []map[string]json.RawMessage
	if json.Unmarshal(expression, &blocks) != nil {
		return nil, false
	}
	old, _ := before.([]any)
	now, _ := after.([]any)
	if len(old) != len(blocks) || len(now) != len(blocks) {
		return nil, false
	}
	var unset []string
	for i := range old {
		a, okA := old[i].(map[string]any)
		b, okB := now[i].(map[string]any)
		if !okA || !okB {
			return nil, false
		}
		for _, name := range differences(a, b) {
			isSet := slices.ContainsFunc(blocks, func(block map[string]json.RawMessage) bool {
				_, ok := block[name]
				return ok
			})
			if isSet || holdsObject(a[name]) || holdsObject(b[name]) {
				return nil, false
			}
			unset = append(unset, name)
		}
	}
	return unset, true
}

// decode decodes a value that is part of valid JSON. A number keeps its text.
func decode(raw json.RawMessage) any {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(&value)
	return value
}

// differences returns the sorted names of the attributes that are not the same.
func differences(a, b map[string]any) []string {
	names := map[string]bool{}
	for _, obj := range []map[string]any{a, b} {
		for name := range obj {
			va, inA := a[name]
			vb, inB := b[name]
			// Terraform writes each attribute of an object, also when it is null.
			// Only a map can lack a key, and a key with an empty text is not the same as no key.
			if !same(va, vb) || inA != inB && (va != nil || vb != nil) {
				names[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// same compares two values. Null, an empty text, an empty list, and an empty map are the same.
// A list that holds an empty block is not empty, because the block itself can have an effect.
func same(a, b any) bool {
	if empty(a) || empty(b) {
		return empty(a) && empty(b)
	}
	switch a := a.(type) {
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, same)
	case map[string]any:
		b, ok := b.(map[string]any)
		return ok && len(differences(a, b)) == 0
	}
	switch b.(type) {
	case []any, map[string]any:
		return false
	}
	return a == b
}

func empty(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return false
}

// holdsObject reports whether value is or holds an object.
// Such a value can come from a dynamic block, and the configuration in a plan does not show that block.
func holdsObject(value any) bool {
	switch value := value.(type) {
	case []any:
		return slices.ContainsFunc(value, holdsObject)
	case map[string]any:
		return len(value) > 0
	}
	return false
}
