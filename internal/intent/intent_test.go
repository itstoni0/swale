package intent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodIntent = `{
  "purpose": "Network of the demo stack.",
  "protected": [{"address": "module.data.aws_db_instance.main", "reason": "It holds the only copy of the data."}],
  "rules": ["Make one change at a time."]
}`

func TestDecode(t *testing.T) {
	in, err := Decode([]byte(goodIntent))
	if err != nil || in.Purpose != "Network of the demo stack." || in.Protected[0].Address != "module.data.aws_db_instance.main" || len(in.Rules) != 1 {
		t.Fatalf("Decode = %+v, %v", in, err)
	}
	if _, err := Decode([]byte(`{"purpose":"p","protected":[],"rules":[]}`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, raw, want string }{
		{"not JSON", `purpose`, "not valid at byte"},
		{"unknown field", `{"purpose":"p","protected":[],"rules":[],"owner":"x"}`, `unknown field "owner"`},
		{"unknown nested field", `{"purpose":"p","protected":[{"address":"a.b","reason":"r","why":"x"}],"rules":[]}`, `unknown field "why"`},
		{"hidden list", `{"purpose":"p","protected":[{"address":"a.b","reason":"r"}],"Protected":[],"rules":[]}`, "same key two times"},
		{"no purpose", `{"protected":[],"rules":[]}`, "purpose is empty"},
		{"blank purpose", `{"purpose":" ","protected":[],"rules":[]}`, "purpose is empty"},
		{"no protected", `{"purpose":"p","rules":[]}`, "protected is missing"},
		{"null protected", `{"purpose":"p","protected":null,"rules":[]}`, "protected is missing"},
		{"no rules", `{"purpose":"p","protected":[]}`, "rules is missing"},
		{"blank rule", `{"purpose":"p","protected":[],"rules":["a",""]}`, "rules[1] is empty"},
		{"bad address", `{"purpose":"p","protected":[{"address":"aws_db_instance.*","reason":"r"}],"rules":[]}`, "not a full Terraform address"},
		{"no reason", `{"purpose":"p","protected":[{"address":"a.b"}],"rules":[]}`, "reason is empty"},
		{"repeated address", `{"purpose":"p","protected":[{"address":"a.b","reason":"r"},{"address":"a.b","reason":"s"}],"rules":[]}`, "two times"},
	} {
		if _, err := Decode([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the intent file is not valid") {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestDecodeRequest(t *testing.T) {
	req, err := DecodeRequest([]byte(`{"changes":[{"address":"aws_subnet.old[0]","action":"delete"},{"address":"output.id","action":"update"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		address string
		action  Action
		want    bool
	}{
		{"aws_subnet.old[0]", ActionDelete, true},
		{"output.id", ActionUpdate, true},
		{"aws_subnet.old[0]", ActionReplace, false},
		{"aws_subnet.old", ActionDelete, false},
		{"aws_subnet.old[1]", ActionDelete, false},
		{"module.a.aws_subnet.old[0]", ActionDelete, false},
	} {
		if got := req.Names(tc.address, tc.action); got != tc.want {
			t.Errorf("Names(%s, %s) = %v", tc.address, tc.action, got)
		}
	}
	if (*Request)(nil).Names("a.b", ActionCreate) {
		t.Error("a nil request names a change")
	}
	if _, err := DecodeRequest([]byte(`{"changes":[]}`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, raw, want string }{
		{"empty", ``, "the JSON is empty"},
		{"unknown field", `{"changes":[],"force":true}`, `unknown field "force"`},
		{"no changes", `{}`, "changes is missing"},
		{"wildcard", `{"changes":[{"address":"aws_subnet.*","action":"delete"}]}`, "not a full Terraform address"},
		{"module", `{"changes":[{"address":"module.network","action":"delete"}]}`, "name each resource"},
		{"no action", `{"changes":[{"address":"a.b"}]}`, `action "" is not one of`},
		{"unknown action", `{"changes":[{"address":"a.b","action":"destroy"}]}`, `action "destroy" is not one of`},
		{"repeated", `{"changes":[{"address":"a.b","action":"delete"},{"address":"a.b","action":"delete"}]}`, "two times"},
	} {
		if _, err := DecodeRequest([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the request file is not valid") {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "swale.json")
	if err := os.WriteFile(path, []byte(goodIntent), 0o600); err != nil {
		t.Fatal(err)
	}
	if in, err := Load(path); err != nil || len(in.Protected) != 1 {
		t.Fatalf("Load = %+v, %v", in, err)
	}
	if _, err := LoadRequest(path); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("LoadRequest of an intent file = %v", err)
	}
	if _, err := Load(filepath.Join(dir, "none")); err == nil {
		t.Fatal("loaded a missing intent file")
	}
	if _, err := LoadRequest(filepath.Join(dir, "none")); err == nil {
		t.Fatal("loaded a missing request file")
	}
}

func TestParseAddress(t *testing.T) {
	for _, tc := range []struct {
		text string
		kind Kind
		typ  string
	}{
		{"aws_vpc.main", KindResource, "aws_vpc"},
		{"aws_vpc.main[0]", KindResource, "aws_vpc"},
		{`module.a["x.y[0]"].module.b[3].aws_vpc.main["k\"].z"]`, KindResource, "aws_vpc"},
		{"module.a.data.aws_ami.x", KindData, "aws_ami"},
		{"action.local_command.x", KindAction, "local_command"},
		{"module.a", KindModule, ""},
		{"module.a.module.b[0]", KindModule, ""},
		{"output.id", KindOutput, ""},
	} {
		a, err := ParseAddress(tc.text)
		if err != nil || a.Kind != tc.kind || a.Type != tc.typ {
			t.Errorf("ParseAddress(%s) = %+v, %v", tc.text, a, err)
		}
	}
	for _, text := range []string{
		"", " ", "aws_vpc", "aws_vpc.", ".main", "aws_vpc.main ", "aws_vpc.*", "aws_vpc.main[*]", "aws_vpc.main[]",
		"aws_vpc.main[0", "aws_vpc.main[-1]", "aws_vpc.main[", `aws_vpc.main["a]`, `aws_vpc.main["a"`, `aws_vpc.main["a\`,
		"aws_vpc.main[0]x", "aws_vpc[0].main", "aws_vpc.main.id", "module", "module[0].a", "module.a.aws_vpc",
		"module.a.module", "data.aws_ami", "a.b.c", "a.b.c.d", "module.a.output.id", "output.id[0]", "aws_vpc.main\n",
	} {
		if a, err := ParseAddress(text); err == nil {
			t.Errorf("ParseAddress(%q) = %+v, want an error", text, a)
		}
	}
}

func TestCovers(t *testing.T) {
	for _, tc := range []struct {
		protected, address string
		want               bool
	}{
		{"aws_vpc.main", "aws_vpc.main", true},
		{"aws_vpc.main", "aws_vpc.main[0]", true},
		{"aws_vpc.main", `aws_vpc.main["a"]`, true},
		{"aws_vpc.main[0]", "aws_vpc.main[0]", true},
		{"aws_vpc.main[0]", "aws_vpc.main[1]", false},
		{"aws_vpc.main[0]", `aws_vpc.main["0"]`, false},
		{"aws_vpc.main[0]", "aws_vpc.main", false},
		{"aws_vpc.main", "aws_vpc.main2", false},
		{"aws_vpc.main", "module.a.aws_vpc.main", false},
		{"aws_vpc.main", "data.aws_vpc.main", false},
		{"module.a", "module.a.aws_vpc.main", true},
		{"module.a", `module.a["x"].module.b.aws_vpc.main[0]`, true},
		{"module.a.aws_vpc.main", "module.a[1].aws_vpc.main[0]", true},
		{`module.a["x"]`, `module.a["y"].aws_vpc.main`, false},
		{"module.a", "module.ab.aws_vpc.main", false},
		{"module.a", "aws_vpc.main", false},
		{"output.id", "output.id", true},
	} {
		p, err := ParseAddress(tc.protected)
		if err != nil {
			t.Fatal(err)
		}
		a, err := ParseAddress(tc.address)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Covers(a); got != tc.want {
			t.Errorf("%s covers %s = %v", tc.protected, tc.address, got)
		}
	}
	if (Address{}).Covers(Address{parts: []string{"a", "b", ""}}) {
		t.Error("the zero address covers an address")
	}
}

func TestConfig(t *testing.T) {
	for text, want := range map[string]string{
		"a_b.c": "a_b.c", `a_b.c["x.y"]`: "a_b.c", `module.m["x"].module.n[0].a_b.c[1]`: "m n a_b.c",
	} {
		a, err := ParseAddress(text)
		if err != nil {
			t.Fatal(err)
		}
		modules, resource := a.Config()
		if got := strings.Join(append(modules, resource), " "); got != want {
			t.Errorf("Config of %s = %s, want %s", text, got, want)
		}
	}
}
