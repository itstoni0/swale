package check

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/strictjson"
)

// planFormat is the one plan format that this package understands.
// A later format can hold a kind of change that this package does not know.
const planFormat = "1.2"

// plan is the JSON document from terraform show -json for a saved plan.
// It names each property of format 1.2, so that the decoder refuses a property that this package does not know.
// A pointer shows if a property is present.
type plan struct {
	FormatVersion             string                `json:"format_version"`
	TerraformVersion          json.RawMessage       `json:"terraform_version"`
	Variables                 json.RawMessage       `json:"variables"`
	PlannedValues             json.RawMessage       `json:"planned_values"`
	ResourceDrift             []resourceChange      `json:"resource_drift"`
	ResourceChanges           []resourceChange      `json:"resource_changes"`
	DeferredChanges           []json.RawMessage     `json:"deferred_changes"`
	DeferredActionInvocations []json.RawMessage     `json:"deferred_action_invocations"`
	OutputChanges             map[string]planChange `json:"output_changes"`
	ActionInvocations         []json.RawMessage     `json:"action_invocations"`
	PriorState                json.RawMessage       `json:"prior_state"`
	Configuration             json.RawMessage       `json:"configuration"`
	RelevantAttributes        json.RawMessage       `json:"relevant_attributes"`
	Checks                    json.RawMessage       `json:"checks"`
	Timestamp                 json.RawMessage       `json:"timestamp"`
	Applyable                 *bool                 `json:"applyable"`
	Complete                  *bool                 `json:"complete"`
	Errored                   *bool                 `json:"errored"`
}

// resourceChange is one item of resource_changes or resource_drift.
type resourceChange struct {
	Address         string          `json:"address"`
	PreviousAddress string          `json:"previous_address"`
	ModuleAddress   string          `json:"module_address"`
	Mode            string          `json:"mode"`
	Type            string          `json:"type"`
	Name            string          `json:"name"`
	Index           json.RawMessage `json:"index"`
	IndexUnknown    bool            `json:"index_unknown"`
	ProviderName    string          `json:"provider_name"`
	Deposed         string          `json:"deposed"`
	Change          planChange      `json:"change"`
	ActionReason    string          `json:"action_reason"`
}

// planChange is the change of one resource or one output.
type planChange struct {
	Actions         []string        `json:"actions"`
	Before          json.RawMessage `json:"before"`
	After           json.RawMessage `json:"after"`
	AfterUnknown    json.RawMessage `json:"after_unknown"`
	BeforeSensitive json.RawMessage `json:"before_sensitive"`
	AfterSensitive  json.RawMessage `json:"after_sensitive"`
	ReplacePaths    json.RawMessage `json:"replace_paths"`
	Importing       json.RawMessage `json:"importing"`
	GeneratedConfig json.RawMessage `json:"generated_config"`
	BeforeIdentity  json.RawMessage `json:"before_identity"`
	AfterIdentity   json.RawMessage `json:"after_identity"`
}

// These kinds change no object. A request does not name them.
const (
	kindNoOp intent.Action = "no-op"
	kindRead intent.Action = "read"
)

// kinds maps each list of actions in a plan to one kind.
// Terraform defines no other list.
var kinds = map[string]intent.Action{
	"no-op":         kindNoOp,
	"read":          kindRead,
	"create":        intent.ActionCreate,
	"update":        intent.ActionUpdate,
	"delete":        intent.ActionDelete,
	"delete,create": intent.ActionReplace,
	"create,delete": intent.ActionReplace,
	"forget":        intent.ActionForget,
	"create,forget": intent.ActionReplaceForget,
	"forget,create": intent.ActionReplaceForget,
}

// change is one change that this package understands.
type change struct {
	address  string
	parsed   intent.Address
	previous intent.Address
	moved    bool
	deposed  bool
	kind     intent.Action
	typ      string
	// ids holds the native IDs and the ARN of the object. A finding must not show them.
	ids []string
	arn string
}

// kindOf returns the kind of the actions.
func kindOf(actions []string) (intent.Action, bool) {
	kind, ok := kinds[strings.Join(actions, ",")]
	// One text with a comma is not a list of two actions.
	return kind, ok && len(actions) == strings.Count(strings.Join(actions, ","), ",")+1
}

// present reports whether raw holds a value that is not null.
func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// understand checks one resource change and returns it in a short form.
// An error holds no value from the plan.
func (rc resourceChange) understand() (change, error) {
	c := change{address: rc.Address, typ: rc.Type, deposed: rc.Deposed != "", moved: rc.PreviousAddress != ""}
	var err error
	if c.parsed, err = intent.ParseAddress(rc.Address); err != nil || c.parsed.Kind != intent.KindResource && c.parsed.Kind != intent.KindData {
		return change{}, errors.New("the address is absent or is not a resource address")
	}
	if c.moved {
		if c.previous, err = intent.ParseAddress(rc.PreviousAddress); err != nil {
			return c, errors.New("the previous address is not a resource address")
		}
	}
	modes := map[intent.Kind]string{intent.KindResource: "managed", intent.KindData: "data"}
	if rc.Mode != modes[c.parsed.Kind] || rc.Type != c.parsed.Type {
		return c, errors.New("the mode or the type does not agree with the address")
	}
	if rc.IndexUnknown {
		return c, errors.New("the instance key is not known")
	}
	var ok bool
	if c.kind, ok = kindOf(rc.Change.Actions); !ok {
		return c, errors.New("the actions are absent or are not known")
	}
	if c.kind != kindNoOp && (c.kind == kindRead) != (c.parsed.Kind == intent.KindData) {
		return c, errors.New("the action is not possible for this mode")
	}
	var before, imported struct {
		ID      any `json:"id"`
		ARN     any `json:"arn"`
		Unknown any `json:"unknown"`
	}
	// The key must be present, so that a cut plan does not look like a create.
	if len(rc.Change.Before) == 0 || len(rc.Change.After) == 0 {
		return c, errors.New("the value before or after the change is absent")
	}
	if json.Unmarshal(rc.Change.Before, &before) != nil || present(rc.Change.After) && rc.Change.After[0] != '{' {
		return c, errors.New("the value before or after the change is not an object")
	}
	hadBefore, hasAfter := present(rc.Change.Before), present(rc.Change.After)
	switch c.kind {
	case intent.ActionCreate:
		ok = !hadBefore && hasAfter
	case intent.ActionDelete, intent.ActionForget:
		ok = hadBefore && !hasAfter
	case intent.ActionUpdate, intent.ActionReplace, intent.ActionReplaceForget:
		ok = hadBefore && hasAfter
	}
	if !ok {
		return c, errors.New("the values before and after the change do not agree with the actions")
	}
	if present(rc.Change.Importing) && (json.Unmarshal(rc.Change.Importing, &imported) != nil || imported.Unknown != nil) {
		return c, errors.New("the import is not known")
	}
	for _, id := range []any{before.ID, imported.ID} {
		if text, ok := id.(string); ok && text != "" {
			c.ids = append(c.ids, text)
		}
	}
	c.arn, _ = before.ARN.(string)
	return c, nil
}

// stateModule is one module of planned_values or prior_state.
type stateModule struct {
	Resources []struct {
		Address string `json:"address"`
		Mode    string `json:"mode"`
		Deposed string `json:"deposed_key"`
	} `json:"resources"`
	ChildModules []stateModule `json:"child_modules"`
}

type stateValues struct {
	RootModule stateModule `json:"root_module"`
}

// addKeys adds the key of each managed resource in m to keys.
func (m stateModule) addKeys(keys map[objectKey]bool) {
	for _, res := range m.Resources {
		if res.Mode != "data" {
			keys[objectKey{res.Address, res.Deposed}] = true
		}
	}
	for _, child := range m.ChildModules {
		child.addKeys(keys)
	}
}

// objectKey identifies one object. A deposed object has the address of the current object.
type objectKey struct{ address, deposed string }

// stateKeys returns each managed object that planned_values or prior_state holds.
// Terraform gives an entry in resource_changes for each of them, also when nothing changes.
func (p plan) stateKeys() (map[objectKey]bool, error) {
	if !present(p.PlannedValues) {
		return nil, errors.New("planned_values is absent")
	}
	keys := map[objectKey]bool{}
	var planned stateValues
	if json.Unmarshal(p.PlannedValues, &planned) != nil {
		return nil, errors.New("planned_values is not valid")
	}
	planned.RootModule.addKeys(keys)
	if present(p.PriorState) {
		var prior struct {
			Values *stateValues `json:"values"`
		}
		if json.Unmarshal(p.PriorState, &prior) != nil || prior.Values == nil {
			return nil, errors.New("prior_state is not valid")
		}
		prior.Values.RootModule.addKeys(keys)
	}
	return keys, nil
}

// read decodes the plan and adds a finding for each part that it does not understand.
// read returns the changes that it understands.
// The bool is false when nothing in the plan can be read.
func (v *Verdict) read(raw []byte) (plan, []change, bool) {
	var p plan
	// Read the version first, so that a new format gives a clear reason.
	var version struct {
		FormatVersion any `json:"format_version"`
	}
	if json.Unmarshal(raw, &version) == nil && version.FormatVersion != planFormat {
		v.add(RulePlanUnknown, "", fmt.Sprintf("The plan format version is absent or is not %s. Use the output of terraform show -json for a saved plan.", planFormat))
		return p, nil, false
	}
	if err := strictjson.Decode(raw, &p, strictjson.Exact); err != nil {
		v.add(RulePlanUnknown, "", fmt.Sprintf("Swale cannot read the plan: %v.", err))
		return p, nil, false
	}
	switch {
	case p.Errored == nil || p.Complete == nil || p.Applyable == nil:
		v.add(RulePlanUnknown, "", "The plan does not have each of the fields errored, complete, and applyable. Use Terraform 1.8 or later.")
	case *p.Errored:
		v.add(RulePlanIncomplete, "", "Terraform stopped with an error, so the plan is not complete.")
	case !*p.Complete:
		v.add(RulePlanIncomplete, "", "The plan is not complete. A target, an exclusion, or a deferred change can cause this.")
	}
	if n := len(p.DeferredChanges) + len(p.DeferredActionInvocations); n > 0 {
		v.add(RulePlanIncomplete, "", fmt.Sprintf("Terraform deferred %d changes to a later plan.", n))
	}
	seen := map[objectKey]bool{}
	var changes []change
	for i, rc := range p.ResourceChanges {
		c, err := rc.understand()
		key := objectKey{c.address, rc.Deposed}
		if err == nil && seen[key] {
			err = errors.New("the plan has two changes for the same object")
		}
		if err != nil {
			v.add(RulePlanUnknown, c.address, fmt.Sprintf("Swale does not understand resource_changes[%d]: %v.", i, err))
		}
		seen[key] = true
		if err == nil {
			changes = append(changes, c)
		}
	}
	for name, oc := range p.OutputChanges {
		c := change{address: "output." + name}
		var err error
		var ok bool
		if c.parsed, err = intent.ParseAddress(c.address); err != nil || c.parsed.Kind != intent.KindOutput {
			v.add(RulePlanUnknown, "", "Swale does not understand the name of an output in output_changes.")
			continue
		}
		c.kind, ok = kindOf(oc.Actions)
		if !ok || !slices.Contains([]intent.Action{kindNoOp, intent.ActionCreate, intent.ActionUpdate, intent.ActionDelete}, c.kind) {
			v.add(RulePlanUnknown, c.address, "The actions of this output are absent or are not known.")
			continue
		}
		changes = append(changes, c)
	}
	// A plan that is not complete fails already, and Terraform gives no entry for a resource outside the target.
	if p.Complete == nil || *p.Complete {
		v.compareState(p, seen)
	}
	return p, changes, true
}

// compareState adds a finding when the state holds an object that resource_changes does not hold.
func (v *Verdict) compareState(p plan, seen map[objectKey]bool) {
	keys, err := p.stateKeys()
	if err != nil {
		v.add(RulePlanUnknown, "", fmt.Sprintf("Swale cannot compare the changes with the state: %v.", err))
		return
	}
	if len(keys) > 0 && len(p.ResourceChanges) == 0 {
		v.add(RulePlanUnknown, "", "The plan has resources but no resource_changes. A refresh-only plan has this form, and Swale cannot check it.")
		return
	}
	for key := range keys {
		if seen[key] {
			continue
		}
		// A text that is not an address can hold a different value, so do not show it.
		if _, err := intent.ParseAddress(key.address); err != nil {
			key.address = ""
		}
		v.add(RulePlanUnknown, key.address, "The plan holds this resource but no entry for it in resource_changes, so the plan is cut or edited.")
	}
}
