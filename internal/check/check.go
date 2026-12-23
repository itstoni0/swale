// Package check tells if one Terraform plan is safe to apply.
//
// The package reads the JSON of a saved plan, the intent file, an optional request, and an optional inventory.
// The package does not run Terraform and does not call a cloud.
//
// The check fails closed.
// A part of the plan that the package does not understand gives a finding, and one finding makes the result fail.
//
// A verdict holds addresses and reasons.
// A verdict holds no attribute value from the plan and no native ID from the inventory.
package check

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/inventory"
)

// These are the two results of a check.
const (
	Pass = "pass"
	Fail = "fail"
)

// These are the rule IDs of the findings.
const (
	RulePlanUnknown    = "SWL-CHK-001" // Swale does not understand a part of the plan.
	RulePlanIncomplete = "SWL-CHK-002" // The plan has an error, is not complete, or has a deferred change.
	RulePlanHash       = "SWL-CHK-003" // The plan is not the expected plan.
	RuleProtected      = "SWL-CHK-004" // The plan deletes, replaces, forgets, or moves away a protected address.
	RuleDestroy        = "SWL-CHK-005" // The request does not name a delete, a replacement, or a forget.
	RuleRequest        = "SWL-CHK-006" // The request does not name a different change.
	RuleDrift          = "SWL-CHK-007" // Terraform reports drift.
	RuleRemoved        = "SWL-CHK-008" // The inventory records the resource as removed.
	RuleInventoryAge   = "SWL-CHK-009" // The inventory is too old or has no complete scan.
	RuleInvocation     = "SWL-CHK-010" // The plan runs a provider action.
)

// Input is the input of one check.
type Input struct {
	// Plan is the output of terraform show -json for one saved plan, with no changed byte.
	Plan   []byte
	Intent intent.Intent
	// Request is nil when there is no request.
	Request *intent.Request
	// Expect is the hash that the plan must have. It is empty when each hash is accepted.
	Expect string
	// Inventory is nil when the check does not use an inventory.
	Inventory *Inventory
}

// Inventory is what a check needs from the inventory store.
type Inventory struct {
	// Removed holds the latest document of each resource that the store records as removed.
	Removed []inventory.Record
	// LastScan is the time of the last complete scan. It is zero when there is no such scan.
	LastScan time.Time
	// MaxAge is the maximum age of LastScan at the time Now.
	MaxAge time.Duration
	Now    time.Time
}

// Verdict is the result of one check.
// The verdict is for the one plan that has the hash PlanSHA256.
type Verdict struct {
	Result string `json:"result"`
	// PlanSHA256 is the hash of the bytes of the plan JSON, in lowercase hex.
	PlanSHA256 string `json:"plan_sha256"`
	// LastScan is null when the check used no inventory or when there is no complete scan.
	LastScan *time.Time `json:"last_scan"`
	Findings []Finding  `json:"findings"`
	// ProtectedNotInPlan holds each protected address that covers nothing in the plan.
	// It shows an address with an error. It does not change the result.
	ProtectedNotInPlan []string `json:"protected_not_in_plan"`
}

// Finding is one problem.
// Address is empty when the problem is not about one address.
type Finding struct {
	RuleID  string `json:"rule_id"`
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

// Hash returns the hash of one plan JSON.
// The hash covers each byte of the file.
// Terraform writes the same bytes each time for one saved plan, so the hash needs no canonical form.
func Hash(plan []byte) string {
	sum := sha256.Sum256(plan)
	return hex.EncodeToString(sum[:])
}

// Run checks one plan.
// The verdict for the same input is the same, byte for byte.
func Run(in Input) Verdict {
	v := Verdict{Result: Pass, PlanSHA256: Hash(in.Plan), Findings: []Finding{}, ProtectedNotInPlan: []string{}}
	if in.Expect != "" && in.Expect != v.PlanSHA256 {
		v.add(RulePlanHash, "", "The plan is not the plan that has the expected hash.")
	}
	if in.Inventory != nil {
		v.checkAge(*in.Inventory)
	}
	if p, changes, ok := v.read(in.Plan); ok {
		v.checkDrift(p.ResourceDrift)
		v.checkInvocations(p.ActionInvocations)
		v.checkChanges(changes, in)
	}
	slices.SortFunc(v.Findings, func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.Address, b.Address), strings.Compare(a.RuleID, b.RuleID), strings.Compare(a.Reason, b.Reason))
	})
	return v
}

// add adds one finding. A verdict with a finding is a fail.
func (v *Verdict) add(rule, address, reason string) {
	v.Result = Fail
	v.Findings = append(v.Findings, Finding{RuleID: rule, Address: address, Reason: reason})
}

func (v *Verdict) checkAge(inv Inventory) {
	if inv.LastScan.IsZero() {
		v.add(RuleInventoryAge, "", "The scan log has no complete scan, so the age of the inventory is not known. Run swale discover.")
		return
	}
	last := inv.LastScan.UTC()
	v.LastScan = &last
	switch age := inv.Now.Sub(last); {
	case age < 0:
		v.add(RuleInventoryAge, "", "The time of the last scan is in the future, so the age of the inventory is not known.")
	case age > inv.MaxAge:
		v.add(RuleInventoryAge, "", fmt.Sprintf("The last complete scan is older than %s. Run swale discover.", inv.MaxAge))
	}
}

func (v *Verdict) checkDrift(drift []resourceChange) {
	for i, rc := range drift {
		c, err := rc.understand()
		if err != nil {
			v.add(RulePlanUnknown, c.address, fmt.Sprintf("Swale does not understand resource_drift[%d]: %v.", i, err))
		}
		v.add(RuleDrift, c.address, "Terraform reports that this resource changed outside Terraform. Bring the change into the code or undo it, and make a new plan.")
	}
}

func (v *Verdict) checkInvocations(invocations []json.RawMessage) {
	for _, raw := range invocations {
		var inv struct {
			Address string `json:"address"`
		}
		// The finding does not depend on the address, so an error only leaves the address empty.
		_ = json.Unmarshal(raw, &inv)
		if a, err := intent.ParseAddress(inv.Address); err != nil || a.Kind != intent.KindAction {
			inv.Address = ""
		}
		v.add(RuleInvocation, inv.Address, "The plan runs a provider action. A plan does not show the effect of an action, so Swale cannot check it.")
	}
}

func (v *Verdict) checkChanges(changes []change, in Input) {
	protected := make([]intent.Address, len(in.Intent.Protected))
	found := make([]bool, len(protected))
	for i, p := range in.Intent.Protected {
		var err error
		// Decode checked the address. Check it again, because a lost protection is not safe.
		if protected[i], err = intent.ParseAddress(p.Address); err != nil {
			v.add(RuleProtected, "", fmt.Sprintf("protected[%d] in the intent file is not a Terraform address.", i))
		}
	}
	for _, c := range changes {
		// before is the protection of the address that the object had before this plan.
		before, after := -1, -1
		for i, p := range protected {
			if p.Covers(c.parsed) {
				after, found[i] = i, true
			}
			if p.Covers(c.previous) {
				before, found[i] = i, true
			}
		}
		v.checkChange(c, in, max(before, after), before >= 0 && after < 0)
		if in.Inventory != nil && c.removedIn(in.Inventory.Removed) {
			v.add(RuleRemoved, c.address, "The inventory records this resource as removed. Run swale discover and make a new plan.")
		}
	}
	for i, ok := range found {
		if !ok {
			v.ProtectedNotInPlan = append(v.ProtectedNotInPlan, in.Intent.Protected[i].Address)
		}
	}
}

// checkChange applies the rules for a protected address and for a request to one change.
// protection is the index of the protection of c, or -1.
// movedAway is true when the new address of a protected object has no protection.
func (v *Verdict) checkChange(c change, in Input, protection int, movedAway bool) {
	destroys := false
	effect := string(c.kind) + "s"
	switch c.kind {
	case kindNoOp, kindRead, intent.ActionCreate, intent.ActionUpdate:
	case intent.ActionReplaceForget:
		effect = "replaces and forgets"
		destroys = true
	default:
		// Each other kind takes away an object or the control of an object.
		destroys = true
	}
	object := "this address"
	if c.deposed {
		object = "a deposed object of this address"
	}
	switch {
	case protection >= 0 && destroys:
		v.add(RuleProtected, c.address, fmt.Sprintf("The plan %s %s, and the address is protected: %s", effect, object, in.Intent.Protected[protection].Reason))
		return
	case movedAway:
		v.add(RuleProtected, c.address, fmt.Sprintf("The plan moves a protected resource from %s to an address without protection: %s", in.Intent.Protected[protection].Address, in.Intent.Protected[protection].Reason))
	}
	if c.kind == kindNoOp || c.kind == kindRead || in.Request.Names(c.address, c.kind) {
		return
	}
	if destroys {
		v.add(RuleDestroy, c.address, fmt.Sprintf("The plan %s %s, and no request names this address with the action %s.", effect, object, c.kind))
		return
	}
	if in.Request != nil {
		v.add(RuleRequest, c.address, fmt.Sprintf("The plan %s %s, and the request does not name this address with the action %s.", effect, object, c.kind))
	}
}

// removedIn reports whether the object of c is one of the removed resources.
// An ARN identifies an object on its own. A native ID can be the same for two types, so the type must agree.
func (c change) removedIn(removed []inventory.Record) bool {
	return slices.ContainsFunc(removed, func(rec inventory.Record) bool {
		res := rec.Resource
		if res.ARN != "" && (c.arn == res.ARN || slices.Contains(c.ids, res.ARN)) {
			return true
		}
		return baseType(c.typ) == res.Type && slices.Contains(c.ids, res.ID)
	})
}

// baseType returns the inventory type of a Terraform type that is a second name for the same object.
// Examples are aws_default_vpc and aws_alb.
func baseType(typ string) string {
	if rest, ok := strings.CutPrefix(typ, "aws_default_"); ok {
		return "aws_" + rest
	}
	if rest, ok := strings.CutPrefix(typ, "aws_alb"); ok {
		return "aws_lb" + rest
	}
	return typ
}
