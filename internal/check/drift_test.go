package check

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// driftPlan returns a plan with no change and one drift entry.
// config is the expressions of the resource a_b.c in the root module.
func driftPlan(before, after, config string) string {
	return driftAt("a_b.c", before, after, `{"root_module":{"resources":[{"address":"a_b.c","expressions":`+config+`}]}}`)
}

func driftAt(address, before, after, configuration string) string {
	drift := entry(address, "update")
	drift = strings.Replace(drift, `"before":`+object, `"before":`+before, 1)
	drift = strings.Replace(drift, `"after":`+object, `"after":`+after, 1)
	plan := document(`"resource_changes":[`+entry(address, "no-op")+`]`, `"resource_drift":[`+drift+`]`)
	plan = strings.Replace(plan, `"applyable":true`, `"applyable":false`, 1)
	return strings.Replace(plan, `"configuration":{}`, `"configuration":`+configuration, 1)
}

func TestDrift(t *testing.T) {
	const set = `{"references":["var.x"]}`
	for _, tc := range []struct {
		name, before, after, config string
		// want is "fail", or the names in the list that does not block.
		want string
	}{
		// Rule 1: null and empty are the same.
		{"null to empty list", `{"a":null,"b":null}`, `{"a":[],"b":[]}`, `{"a":` + set + `}`, ""},
		{"null to empty text and map", `{"a":null,"b":{}}`, `{"a":"","b":null}`, `{}`, ""},
		{"absent to null", `{}`, `{"a":null}`, `{}`, ""},
		{"nested null to empty", `{"restrictions":[{"k":"v","x":null,"y":[{"z":null}]}]}`, `{"restrictions":[{"k":"v","x":[],"y":[{"z":""}]}]}`, `{"restrictions":[{"x":` + set + `}]}`, ""},
		{"no difference", `{"n":1,"b":true,"l":["x"]}`, `{"n":1,"b":true,"l":["x"]}`, `{"n":` + set + `}`, ""},
		// Null against empty must not hide a real change.
		{"emptied members", `{"members":["` + secret + `"]}`, `{"members":[]}`, `{"members":{"constant_value":["x"]}}`, "fail"},
		{"members to null", `{"members":["x"]}`, `{"members":null}`, `{"members":` + set + `}`, "fail"},
		{"filled members", `{"members":[]}`, `{"members":["x"]}`, `{"members":` + set + `}`, "fail"},
		{"emptied nested members", `{"rule":[{"members":["x"]}]}`, `{"rule":[{"members":[]}]}`, `{"rule":[{"members":` + set + `}]}`, "fail"},
		{"emptied rules", `{"rule":[{"p":1}]}`, `{"rule":[]}`, `{"rule":[{"p":` + set + `}]}`, "fail"},
		{"empty block is gone", `{"rule":[{"p":null}]}`, `{"rule":[]}`, `{"rule":[{}]}`, "fail"},
		{"false is not empty", `{"on":null}`, `{"on":false}`, `{"on":` + set + `}`, "fail"},
		{"zero is not empty", `{"n":0}`, `{"n":null}`, `{"n":` + set + `}`, "fail"},
		{"map key with an empty text", `{"labels":{"x":"y"}}`, `{"labels":{"x":"y","keep":""}}`, `{"labels":` + set + `}`, "fail"},
		// Rule 2: the configuration sets the attribute.
		{"set attribute", `{"a":"x"}`, `{"a":"y"}`, `{"a":` + set + `}`, "fail"},
		{"set to a value that the plan does not show", `{"a":"x"}`, `{"a":"y"}`, `{"a":{}}`, "fail"},
		{"set and not set", `{"a":"x","etag":"1"}`, `{"a":"y","etag":"2"}`, `{"a":` + set + `}`, "fail"},
		{"other type", `{"a":"x"}`, `{"a":["x"]}`, `{"a":` + set + `}`, "fail"},
		{"list to text", `{"a":["x"]}`, `{"a":"x"}`, `{"a":` + set + `}`, "fail"},
		{"map to text", `{"a":{"k":"x"}}`, `{"a":"x"}`, `{"a":` + set + `}`, "fail"},
		{"large number", `{"a":9007199254740993}`, `{"a":9007199254740992}`, `{"a":` + set + `}`, "fail"},
		{"set in a different block of the set", `{"rule":[{"p":1,"q":1},{"p":2,"q":null}]}`, `{"rule":[{"p":1,"q":1},{"p":2,"q":3}]}`, `{"rule":[{"p":` + set + `,"q":` + set + `},{"p":` + set + `}]}`, "fail"},
		{"single block", `{"b":{"x":1}}`, `{"b":{"x":2}}`, `{"b":{"y":` + set + `}}`, "fail"},
		// Rule 3: the configuration does not set the attribute.
		{"etag", `{"a":"x","etag":"1"}`, `{"a":"x","etag":"` + secret + `"}`, `{"a":` + set + `}`, "etag"},
		{"etag and noise", `{"a":null,"etag":"1","z":"1"}`, `{"a":[],"etag":"2","z":"2"}`, `{"a":` + set + `}`, "etag z"},
		{"attribute in a block", `{"rule":[{"p":1,"uid":"1"},{"p":1,"uid":"1"}]}`, `{"rule":[{"p":1,"uid":"2"},{"p":1,"uid":"2"}]}`, `{"rule":[{"p":` + set + `},{"p":` + set + `}]}`, "rule.uid"},
		{"no expressions", `{"etag":"1"}`, `{"etag":"2"}`, `null`, "etag"},
		// Rule 4 and the parts of the configuration that a plan does not show.
		{"dynamic block", `{"rule":[{"p":1}]}`, `{"rule":[{"p":2}]}`, `{}`, "fail"},
		{"new block", `{"rule":[]}`, `{"rule":[{"p":2}]}`, `{}`, "fail"},
		{"static and dynamic block", `{"rule":[{"p":1,"q":null},{"p":2,"q":3}]}`, `{"rule":[{"p":1,"q":null},{"p":2,"q":4}]}`, `{"rule":[{"p":` + set + `}]}`, "fail"},
		{"dynamic block in a block", `{"rule":[{"inner":[{"x":1}]}]}`, `{"rule":[{"inner":[{"x":2}]}]}`, `{"rule":[{"p":` + set + `}]}`, "fail"},
		{"block is not an object", `{"rule":["x"]}`, `{"rule":["y"]}`, `{"rule":[{}]}`, "fail"},
		{"map without a configuration", `{"labels":{"x":"y"}}`, `{"labels":{"x":"z"}}`, `{}`, "fail"},
		{"new object", `{"id":"1"}`, `{"id":"2"}`, `{}`, "fail"},
		{"new ARN", `{"arn":"1"}`, `{"arn":"2"}`, `{}`, "fail"},
		{"configuration is not valid", `{"etag":"1"}`, `{"etag":"2"}`, `7`, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := runCheck(t, Input{Plan: []byte(driftPlan(tc.before, tc.after, tc.config))})
			checkDriftOf(t, v, "a_b.c", tc.want)
		})
	}
}

// checkDriftOf compares the finding and the list of a verdict with the wanted result.
func checkDriftOf(t *testing.T, v Verdict, address, result string) {
	t.Helper()
	list := []UnsetDrift{}
	if result == "fail" {
		want(t, v, "007 "+address)
	} else {
		want(t, v)
		if result != "" {
			list = append(list, UnsetDrift{Address: address, Attributes: strings.Fields(result)})
		}
	}
	if !reflect.DeepEqual(v.DriftNotConfigured, list) {
		t.Errorf("drift_not_configured = %+v, want %+v", v.DriftNotConfigured, list)
	}
}

func TestDriftConfiguration(t *testing.T) {
	const address = `module.m["x"].module.n[0].a_b.c["k.1"]`
	nested := func(expressions string) string {
		return `{"root_module":{"resources":[{"address":"a_b.c","expressions":{}}],"module_calls":{"m":{"module":{"module_calls":{"n":{"module":{"resources":[{"address":"a_b.other"},{"address":"a_b.c","expressions":` + expressions + `}]}}}}}}}}`
	}
	for _, tc := range []struct{ name, configuration, want string }{
		{"set in the module", nested(`{"etag":{}}`), "fail"},
		{"not set in the module", nested(`{"a":{}}`), "etag"},
		{"no root module", `{}`, "fail"},
		{"null", `null`, "fail"},
		{"no module call", `{"root_module":{"resources":[{"address":"a_b.c"}]}}`, "fail"},
		{"no inner module call", `{"root_module":{"module_calls":{"m":{"module":{}}}}}`, "fail"},
		{"no resource", strings.Replace(nested(`{}`), `"address":"a_b.c","expressions":{}}]}}}`, `"address":"a_b.d"}]}}}`, 1), "fail"},
		{"wrong type", `{"root_module":{"resources":7}}`, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := driftAt(address, `{"etag":"1"}`, `{"etag":"2"}`, tc.configuration)
			checkDriftOf(t, runCheck(t, Input{Plan: []byte(plan)}), address, tc.want)
		})
	}
	// A plan without the field configuration fails too.
	plan := strings.Replace(driftAt("a_b.c", `{"etag":"1"}`, `{"etag":"2"}`, `{}`), `"configuration":{},`, "", 1)
	checkDriftOf(t, runCheck(t, Input{Plan: []byte(plan)}), "a_b.c", "fail")
}

func TestDriftOfTheObject(t *testing.T) {
	plan := driftPlan(`{"etag":"1"}`, `{"etag":"2"}`, `{}`)
	checkDriftOf(t, runCheck(t, Input{Plan: []byte(plan)}), "a_b.c", "etag")
	i := strings.Index(plan, `"resource_drift"`)
	for _, tc := range []struct{ name, old, new, want string }{
		{"deposed", `"provider_name":"p"`, `"deposed":"0a"`, "fail"},
		{"unknown value", `"after_unknown":{}`, `"after_unknown":{"a":[true]}`, "fail"},
		{"identity", `"after_unknown":{}`, `"before_identity":{"n":"1"},"after_identity":{"n":"2"}`, "fail"},
		{"new identity data", `"after_unknown":{}`, `"before_identity":null,"after_identity":{"n":"2"}`, "etag"},
		{"replaced", `["update"]`, `["delete","create"]`, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := plan[:i] + strings.Replace(plan[i:], tc.old, tc.new, 1)
			checkDriftOf(t, runCheck(t, Input{Plan: []byte(edited)}), "a_b.c", tc.want)
		})
	}
	// The list has a stable order.
	item := func(name string) string {
		return strings.Replace(strings.Replace(entry("a_b."+name, "update"), object, `{"etag":"1"}`, 1), object, `{"etag":"2"}`, 1)
	}
	config := `"configuration":{"root_module":{"resources":[{"address":"a_b.x"},{"address":"a_b.y"}]}}`
	two := strings.Replace(document(fmt.Sprintf(`"resource_drift":[%s,%s]`, item("y"), item("x"))), `"configuration":{}`, config, 1)
	v := runCheck(t, Input{Plan: []byte(two)})
	if len(v.DriftNotConfigured) != 2 || v.DriftNotConfigured[0].Address != "a_b.x" {
		t.Fatalf("drift_not_configured = %+v", v.DriftNotConfigured)
	}
}
