package query_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/query"
)

var base = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// seed writes a store with one managed VPC that changed once,
// one unmanaged subnet, and one removed security group.
func seed(t *testing.T) (query.Engine, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	put := func(res inventory.Resource, author, reason string, when time.Time) {
		t.Helper()
		if _, _, err := st.Put(t.Context(), inventory.Change{Resource: res, Author: author, Reason: reason, Source: inventory.SourcePoll, Time: when}); err != nil {
			t.Fatal(err)
		}
	}
	vpc := inventory.Resource{Type: "aws_vpc", ID: "vpc-1", Managed: inventory.StatusManaged, Tags: map[string]string{"Name": "main"}, Attributes: map[string]string{"cidr_block": "10.0.0.0/16"}}
	put(vpc, "swale", "startup", base)
	put(inventory.Resource{Type: "aws_subnet", ID: "subnet-1", Managed: inventory.StatusUnmanaged}, "swale", "startup", base)
	put(inventory.Resource{Type: "aws_security_group", ID: "sg-1", Managed: inventory.StatusUnknown}, "swale", "startup", base)
	vpc.Tags = map[string]string{"Name": "renamed"}
	put(vpc, "alice", "rename", base.Add(time.Hour))
	if _, _, err := st.Remove(t.Context(), inventory.Removal{ID: "aws_security_group/sg-1", Author: "swale", Reason: "gone", Source: inventory.SourcePoll, Time: base.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return query.New(st), dir
}

func encode(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestList(t *testing.T) {
	e, _ := seed(t)
	ctx := t.Context()
	for _, tc := range []struct {
		typ, managed string
		want         []string
	}{
		{"", "", []string{"aws_subnet/subnet-1", "aws_vpc/vpc-1"}},
		{"aws_vpc", "", []string{"aws_vpc/vpc-1"}},
		{"", "unmanaged", []string{"aws_subnet/subnet-1"}},
		{"aws_vpc", "unmanaged", []string{}},
		{"aws_security_group", "", []string{}},
	} {
		got, err := e.List(ctx, tc.typ, tc.managed)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, v := range got.Resources {
			ids = append(ids, v.ID)
		}
		if strings.Join(ids, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("List(%q, %q) = %v, want %v", tc.typ, tc.managed, ids, tc.want)
		}
		if got.Resources == nil {
			t.Fatal("List returned a nil list")
		}
	}
	if _, err := e.List(ctx, "", "maybe"); !errors.Is(err, inventory.ErrInvalidStatus) {
		t.Fatalf("invalid status error = %v", err)
	}
}

func TestShow(t *testing.T) {
	e, _ := seed(t)
	got, err := e.Show(t.Context(), "aws_vpc/vpc-1")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"aws_vpc/vpc-1","version":2,"author":"alice","reason":"rename","source":"poll","time":"2026-12-01T11:00:00Z","removed":false,"resource":{"type":"aws_vpc","id":"vpc-1","managed":"managed","tags":{"Name":"renamed"},"attributes":{"cidr_block":"10.0.0.0/16"}}}`
	if encode(t, got) != want {
		t.Fatalf("Show = %s\nwant %s", encode(t, got), want)
	}
	removed, err := e.Show(t.Context(), "aws_security_group/sg-1")
	if err != nil || !removed.Removed || removed.Version != 2 {
		t.Fatalf("Show(removed) = %+v, %v", removed, err)
	}
}

func TestHistory(t *testing.T) {
	e, _ := seed(t)
	got, err := e.History(t.Context(), "aws_security_group/sg-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "aws_security_group/sg-1" || len(got.Versions) != 2 || got.Versions[0].Removed || !got.Versions[1].Removed || got.Versions[1].Reason != "gone" {
		t.Fatalf("History = %+v", got)
	}
}

func TestBlame(t *testing.T) {
	e, _ := seed(t)
	got, err := e.Blame(t.Context(), "aws_vpc/vpc-1")
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]query.FieldChange{}
	for _, f := range got.Fields {
		fields[f.Field] = f
	}
	if f := fields["tags/Name"]; f.Version != 2 || f.Author != "alice" || f.Reason != "rename" {
		t.Fatalf("tags/Name blame = %+v", f)
	}
	if f := fields["attributes/cidr_block"]; f.Version != 1 || f.Author != "swale" || f.Reason != "startup" {
		t.Fatalf("attributes/cidr_block blame = %+v", f)
	}
	if got.ID != "aws_vpc/vpc-1" {
		t.Fatalf("Blame ID = %q", got.ID)
	}
}

func TestChanges(t *testing.T) {
	e, _ := seed(t)
	ctx := t.Context()
	got, err := e.Changes(ctx, "2026-12-01T12:00:00+01:00")
	if err != nil {
		t.Fatal(err)
	}
	if got.Since != "2026-12-01T11:00:00Z" || len(got.Versions) != 2 || got.Versions[0].ID != "aws_vpc/vpc-1" || got.Versions[1].ID != "aws_security_group/sg-1" || !got.Versions[1].Removed {
		t.Fatalf("Changes = %s", encode(t, got))
	}
	all, err := e.Changes(ctx, "2026-01-01T00:00:00Z")
	if err != nil || len(all.Versions) != 5 {
		t.Fatalf("Changes(all) = %+v, %v", all, err)
	}
	none, err := e.Changes(ctx, "2027-01-01T00:00:00.5Z")
	if err != nil || none.Versions == nil || len(none.Versions) != 0 {
		t.Fatalf("Changes(none) = %+v, %v", none, err)
	}
	for _, bad := range []string{"", "yesterday", "2026-12-01"} {
		if _, err := e.Changes(ctx, bad); !errors.Is(err, query.ErrBadTime) {
			t.Fatalf("Changes(%q) error = %v", bad, err)
		}
	}
}

func TestUnknownAndEmptyID(t *testing.T) {
	e, _ := seed(t)
	ctx := t.Context()
	calls := map[string]func(string) error{
		"show":    func(id string) error { _, err := e.Show(ctx, id); return err },
		"history": func(id string) error { _, err := e.History(ctx, id); return err },
		"blame":   func(id string) error { _, err := e.Blame(ctx, id); return err },
	}
	for name, call := range calls {
		err := call("aws_vpc/vpc-missing")
		if !errors.Is(err, inventory.ErrNotFound) || !strings.Contains(err.Error(), `unknown resource id "aws_vpc/vpc-missing"`) {
			t.Fatalf("%s unknown id error = %v", name, err)
		}
		if err := call(" "); !errors.Is(err, query.ErrEmptyID) {
			t.Fatalf("%s empty id error = %v", name, err)
		}
	}
}

func TestRedactsSecretValues(t *testing.T) {
	dir := t.TempDir()
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// This line was not written through Put, so the store did not redact it.
	line := `{"number":1,"author":"swale","reason":"startup","source":"poll","time":"2026-12-01T10:00:00Z","resource":{"type":"aws_db_instance","id":"db-1","managed":"unknown","attributes":{"master_password":"hunter2"},"tags":{"api_token":"abc"}}}` + "\n"
	writeRawVersion(t, st, dir, line)
	e := query.New(st)
	ctx := t.Context()
	var outputs []any
	list, err := e.List(ctx, "", "")
	outputs = append(outputs, list, err)
	show, err := e.Show(ctx, "aws_db_instance/db-1")
	outputs = append(outputs, show, err)
	history, err := e.History(ctx, "aws_db_instance/db-1")
	outputs = append(outputs, history, err)
	changes, err := e.Changes(ctx, "2026-01-01T00:00:00Z")
	outputs = append(outputs, changes, err)
	for i := 0; i < len(outputs); i += 2 {
		if outputs[i+1] != nil {
			t.Fatal(outputs[i+1])
		}
		text := encode(t, outputs[i])
		if strings.Contains(text, "hunter2") || strings.Contains(text, "abc") || !strings.Contains(text, inventory.Redacted) {
			t.Fatalf("output %d holds a secret value: %s", i/2, text)
		}
	}
}

// TestRedactsAccessKeyIDWrittenBeforeTheRule reads a stored line that the store wrote before it redacted access_key_id.
func TestRedactsAccessKeyIDWrittenBeforeTheRule(t *testing.T) {
	dir := t.TempDir()
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"number":1,"author":"swale","reason":"startup","source":"poll","time":"2026-12-01T10:00:00Z","resource":{"type":"aws_db_instance","id":"db-1","managed":"unknown","attributes":{"access_key_id":"AKIAEXAMPLE1","kms_key_id":"key-1"},"tags":{"AWS_ACCESS_KEY_ID":"AKIAEXAMPLE2"}}}` + "\n"
	writeRawVersion(t, st, dir, line)
	e := query.New(st)
	ctx := t.Context()
	var outputs []any
	list, err := e.List(ctx, "", "")
	outputs = append(outputs, list, err)
	show, err := e.Show(ctx, "aws_db_instance/db-1")
	outputs = append(outputs, show, err)
	history, err := e.History(ctx, "aws_db_instance/db-1")
	outputs = append(outputs, history, err)
	changes, err := e.Changes(ctx, "2026-01-01T00:00:00Z")
	outputs = append(outputs, changes, err)
	for i := 0; i < len(outputs); i += 2 {
		if outputs[i+1] != nil {
			t.Fatal(outputs[i+1])
		}
		text := encode(t, outputs[i])
		if strings.Contains(text, "AKIAEXAMPLE") {
			t.Fatalf("output %d holds an access key id: %s", i/2, text)
		}
		for _, field := range []string{`"access_key_id":"` + inventory.Redacted + `"`, `"AWS_ACCESS_KEY_ID":"` + inventory.Redacted + `"`, `"kms_key_id":"key-1"`} {
			if !strings.Contains(text, field) {
				t.Fatalf("output %d does not hold %s: %s", i/2, field, text)
			}
		}
	}
}

// writeRawVersion writes line as the only version of its resource in dir.
// It finds the file name with a Put of the same resource and then replaces the file.
func writeRawVersion(t *testing.T, st *inventory.FileStore, dir, line string) {
	t.Helper()
	if _, _, err := st.Put(t.Context(), inventory.Change{Resource: inventory.Resource{Type: "aws_db_instance", ID: "db-1", Managed: inventory.StatusUnknown}, Author: "swale", Reason: "seed", Source: inventory.SourcePoll}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStoreErrors(t *testing.T) {
	e, dir := seed(t)
	if err := os.WriteFile(filepath.Join(dir, "bad.jsonl"), []byte("invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := e.List(ctx, "", ""); !errors.Is(err, inventory.ErrCorrupt) {
		t.Fatalf("List error = %v", err)
	}
	if _, err := e.Changes(ctx, "2026-01-01T00:00:00Z"); !errors.Is(err, inventory.ErrCorrupt) {
		t.Fatalf("Changes error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for name, call := range map[string]func() error{
		"show":    func() error { _, err := e.Show(canceled, "aws_vpc/vpc-1"); return err },
		"history": func() error { _, err := e.History(canceled, "aws_vpc/vpc-1"); return err },
		"blame":   func() error { _, err := e.Blame(canceled, "aws_vpc/vpc-1"); return err },
	} {
		if err := call(); !errors.Is(err, context.Canceled) || errors.Is(err, inventory.ErrNotFound) {
			t.Fatalf("%s error = %v", name, err)
		}
	}
}

func TestOutputIsStable(t *testing.T) {
	e, _ := seed(t)
	ctx := t.Context()
	run := func() string {
		list, _ := e.List(ctx, "", "")
		history, _ := e.History(ctx, "aws_vpc/vpc-1")
		blame, _ := e.Blame(ctx, "aws_vpc/vpc-1")
		changes, _ := e.Changes(ctx, "2026-01-01T00:00:00Z")
		return encode(t, []any{list, history, blame, changes})
	}
	first := run()
	for range 5 {
		if got := run(); got != first {
			t.Fatalf("output changed:\n%s\n%s", first, got)
		}
	}
}
