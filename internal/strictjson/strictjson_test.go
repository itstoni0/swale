package strictjson

import (
	"strings"
	"testing"
)

type sample struct {
	Name  string            `json:"name"`
	Count int               `json:"count"`
	Tags  map[string]string `json:"tags"`
	List  []sample          `json:"list"`
}

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		keys      Keys
		want      string
	}{
		{"valid", `{"name":"a","count":1,"tags":{"Name":"x","name":"y"},"list":[{"name":"b"},{"name":"c"}]}`, Exact, ""},
		{"empty", " \n", Exact, "the JSON is empty"},
		{"not JSON", `{"name": hidden}`, Exact, "not valid at byte 10"},
		{"cut", `{"name":"a"`, Exact, "not valid at byte"},
		{"second value", `{"name":"a"} {}`, Exact, "not valid at byte"},
		{"repeated key", `{"name":"a","name":"hidden"}`, Exact, "same key two times"},
		{"nested repeated key", `{"list":[{"name":"a"},{"tags":{"x":"1","x":"2"}}]}`, Exact, "same key two times"},
		{"case variant", `{"name":"a","Name":"b"}`, Fold, "same key two times"},
		{"unknown field", `{"list":[{"names":"hidden"}]}`, Exact, `unknown field "names"`},
		{"wrong type", `{"count":"hidden"}`, Exact, `the field "count" has the wrong type`},
		{"wrong value", `["hidden"]`, Exact, "the JSON value has the wrong type"},
		{"wrong number", `{"name":987654}`, Exact, `the field "name" has the wrong type`},
		{"too deep", strings.Repeat("[", 20000) + strings.Repeat("]", 20000), Exact, "not valid at byte"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got sample
			err := Decode([]byte(tc.raw), &got, tc.keys)
			if tc.want == "" {
				if err != nil || got.Name != "a" || len(got.List) != 2 {
					t.Fatalf("Decode = %+v, %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "987654") {
				t.Fatalf("the error holds a value: %v", err)
			}
		})
	}
}
