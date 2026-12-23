package check

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/inventory"
)

// secret is an invented sensitive value. No verdict can hold it.
const secret = "example-sensitive-value"

// object is an invented attribute object with a native ID, an ARN, and a sensitive value.
const object = `{"id":"native-1","arn":"arn:aws:demo:::native-1","password":"` + secret + `"}`

// entry returns one resource change.
// before and after follow from the actions, as in a plan from Terraform.
func entry(address string, actions string, extra ...string) string {
	before, after := object, object
	switch actions {
	case "create", "read":
		before = "null"
	case "delete", "forget":
		after = "null"
	}
	a, err := intent.ParseAddress(address)
	if err != nil {
		panic(err)
	}
	mode := "managed"
	if a.Kind == intent.KindData {
		mode = "data"
	}
	list, _ := json.Marshal(strings.Split(actions, ","))
	text, _ := json.Marshal(address)
	return fmt.Sprintf(`{"address":%s,"mode":%q,"type":%q,"name":"n","provider_name":"p"%s,"change":{"actions":%s,"before":%s,"after":%s,"after_unknown":{},"before_sensitive":{"password":true},"after_sensitive":{"password":true}}}`,
		text, mode, a.Type, strings.Join(extra, ""), list, before, after)
}

// planOf returns a plan with the resource changes.
func planOf(changes ...string) string {
	return document(`"resource_changes":[` + strings.Join(changes, ",") + `]`)
}

// document returns a complete plan with more top-level fields.
func document(fields ...string) string {
	all := append([]string{
		`"format_version":"1.2"`, `"terraform_version":"1.13.5"`, `"planned_values":{"root_module":{}}`,
		`"variables":{"password":{"value":"` + secret + `"}}`, `"configuration":{}`,
		`"applyable":true`, `"complete":true`, `"errored":false`,
	}, fields...)
	return "{" + strings.Join(all, ",") + "}"
}

func intentOf(protected ...string) intent.Intent {
	in := intent.Intent{Purpose: "demo"}
	for _, address := range protected {
		in.Protected = append(in.Protected, intent.Protected{Address: address, Reason: "It holds data."})
	}
	return in
}

// requestOf returns a request. Each item has the form "action address".
func requestOf(items ...string) *intent.Request {
	req := &intent.Request{Changes: []intent.Change{}}
	for _, item := range items {
		action, address, _ := strings.Cut(item, " ")
		req.Changes = append(req.Changes, intent.Change{Address: address, Action: intent.Action(action)})
	}
	return req
}

// brief returns "rule address" for each finding.
func brief(v Verdict) []string {
	out := []string{}
	for _, f := range v.Findings {
		out = append(out, strings.TrimSpace(strings.TrimPrefix(f.RuleID, "SWL-CHK-")+" "+f.Address))
	}
	return out
}

// runCheck runs one check and makes sure that the verdict is stable, agrees with its findings, and holds no value.
func runCheck(t *testing.T, in Input) Verdict {
	t.Helper()
	v := Run(in)
	if again := Run(in); !reflect.DeepEqual(v, again) {
		t.Fatalf("the verdict changed: %+v %+v", v, again)
	}
	if (v.Result == Pass) != (len(v.Findings) == 0) || v.Result != Pass && v.Result != Fail {
		t.Fatalf("result %q with %d findings", v.Result, len(v.Findings))
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{secret, "native-1"} {
		if strings.Contains(string(raw), value) {
			t.Fatalf("the verdict holds the value %s: %s", value, raw)
		}
	}
	for _, f := range v.Findings {
		if f.Reason == "" {
			t.Fatalf("a finding has no reason: %+v", f)
		}
	}
	return v
}

func want(t *testing.T, v Verdict, findings ...string) {
	t.Helper()
	if got := brief(v); strings.Join(got, "|") != strings.Join(findings, "|") {
		t.Errorf("findings = %q, want %q\n%+v", got, findings, v.Findings)
	}
}

func TestActions(t *testing.T) {
	const db = "aws_db_instance.main"
	for _, tc := range []struct {
		actions string
		action  string
		// none, protected, and request are the rules that a check gives with no request,
		// with a protection, and with an empty request.
		none, protected, request string
	}{
		{"no-op", "", "", "", ""},
		{"create", "create", "", "", "006"},
		{"update", "update", "", "", "006"},
		{"delete", "delete", "005", "004", "005"},
		{"delete,create", "replace", "005", "004", "005"},
		{"create,delete", "replace", "005", "004", "005"},
		{"forget", "forget", "005", "004", "005"},
		{"create,forget", "replace-forget", "005", "004", "005"},
		{"forget,create", "replace-forget", "005", "004", "005"},
	} {
		t.Run(tc.actions, func(t *testing.T) {
			finding := func(rule string) []string {
				if rule == "" {
					return nil
				}
				return []string{rule + " " + db}
			}
			plan := []byte(planOf(entry(db, tc.actions)))
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf()}), finding(tc.none)...)
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf(db)}), finding(tc.protected)...)
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf(), Request: requestOf()}), finding(tc.request)...)
			if tc.action == "" {
				return
			}
			named := requestOf(tc.action + " " + db)
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf(), Request: named}))
			// A request does not open a protected address.
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf(db), Request: named}), finding(tc.protected)...)
			// A request for each other action does not permit this action.
			others := requestOf()
			for _, action := range []string{"create", "update", "delete", "replace", "forget", "replace-forget"} {
				if action != tc.action {
					others.Changes = append(others.Changes, requestOf(action+" "+db).Changes...)
				}
			}
			want(t, runCheck(t, Input{Plan: plan, Intent: intentOf(), Request: others}), finding(tc.request)...)
		})
	}
}

func TestChanges(t *testing.T) {
	imported := func(address, actions string) string {
		return strings.Replace(entry(address, actions), `"actions"`, `"importing":{"id":"native-1"},"actions"`, 1)
	}
	previous := func(address string) string { return `,"previous_address":` + fmt.Sprintf("%q", address) }
	for _, tc := range []struct {
		name string
		plan string
		in   Input
		want []string
	}{
		{"no change", planOf(entry("a_b.c", "no-op")), Input{Request: requestOf()}, nil},
		{"empty configuration", document(), Input{Request: requestOf()}, nil},
		{"read", planOf(entry("data.a_b.c", "read")), Input{Request: requestOf(), Intent: intentOf("data.a_b.c")}, nil},
		{"import", planOf(imported("a_b.c", "no-op")), Input{Request: requestOf(), Intent: intentOf("a_b.c")}, nil},
		{"import and update", planOf(imported("a_b.c", "update")), Input{Request: requestOf()}, []string{"006 a_b.c"}},
		{"import and replace", planOf(imported("a_b.c", "delete,create")), Input{}, []string{"005 a_b.c"}},
		{"named and not named", planOf(entry("a_b.c", "create"), entry("a_b.d", "create")), Input{Request: requestOf("create a_b.c")}, []string{"006 a_b.d"}},
		{"request for the resource and not the instance", planOf(entry("a_b.c[0]", "delete")), Input{Request: requestOf("delete a_b.c")}, []string{"005 a_b.c[0]"}},
		{"request for a different instance", planOf(entry(`a_b.c["x"]`, "delete")), Input{Request: requestOf(`delete a_b.c["y"]`)}, []string{`005 a_b.c["x"]`}},
		{"request for a different module instance", planOf(entry("module.m[1].a_b.c", "delete")), Input{Request: requestOf("delete module.m[0].a_b.c", "delete a_b.c")}, []string{"005 module.m[1].a_b.c"}},
		{"request without a change in the plan", planOf(entry("a_b.c", "no-op")), Input{Request: requestOf("delete a_b.c")}, nil},
		{"instance of a protected resource", planOf(entry(`a_b.c["k.[0]"]`, "delete")), Input{Intent: intentOf("a_b.c")}, []string{`004 a_b.c["k.[0]"]`}},
		{"resource in a protected module", planOf(entry(`module.m["x"].module.n.a_b.c[0]`, "delete,create")), Input{Intent: intentOf("module.m")}, []string{`004 module.m["x"].module.n.a_b.c[0]`}},
		{"protected address in a module", planOf(entry("module.m.a_b.c", "forget"), entry("a_b.c", "update")), Input{Intent: intentOf("module.m.a_b.c")}, []string{"004 module.m.a_b.c"}},
		{"move", planOf(entry("a_b.new", "no-op", previous("a_b.old"))), Input{Request: requestOf()}, nil},
		{"move away from protection", planOf(entry("a_b.new", "no-op", previous("a_b.old"))), Input{Intent: intentOf("a_b.old")}, []string{"004 a_b.new"}},
		{"move and update away from protection", planOf(entry("a_b.new", "update", previous("a_b.old"))), Input{Intent: intentOf("a_b.old"), Request: requestOf()}, []string{"004 a_b.new", "006 a_b.new"}},
		{"move with the protection", planOf(entry("a_b.new", "no-op", previous("a_b.old"))), Input{Intent: intentOf("a_b.old", "a_b.new")}, nil},
		{"move and replace", planOf(entry("a_b.new", "create,delete", previous("a_b.old"))), Input{Intent: intentOf("a_b.old"), Request: requestOf("replace a_b.new")}, []string{"004 a_b.new"}},
		{"deposed object", planOf(entry("a_b.c", "no-op"), entry("a_b.c", "delete", `,"deposed":"0a1b"`)), Input{}, []string{"005 a_b.c"}},
		{"deposed object of a protected address", planOf(entry("a_b.c", "no-op"), entry("a_b.c", "delete", `,"deposed":"0a1b"`)), Input{Intent: intentOf("a_b.c"), Request: requestOf("delete a_b.c")}, []string{"004 a_b.c"}},
		{"outputs", document(`"output_changes":{"a":{"actions":["create"]},"b":{"actions":["update"]},"c":{"actions":["no-op"]},"d":{"actions":["delete"],"before":"` + secret + `"}}`), Input{}, []string{"005 output.d"}},
		{"outputs with a request", document(`"output_changes":{"a":{"actions":["create"]},"b":{"actions":["update"]},"d":{"actions":["delete"]}}`), Input{Request: requestOf("update output.b", "delete output.d")}, []string{"006 output.a"}},
		{"protected output", document(`"output_changes":{"d":{"actions":["delete"]}}`), Input{Intent: intentOf("output.d"), Request: requestOf("delete output.d")}, []string{"004 output.d"}},
		{"drift", document(`"resource_drift":[`+entry("a_b.c", "update")+`,`+entry("module.m.a_b.d", "delete")+`]`, `"relevant_attributes":[{"resource":"a_b.c","attribute":["id"]}]`), Input{Request: requestOf("update a_b.c", "delete module.m.a_b.d")}, []string{"007 a_b.c", "007 module.m.a_b.d"}},
		{"unknown drift", document(`"resource_drift":[{"address":"` + secret + `"}]`), Input{}, []string{"001", "007"}},
		{"provider actions", document(`"action_invocations":[{"address":"action.a_b.c"},{"address":"` + secret + `"},7]`), Input{Request: requestOf()}, []string{"010", "010", "010 action.a_b.c"}},
		{"bad protection", planOf(entry("a_b.c", "no-op")), Input{Intent: intentOf("a_b.*")}, []string{"004"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.in.Plan = []byte(tc.plan)
			want(t, runCheck(t, tc.in), tc.want...)
		})
	}
}

// TestUnknownPlanFails proves that a plan with a part that is not known never passes.
func TestUnknownPlanFails(t *testing.T) {
	good := planOf(entry("a_b.c", "no-op"))
	want(t, runCheck(t, Input{Plan: []byte(good)}))
	edit := func(old, new string) string {
		t.Helper()
		out := strings.Replace(good, old, new, 1)
		if out == good {
			t.Fatalf("no text %s in the plan", old)
		}
		return out
	}
	resource := func(address, more string) string {
		return `{"root_module":{"child_modules":[{"resources":[{"address":"` + address + `","mode":"managed"` + more + `}]}],"resources":[{"address":"data.a_b.c","mode":"data"}]}}`
	}
	for _, tc := range []struct{ name, plan, rule, reason string }{
		{"empty file", "", "001", "the JSON is empty"},
		{"not JSON", secret, "001", "not valid at byte"},
		{"a list", "[]", "001", "wrong type"},
		{"null", "null", "001", "format version"},
		{"state JSON", `{"format_version":"1.0","values":{}}`, "001", "format version"},
		{"no version", edit(`"format_version":"1.2",`, ""), "001", "format version"},
		{"new minor version", edit(`"1.2"`, `"1.3"`), "001", "format version"},
		{"version is a number", edit(`"1.2"`, `1.2`), "001", "format version"},
		{"new top-level field", document(`"import_changes":[]`), "001", `unknown field "import_changes"`},
		{"new change field", edit(`"after_unknown"`, `"after_replaced"`), "001", `unknown field "after_replaced"`},
		{"two lists of changes", document(`"resource_changes":[]`, `"resource_changes":[]`), "001", "same key two times"},
		{"second value", good + good, "001", "not valid at byte"},
		{"wrong type", document(`"resource_changes":"` + secret + `"`), "001", "wrong type"},
		{"no errored", edit(`,"errored":false`, ""), "001", "errored, complete, and applyable"},
		{"no complete", edit(`"complete":true,`, ""), "001", "errored, complete, and applyable"},
		{"null applyable", edit(`"applyable":true`, `"applyable":null`), "001", "errored, complete, and applyable"},
		{"errored", edit(`"errored":false`, `"errored":true`), "002", "stopped with an error"},
		{"not complete", edit(`"complete":true`, `"complete":false`), "002", "not complete"},
		{"deferred change", document(`"deferred_changes":[{"reason":"unknown"}]`), "002", "deferred 1 changes"},
		{"deferred action", document(`"deferred_action_invocations":[{}]`), "002", "deferred 1 changes"},
		{"unknown action", edit(`["no-op"]`, `["evict"]`), "001 a_b.c", "actions are absent or are not known"},
		{"unknown pair", edit(`["no-op"]`, `["delete","update"]`), "001 a_b.c", "actions are absent or are not known"},
		{"joined action", edit(`["no-op"]`, `["delete,create"]`), "001 a_b.c", "actions are absent or are not known"},
		{"no action", edit(`["no-op"]`, `[]`), "001 a_b.c", "actions are absent or are not known"},
		{"no change", document(`"resource_changes":[{"address":"a_b.c","mode":"managed","type":"a_b"}]`), "001 a_b.c", "actions are absent or are not known"},
		{"no address", edit(`"address":"a_b.c",`, ""), "001", "address is absent"},
		{"module address", edit(`"address":"a_b.c"`, `"address":"module.c"`), "001", "address is absent or is not a resource"},
		{"value as address", edit(`"address":"a_b.c"`, `"address":"`+secret+`"`), "001", "address is absent or is not a resource"},
		{"bad previous address", edit(`"mode"`, `"previous_address":"`+secret+`","mode"`), "001 a_b.c", "previous address"},
		{"no mode", edit(`"mode":"managed",`, ""), "001 a_b.c", "mode or the type"},
		{"unknown mode", edit(`"managed"`, `"list"`), "001 a_b.c", "mode or the type"},
		{"wrong type of resource", edit(`"type":"a_b"`, `"type":"a_c"`), "001 a_b.c", "mode or the type"},
		{"unknown instance", edit(`"mode"`, `"index_unknown":true,"mode"`), "001 a_b.c", "instance key"},
		{"read of a resource", edit(`"no-op"`, `"read"`), "001 a_b.c", "not possible for this mode"},
		{"update of data", planOf(entry("data.a_b.c", "update")), "001 data.a_b.c", "not possible for this mode"},
		{"no before", edit(`"before":`+object+`,`, ""), "001 a_b.c", "is absent"},
		{"no after", edit(`"after":`+object+`,`, ""), "001 a_b.c", "is absent"},
		{"before is a text", edit(`"before":`+object, `"before":"`+secret+`"`), "001 a_b.c", "not an object"},
		{"after is a text", edit(`"after":`+object, `"after":"`+secret+`"`), "001 a_b.c", "not an object"},
		{"create of a present object", edit(`"no-op"`, `"create"`), "001 a_b.c", "do not agree"},
		{"delete with a result", edit(`"no-op"`, `"delete"`), "001 a_b.c", "do not agree"},
		{"update of nothing", planOf(strings.Replace(entry("a_b.c", "create"), `"create"`, `"update"`, 1)), "001 a_b.c", "do not agree"},
		{"unknown import", edit(`"actions"`, `"importing":{"unknown":true},"actions"`), "001 a_b.c", "import is not known"},
		{"import is a text", edit(`"actions"`, `"importing":"x","actions"`), "001 a_b.c", "import is not known"},
		{"same address two times", planOf(entry("a_b.c", "no-op"), entry("a_b.c", "no-op")), "001 a_b.c", "two changes for the same object"},
		{"unknown output action", document(`"output_changes":{"a":{"actions":["delete","create"]}}`), "001 output.a", "actions of this output"},
		{"no output action", document(`"output_changes":{"a":{}}`), "001 output.a", "actions of this output"},
		{"bad output name", document(`"output_changes":{"a b":{"actions":["no-op"]}}`), "001", "name of an output"},
		{"no planned values", edit(`"planned_values":{"root_module":{}},`, ""), "001", "planned_values is absent"},
		{"bad planned values", edit(`{"root_module":{}}`, `7`), "001", "planned_values is not valid"},
		{"bad prior state", edit(`"configuration"`, `"prior_state":{},"configuration"`), "001", "prior_state is not valid"},
		{"no resource changes", document(`"prior_state":{"values":` + resource("a_b.c", "") + `}`), "001", "refresh-only"},
		{"resource is cut from the changes", edit(`"configuration"`, `"prior_state":{"values":`+resource("module.m.a_b.d", "")+`},"configuration"`), "001 module.m.a_b.d", "cut or edited"},
		{"create is cut from the changes", edit(`{"root_module":{}}`, resource("module.m.a_b.d", "")), "001 module.m.a_b.d", "cut or edited"},
		{"deposed object is cut from the changes", edit(`"configuration"`, `"prior_state":{"values":`+resource("a_b.c", `,"deposed_key":"0a"`)+`},"configuration"`), "001 a_b.c", "cut or edited"},
		{"value as state address", edit(`{"root_module":{}}`, resource(secret, "")), "001", "cut or edited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := runCheck(t, Input{Plan: []byte(tc.plan), Intent: intentOf()})
			want(t, v, tc.rule)
			if len(v.Findings) > 0 && !strings.Contains(v.Findings[0].Reason, tc.reason) {
				t.Errorf("reason = %q, want %q", v.Findings[0].Reason, tc.reason)
			}
		})
	}
}

func TestExpect(t *testing.T) {
	plan := []byte(planOf(entry("a_b.c", "no-op")))
	v := runCheck(t, Input{Plan: plan, Expect: Hash(plan)})
	want(t, v)
	if v.PlanSHA256 != Hash(plan) || len(v.PlanSHA256) != 64 {
		t.Fatalf("hash = %s", v.PlanSHA256)
	}
	want(t, runCheck(t, Input{Plan: append(plan, '\n'), Expect: Hash(plan)}), "003")
	// A plan that cannot be read has a hash too.
	want(t, runCheck(t, Input{Plan: []byte("x"), Expect: Hash(plan)}), "001", "003")
}

func TestInventory(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	plan := []byte(planOf(entry("a_b.c", "no-op")))
	for _, tc := range []struct {
		name string
		last time.Time
		want []string
	}{
		{"fresh", now.Add(-day), nil},
		{"old", now.Add(-day - 1), []string{"009"}},
		{"no scan", time.Time{}, []string{"009"}},
		{"future", now.Add(1), []string{"009"}},
	} {
		v := runCheck(t, Input{Plan: plan, Inventory: &Inventory{LastScan: tc.last, MaxAge: day, Now: now}})
		want(t, v, tc.want...)
		if tc.last.IsZero() != (v.LastScan == nil) || v.LastScan != nil && !v.LastScan.Equal(tc.last) {
			t.Errorf("%s: last scan = %v", tc.name, v.LastScan)
		}
	}
	if v := runCheck(t, Input{Plan: plan}); v.LastScan != nil {
		t.Errorf("last scan without an inventory = %v", v.LastScan)
	}
	for _, tc := range []struct {
		name    string
		change  string
		removed inventory.Resource
		want    bool
	}{
		{"same ID", entry("aws_vpc.a", "update"), inventory.Resource{Type: "aws_vpc", ID: "native-1"}, true},
		{"same ID and no change", entry("aws_vpc.a", "no-op"), inventory.Resource{Type: "aws_vpc", ID: "native-1"}, true},
		{"import", strings.Replace(entry("aws_vpc.a", "create"), `"actions"`, `"importing":{"id":"native-1"},"actions"`, 1), inventory.Resource{Type: "aws_vpc", ID: "native-1"}, true},
		{"second type name", entry("aws_default_vpc.a", "no-op"), inventory.Resource{Type: "aws_vpc", ID: "native-1"}, true},
		{"second name of a load balancer", entry("aws_alb_listener.a", "no-op"), inventory.Resource{Type: "aws_lb_listener", ID: "native-1"}, true},
		{"same ARN", entry("aws_ecs_service.a", "no-op"), inventory.Resource{Type: "aws_x", ID: "b", ARN: "arn:aws:demo:::native-1"}, true},
		{"ID is the ARN", entry("aws_lb.a", "no-op"), inventory.Resource{Type: "aws_x", ID: "b", ARN: "native-1"}, true},
		{"same name of a different type", entry("aws_iam_role.a", "no-op"), inventory.Resource{Type: "aws_s3_bucket", ID: "native-1"}, false},
		{"different ID", entry("aws_vpc.a", "no-op"), inventory.Resource{Type: "aws_vpc", ID: "native-2"}, false},
		{"create", entry("aws_vpc.a", "create"), inventory.Resource{Type: "aws_vpc", ID: "native-1"}, false},
	} {
		v := runCheck(t, Input{Plan: []byte(planOf(tc.change)), Inventory: &Inventory{
			Removed: []inventory.Record{{Resource: tc.removed, Removed: true}}, LastScan: now, MaxAge: day, Now: now,
		}})
		if got := len(v.Findings) == 1 && v.Findings[0].RuleID == RuleRemoved; got != tc.want || !tc.want && v.Result != Pass {
			t.Errorf("%s: findings = %+v", tc.name, v.Findings)
		}
	}
}

func TestProtectedNotInPlan(t *testing.T) {
	plan := planOf(entry("a_b.new", "no-op", `,"previous_address":"a_b.old"`), entry("module.m.a_b.c", "no-op"))
	v := runCheck(t, Input{Plan: []byte(plan), Intent: intentOf("a_b.new", "a_b.old", "module.m", "a_b.typo")})
	want(t, v)
	if !reflect.DeepEqual(v.ProtectedNotInPlan, []string{"a_b.typo"}) {
		t.Fatalf("protected_not_in_plan = %v", v.ProtectedNotInPlan)
	}
}

// TestTerraformPlans checks plans that Terraform 1.14.3 and 1.17.3 wrote for resources that need no cloud.
func TestTerraformPlans(t *testing.T) {
	protected := intentOf("terraform_data.old", "module.x", "terraform_data.old_replace")
	for _, tc := range []struct {
		file string
		in   Input
		want []string
	}{
		{"moves.json", Input{}, []string{"005 module.y.terraform_data.in", "005 random_string.imprep", "005 terraform_data.forget", "005 terraform_data.gone", "005 terraform_data.new_replace"}},
		{"moves.json", Input{Intent: protected}, []string{"004 module.y.terraform_data.in", "005 random_string.imprep", "005 terraform_data.forget", "005 terraform_data.gone", "004 terraform_data.new", "004 terraform_data.new_replace"}},
		{"moves.json", Input{Request: requestOf("delete module.y.terraform_data.in", "create module.y[0].terraform_data.in", "create output.o", "replace random_string.imprep",
			"forget terraform_data.forget", "delete terraform_data.gone", "update terraform_data.impupd", "replace terraform_data.new_replace")}, nil},
		{"invocation.json", Input{}, []string{"010 action.local_command.hello"}},
		{"drift.json", Input{}, []string{"007 local_file.f"}},
	} {
		raw, err := os.ReadFile(filepath.Join("testdata", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		tc.in.Plan = raw
		want(t, runCheck(t, tc.in), tc.want...)
	}
}
