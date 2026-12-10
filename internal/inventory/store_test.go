package inventory_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

const account = "111122223333"

// fixedTime is 23:15 in a zone that is two hours ahead of UTC.
// The store records 21:15 UTC.
var fixedTime = time.Date(2026, 12, 4, 23, 15, 0, 0, time.FixedZone("CET", 2*60*60))

func openStore(t *testing.T) (*inventory.FileStore, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	return st, dir
}

func vpc(status inventory.ManagedStatus) inventory.Resource {
	return inventory.Resource{
		Type:    "aws_vpc",
		ID:      "vpc-0a1b2c3d",
		ARN:     "arn:aws:ec2:eu-west-1:" + account + ":vpc/vpc-0a1b2c3d",
		Account: account,
		Region:  "eu-west-1",
		Managed: status,
		Tags:    map[string]string{"Name": "main"},
		Attributes: map[string]string{
			"cidr_block": "10.0.0.0/16",
		},
	}
}

func changeFor(res inventory.Resource) inventory.Change {
	return inventory.Change{
		Resource: res,
		Author:   "swale",
		Reason:   "startup full load",
		Source:   inventory.SourceStartupDiscovery,
		Time:     fixedTime,
	}
}

func mustPut(t *testing.T, st inventory.Store, change inventory.Change) (inventory.Record, bool) {
	t.Helper()
	rec, added, err := st.Put(context.Background(), change)
	if err != nil {
		t.Fatalf("Put: unexpected error: %v", err)
	}
	return rec, added
}

func resourceKey(t *testing.T, res inventory.Resource) string {
	t.Helper()
	id, err := inventory.ResourceID(res)
	if err != nil {
		t.Fatalf("ResourceID: unexpected error: %v", err)
	}
	return id
}

func versionFile(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	var paths []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		paths = append(paths, filepath.Join(dir, entry.Name()))
	}
	if len(paths) != 1 {
		t.Fatalf("jsonl files %v, want one", paths)
	}
	return paths[0]
}

func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func TestSourceNames(t *testing.T) {
	cases := map[string]string{
		inventory.SourceStartupDiscovery: "startup-discovery",
		inventory.SourcePoll:             "poll",
		inventory.SourceDriftRefresh:     "drift-refresh",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("source %q, want %q", got, want)
		}
	}
}

func TestResourceID(t *testing.T) {
	res := vpc(inventory.StatusManaged)
	got, err := inventory.ResourceID(res)
	if err != nil {
		t.Fatalf("ResourceID: unexpected error: %v", err)
	}
	if got != "aws_vpc/vpc-0a1b2c3d" {
		t.Fatalf("ResourceID %q, want %q", got, "aws_vpc/vpc-0a1b2c3d")
	}

	if _, err := inventory.ResourceID(inventory.Resource{ID: "vpc-1"}); !errors.Is(err, inventory.ErrMissingType) {
		t.Fatalf("ResourceID: error %v, want %v", err, inventory.ErrMissingType)
	}
	if _, err := inventory.ResourceID(inventory.Resource{Type: "aws_vpc"}); !errors.Is(err, inventory.ErrMissingID) {
		t.Fatalf("ResourceID: error %v, want %v", err, inventory.ErrMissingID)
	}
}

func TestOpen(t *testing.T) {
	t.Run("empty path", func(t *testing.T) {
		for _, path := range []string{"", "   "} {
			st, err := inventory.Open(path)
			if !errors.Is(err, inventory.ErrEmptyPath) {
				t.Fatalf("Open(%q): error %v, want %v", path, err, inventory.ErrEmptyPath)
			}
			if st != nil {
				t.Fatalf("Open(%q): got a store with the error", path)
			}
		}
	})

	t.Run("creates a directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "a", "b")
		if _, err := inventory.Open(dir); err != nil {
			t.Fatalf("Open: unexpected error: %v", err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if !info.IsDir() {
			t.Fatal("Open did not create a directory")
		}
	})

	t.Run("opens an existing directory", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := inventory.Open(dir); err != nil {
			t.Fatalf("Open: unexpected error: %v", err)
		}
	})

	t.Run("rejects a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := inventory.Open(path)
		if !errors.Is(err, inventory.ErrNotDirectory) {
			t.Fatalf("Open: error %v, want %v", err, inventory.ErrNotDirectory)
		}
	})

	t.Run("stat error", func(t *testing.T) {
		blocked := filepath.Join(t.TempDir(), "blocked")
		if err := os.Mkdir(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		hidden := filepath.Join(blocked, "store")
		if err := os.Mkdir(hidden, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(blocked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
		_, err := inventory.Open(hidden)
		if err == nil {
			t.Fatal("Open: got no error, want an error")
		}
		if errors.Is(err, inventory.ErrEmptyPath) || errors.Is(err, inventory.ErrNotDirectory) {
			t.Fatalf("Open: error %v, want a file system error", err)
		}
	})

	t.Run("create error", func(t *testing.T) {
		blocked := filepath.Join(t.TempDir(), "blocked")
		if err := os.Mkdir(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(blocked, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
		_, err := inventory.Open(filepath.Join(blocked, "store"))
		if err == nil {
			t.Fatal("Open: got no error, want an error")
		}
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Open: error %v, want a create error", err)
		}
	})
}

func TestStoreModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not record a POSIX file mode")
	}
	dir := filepath.Join(t.TempDir(), "store")
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %o, want 700", info.Mode().Perm())
	}
	mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
	fileInfo, err := os.Stat(versionFile(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %o, want 600", fileInfo.Mode().Perm())
	}
}

func TestHashedNameStaysInStore(t *testing.T) {
	st, dir := openStore(t)
	res := vpc(inventory.StatusManaged)
	res.ID = "../outside/../../vpc/secret"
	rec, added := mustPut(t, st, changeFor(res))
	if !added {
		t.Fatal("Put: added = false, want true")
	}
	if !strings.Contains(rec.ID, "/") || !strings.Contains(rec.ID, "..") {
		t.Fatalf("id %q does not keep the path text", rec.ID)
	}
	path := versionFile(t, dir)
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(dir) {
		t.Fatalf("file %s is not inside %s", path, dir)
	}
	name := filepath.Base(path)
	if strings.Contains(name, "/") || strings.Contains(name, `\`) || strings.Contains(name, "..") {
		t.Fatalf("file name %q leaves the store directory", name)
	}
	got, err := st.Get(context.Background(), rec.ID)
	if err != nil {
		t.Fatalf("Get: unexpected error: %v", err)
	}
	if got.Resource.ID != res.ID {
		t.Fatalf("id %q, want %q", got.Resource.ID, res.ID)
	}
}

func TestPutRecordsVersion(t *testing.T) {
	st, dir := openStore(t)
	var store inventory.Store = st
	change := changeFor(vpc(inventory.StatusManaged))
	change.Author = "  swale  "
	start := time.Now()
	rec, added := mustPut(t, store, change)
	if !added {
		t.Fatal("Put: added = false, want true")
	}
	if rec.ID != "aws_vpc/vpc-0a1b2c3d" {
		t.Fatalf("id %q, want %q", rec.ID, "aws_vpc/vpc-0a1b2c3d")
	}
	if rec.Version.Number != 1 {
		t.Fatalf("number %d, want 1", rec.Version.Number)
	}
	if rec.Version.Author != "swale" {
		t.Fatalf("author %q, want %q", rec.Version.Author, "swale")
	}
	if rec.Version.Reason != change.Reason || rec.Version.Source != inventory.SourceStartupDiscovery {
		t.Fatalf("audit data = %+v", rec.Version)
	}
	if !rec.Version.Time.Equal(fixedTime.UTC()) {
		t.Fatalf("time %s, want %s", rec.Version.Time, fixedTime.UTC())
	}
	if rec.Version.Time.Location() != time.UTC {
		t.Fatalf("time zone %s, want UTC", rec.Version.Time.Location())
	}
	if !reflect.DeepEqual(rec.Resource, vpc(inventory.StatusManaged)) {
		t.Fatalf("resource = %#v", rec.Resource)
	}

	data := fileBytes(t, versionFile(t, dir))
	if !bytes.Contains(data, []byte("2026-12-04T21:15:00Z")) {
		t.Fatalf("file does not record 21:15 UTC:\n%s", data)
	}
	if bytes.Contains(data, []byte("+02:00")) {
		t.Fatalf("file records the input offset:\n%s", data)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("file does not end with a newline")
	}

	zero := change
	zero.Resource.ID = "vpc-zero"
	zero.Time = time.Time{}
	got, added := mustPut(t, store, zero)
	if !added {
		t.Fatal("Put: added = false, want true")
	}
	if got.Version.Time.Before(start.Add(-time.Second)) || got.Version.Time.After(time.Now().Add(time.Second)) {
		t.Fatalf("zero time stored as %s, want the current UTC time", got.Version.Time)
	}
	if got.Version.Time.Location() != time.UTC {
		t.Fatalf("time zone %s, want UTC", got.Version.Time.Location())
	}
}

func TestPutRejectsInvalidChange(t *testing.T) {
	st, dir := openStore(t)
	base := changeFor(vpc(inventory.StatusManaged))
	cases := []struct {
		name    string
		change  inventory.Change
		wantErr error
	}{
		{
			name: "missing type",
			change: func() inventory.Change {
				c := base
				c.Resource.Type = ""
				return c
			}(),
			wantErr: inventory.ErrMissingType,
		},
		{
			name: "missing id",
			change: func() inventory.Change {
				c := base
				c.Resource.ID = ""
				return c
			}(),
			wantErr: inventory.ErrMissingID,
		},
		{
			name: "invalid status",
			change: func() inventory.Change {
				c := base
				c.Resource.Managed = "maybe"
				return c
			}(),
			wantErr: inventory.ErrInvalidStatus,
		},
		{
			name: "empty author",
			change: func() inventory.Change {
				c := base
				c.Author = "  "
				return c
			}(),
			wantErr: inventory.ErrEmptyAuthor,
		},
		{
			name: "empty reason",
			change: func() inventory.Change {
				c := base
				c.Reason = ""
				return c
			}(),
			wantErr: inventory.ErrEmptyReason,
		},
		{
			name: "empty source",
			change: func() inventory.Change {
				c := base
				c.Source = ""
				return c
			}(),
			wantErr: inventory.ErrEmptySource,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, added, err := st.Put(context.Background(), tc.change)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Put: error %v, want %v", err, tc.wantErr)
			}
			if added {
				t.Fatal("Put: added = true, want false")
			}
			if rec.ID != "" || rec.Version.Number != 0 || rec.Resource.Type != "" {
				t.Fatalf("Put: record = %#v, want the zero record", rec)
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("store has %d files, want 0", len(entries))
	}
}

func TestPutAppendsVersionAndKeepsOldLine(t *testing.T) {
	st, dir := openStore(t)
	first := changeFor(vpc(inventory.StatusUnmanaged))
	rec, added := mustPut(t, st, first)
	if !added || rec.Version.Number != 1 {
		t.Fatalf("first version = %+v added %v", rec.Version, added)
	}
	before := fileBytes(t, versionFile(t, dir))
	firstLine := append([]byte(nil), bytes.SplitN(before, []byte("\n"), 2)[0]...)

	second := first
	second.Resource.Attributes = map[string]string{
		"cidr_block":           "10.1.0.0/16",
		"enable_dns_hostnames": "true",
	}
	second.Author = "auditor"
	second.Reason = "poll saw a cidr change"
	second.Source = inventory.SourcePoll
	second.Time = fixedTime.Add(time.Hour)
	rec, added = mustPut(t, st, second)
	if !added {
		t.Fatal("Put: added = false, want true")
	}
	if rec.Version.Number != 2 || rec.Version.Author != "auditor" || rec.Version.Source != inventory.SourcePoll {
		t.Fatalf("second version = %+v", rec.Version)
	}
	if rec.Resource.Attributes["cidr_block"] != "10.1.0.0/16" {
		t.Fatalf("cidr %q", rec.Resource.Attributes["cidr_block"])
	}

	after := fileBytes(t, versionFile(t, dir))
	lines := bytes.Split(bytes.TrimSuffix(after, []byte("\n")), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("lines %d, want 2", len(lines))
	}
	if !bytes.Equal(lines[0], firstLine) {
		t.Fatalf("first line changed\n got %s\nwant %s", lines[0], firstLine)
	}
	if bytes.Equal(lines[0], lines[1]) {
		t.Fatal("second line repeats the first line")
	}

	got, err := st.Get(context.Background(), rec.ID)
	if err != nil {
		t.Fatalf("Get: unexpected error: %v", err)
	}
	if got.Version.Number != 2 {
		t.Fatalf("Get number %d, want 2", got.Version.Number)
	}
	hist, err := st.History(context.Background(), rec.ID)
	if err != nil {
		t.Fatalf("History: unexpected error: %v", err)
	}
	if len(hist) != 2 || hist[0].Version.Number != 1 || hist[1].Version.Number != 2 {
		t.Fatalf("history = %+v", hist)
	}
	if hist[0].Resource.Attributes["cidr_block"] != "10.0.0.0/16" {
		t.Fatal("history changed the first document")
	}
}

func TestPutSkipsUnchangedDocument(t *testing.T) {
	st, _ := openStore(t)
	res := vpc(inventory.StatusManaged)
	res.Links = []inventory.Link{
		{Relation: "uses", TargetType: "aws_subnet", TargetID: "subnet-2"},
		{Relation: "member_of", TargetType: "aws_vpc", TargetID: "vpc-1"},
		{Relation: "member_of", TargetType: "aws_subnet", TargetID: "subnet-1"},
		{Relation: "member_of", TargetType: "aws_vpc", TargetID: "vpc-1"},
	}
	res.Attributes["master_password"] = "super-secret-value"
	first, added := mustPut(t, st, changeFor(res))
	if !added {
		t.Fatal("first Put: added = false, want true")
	}
	if first.Resource.Attributes["master_password"] != inventory.Redacted {
		t.Fatalf("password %q, want %q", first.Resource.Attributes["master_password"], inventory.Redacted)
	}
	wantLinks := []inventory.Link{
		{Relation: "member_of", TargetType: "aws_subnet", TargetID: "subnet-1"},
		{Relation: "member_of", TargetType: "aws_vpc", TargetID: "vpc-1"},
		{Relation: "uses", TargetType: "aws_subnet", TargetID: "subnet-2"},
	}
	if !reflect.DeepEqual(first.Resource.Links, wantLinks) {
		t.Fatalf("links = %#v, want %#v", first.Resource.Links, wantLinks)
	}

	again := changeFor(res)
	again.Author = "other"
	again.Reason = "poll found no change"
	again.Source = inventory.SourcePoll
	again.Time = fixedTime.Add(2 * time.Hour)
	again.Resource.Links = []inventory.Link{
		wantLinks[2],
		wantLinks[0],
		wantLinks[1],
	}
	again.Resource.Attributes = map[string]string{
		"cidr_block":      "10.0.0.0/16",
		"master_password": "other-secret-value",
	}
	again.Resource.Tags = map[string]string{"Name": "main"}
	got, added := mustPut(t, st, again)
	if added {
		t.Fatal("unchanged Put: added = true, want false")
	}
	if got.Version.Number != 1 || got.Version.Author != "swale" || got.Version.Source != inventory.SourceStartupDiscovery {
		t.Fatalf("unchanged Put returned %+v", got.Version)
	}

	emptyMaps := changeFor(vpc(inventory.StatusManaged))
	emptyMaps.Resource.Tags = map[string]string{}
	emptyMaps.Resource.Attributes = map[string]string{}
	emptyMaps.Resource.ID = "vpc-empty"
	mustPut(t, st, emptyMaps)
	emptyMaps.Resource.Tags = nil
	emptyMaps.Resource.Attributes = nil
	_, added = mustPut(t, st, emptyMaps)
	if added {
		t.Fatal("nil maps differ from empty maps")
	}

	hist, err := st.History(context.Background(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 {
		t.Fatalf("history %d, want 1", len(hist))
	}
}

func TestPutLeavesCallerDataUnchanged(t *testing.T) {
	st, _ := openStore(t)
	res := vpc(inventory.StatusManaged)
	res.Attributes["master_password"] = "super-secret-value"
	links := []inventory.Link{
		{Relation: "uses", TargetType: "aws_subnet", TargetID: "subnet-2"},
		{Relation: "member_of", TargetType: "aws_vpc", TargetID: "vpc-1"},
	}
	res.Links = links
	mustPut(t, st, changeFor(res))
	if res.Attributes["master_password"] != "super-secret-value" {
		t.Fatal("Put changed the caller attribute map")
	}
	if links[0].Relation != "uses" || links[1].Relation != "member_of" {
		t.Fatalf("Put changed the caller link order: %#v", links)
	}
}

func TestSecretValuesStayOutOfTheStore(t *testing.T) {
	st, dir := openStore(t)
	res := vpc(inventory.StatusUnknown)
	res.Tags = map[string]string{
		"Name":     "main",
		"password": "tag-secret-value",
		"a/b":      "slash",
		`a\b`:      "backslash",
	}
	res.Attributes = map[string]string{
		"cidr_block":      "10.0.0.0/16",
		"master_password": "super-secret-value",
		"access_key":      "access-key-secret",
		"access_key_id":   "sample-key-id",
		"empty_password":  "",
		"known_secret":    inventory.Redacted,
		"master-password": "dash-secret-value",
		"session_token":   "token-secret-value",
		"private_key":     "private-key-secret",
		"credential":      "credential-secret",
	}
	rec, _ := mustPut(t, st, changeFor(res))
	data := fileBytes(t, versionFile(t, dir))
	for _, secret := range []string{
		"tag-secret-value",
		"super-secret-value",
		"access-key-secret",
		"dash-secret-value",
		"token-secret-value",
		"private-key-secret",
		"credential-secret",
		"sample-key-id",
	} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("file holds secret %q:\n%s", secret, data)
		}
	}
	if !bytes.Contains(data, []byte(inventory.Redacted)) {
		t.Fatal("file does not record the redacted marker")
	}
	if rec.Resource.Attributes["access_key_id"] != inventory.Redacted {
		t.Fatalf("access_key_id %q", rec.Resource.Attributes["access_key_id"])
	}
	if rec.Resource.Attributes["cidr_block"] != "10.0.0.0/16" {
		t.Fatal("Put redacted a normal attribute")
	}
	if rec.Resource.Attributes["empty_password"] != "" {
		t.Fatal("Put replaced an empty secret field")
	}
	if rec.Resource.Attributes["known_secret"] != inventory.Redacted {
		t.Fatal("Put changed a value that was already redacted")
	}
	if rec.Resource.Attributes["master_password"] != inventory.Redacted {
		t.Fatal("Put kept a password value")
	}

	blame, err := st.Blame(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, row := range blame {
		names[row.Field] = true
	}
	if !names[`tags/a\/b`] {
		t.Fatalf("blame fields %v, want tags/a\\/b", names)
	}
	if !names[`tags/a\\b`] {
		t.Fatalf("blame fields %v, want tags/a\\\\b", names)
	}

	again := changeFor(res)
	again.Resource.Attributes = copyMap(res.Attributes)
	again.Resource.Attributes["master_password"] = "rotated-secret-value"
	_, added := mustPut(t, st, again)
	if added {
		t.Fatal("a new secret value added a version")
	}
	if bytes.Contains(fileBytes(t, versionFile(t, dir)), []byte("rotated-secret-value")) {
		t.Fatal("file holds the rotated secret")
	}
}

func copyMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func TestListByManagedStatus(t *testing.T) {
	st, dir := openStore(t)
	managedA := vpc(inventory.StatusManaged)
	managedB := vpc(inventory.StatusManaged)
	managedB.ID = "vpc-bbbbbbbb"
	managedB.ARN = ""
	unmanaged := vpc(inventory.StatusUnmanaged)
	unmanaged.Type = "aws_subnet"
	unmanaged.ID = "subnet-0e1f2a3b"
	unknown := inventory.Resource{Type: "aws_s3_bucket", ID: "logs-bucket", Managed: inventory.StatusUnknown}

	// Put the later ID first so the result order is not the write order.
	mustPut(t, st, changeFor(managedB))
	mustPut(t, st, changeFor(managedA))
	mustPut(t, st, changeFor(unmanaged))
	mustPut(t, st, changeFor(unknown))

	// A later version changes the managed status.
	moved := changeFor(unmanaged)
	moved.Resource.Managed = inventory.StatusManaged
	moved.Reason = "repository owns this subnet"
	moved.Source = inventory.SourceDriftRefresh
	mustPut(t, st, moved)

	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("ignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "skip.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := st.List(context.Background(), inventory.StatusManaged)
	if err != nil {
		t.Fatalf("List: unexpected error: %v", err)
	}
	var ids []string
	for _, rec := range got {
		ids = append(ids, rec.ID)
		if rec.Resource.Managed != inventory.StatusManaged {
			t.Fatalf("status %q, want managed", rec.Resource.Managed)
		}
	}
	want := []string{
		"aws_subnet/subnet-0e1f2a3b",
		"aws_vpc/vpc-0a1b2c3d",
		"aws_vpc/vpc-bbbbbbbb",
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("managed ids %v, want %v", ids, want)
	}

	got, err = st.List(context.Background(), inventory.StatusUnmanaged)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("unmanaged %d, want 0", len(got))
	}
	got, err = st.List(context.Background(), inventory.StatusUnknown)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "aws_s3_bucket/logs-bucket" {
		t.Fatalf("unknown = %+v", got)
	}

	_, err = st.List(context.Background(), "maybe")
	if !errors.Is(err, inventory.ErrInvalidStatus) {
		t.Fatalf("List: error %v, want %v", err, inventory.ErrInvalidStatus)
	}
}

func TestBlameReturnsLastChange(t *testing.T) {
	st, _ := openStore(t)
	res := vpc(inventory.StatusManaged)
	res.Tags["Owner"] = "team"
	first := changeFor(res)
	mustPut(t, st, first)

	second := first
	second.Author = "poller"
	second.Reason = "poll saw a cidr change"
	second.Source = inventory.SourcePoll
	second.Time = fixedTime.Add(time.Hour)
	second.Resource.Attributes = map[string]string{"cidr_block": "10.1.0.0/16"}
	second.Resource.Tags = map[string]string{"Name": "main", "Env": "prod"}
	mustPut(t, st, second)

	third := second
	third.Author = "auditor"
	third.Reason = "drift refresh restored the cidr"
	third.Source = inventory.SourceDriftRefresh
	third.Time = fixedTime.Add(2 * time.Hour)
	third.Resource.Attributes = map[string]string{"cidr_block": "10.0.0.0/16"}
	mustPut(t, st, third)

	got, err := st.Blame(context.Background(), resourceKey(t, res))
	if err != nil {
		t.Fatalf("Blame: unexpected error: %v", err)
	}
	byField := map[string]inventory.FieldBlame{}
	var prev string
	for _, row := range got {
		if row.Field < prev {
			t.Fatalf("blame field %q is before %q", prev, row.Field)
		}
		prev = row.Field
		byField[row.Field] = row
	}
	assertBlame := func(field string, version int, author, reason string) {
		t.Helper()
		row, ok := byField[field]
		if !ok {
			t.Fatalf("blame has no %s", field)
		}
		if row.Version != version || row.Author != author || row.Reason != reason {
			t.Fatalf("blame %s = %+v", field, row)
		}
	}
	assertBlame("attributes/cidr_block", 3, "auditor", "drift refresh restored the cidr")
	assertBlame("tags/Name", 1, "swale", "startup full load")
	assertBlame("tags/Env", 2, "poller", "poll saw a cidr change")
	assertBlame("type", 1, "swale", "startup full load")
	assertBlame("managed", 1, "swale", "startup full load")
	if _, ok := byField["tags/Owner"]; ok {
		t.Fatal("blame still has the removed Owner tag")
	}
}

func TestSecondRefreshAddsNoVersion(t *testing.T) {
	st, _ := openStore(t)
	resources := []inventory.Resource{
		{Type: "aws_vpc", ID: "vpc-0a1b2c3d", Account: account, Region: "eu-west-1", Managed: inventory.StatusManaged},
		{Type: "aws_subnet", ID: "subnet-0e1f2a3b", Account: account, Region: "eu-west-1", Managed: inventory.StatusManaged},
		{Type: "aws_route_table", ID: "rtb-0a1b2c3d", Account: account, Region: "eu-west-1", Managed: inventory.StatusUnmanaged},
		{Type: "aws_internet_gateway", ID: "igw-0a1b2c3d", Account: account, Region: "eu-west-1", Managed: inventory.StatusUnmanaged},
		{Type: "aws_nat_gateway", ID: "nat-0a1b2c3d", Account: account, Region: "eu-west-1", Managed: inventory.StatusUnknown},
		{Type: "aws_security_group", ID: "sg-0a1b2c3d", Account: account, Region: "eu-west-1", Managed: inventory.StatusUnknown},
		{Type: "aws_s3_bucket", ID: "logs-bucket", Account: account, Region: "eu-west-1", Managed: inventory.StatusUnmanaged},
		{Type: "aws_iam_role", ID: "app-role", Account: account, Region: "eu-west-1", Managed: inventory.StatusManaged},
	}
	for _, res := range resources {
		_, added := mustPut(t, st, changeFor(res))
		if !added {
			t.Fatalf("first Put %s added no version", res.Type)
		}
	}
	for _, res := range resources {
		_, added := mustPut(t, st, changeFor(res))
		if added {
			t.Fatalf("second Put %s added a version", res.Type)
		}
		hist, err := st.History(context.Background(), resourceKey(t, res))
		if err != nil {
			t.Fatal(err)
		}
		if len(hist) != 1 {
			t.Fatalf("%s history %d, want 1", res.Type, len(hist))
		}
	}
}

func TestReopenReadsTheSameStore(t *testing.T) {
	_, dir := openStore(t)
	st, err := inventory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
	again, err := inventory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := again.Get(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, rec) {
		t.Fatalf("reopen got %#v, want %#v", got, rec)
	}
}

func TestQueriesMissUnknownID(t *testing.T) {
	st, _ := openStore(t)
	for _, id := range []string{"", "aws_vpc/missing"} {
		_, err := st.Get(context.Background(), id)
		if !errors.Is(err, inventory.ErrNotFound) {
			t.Fatalf("Get %q: error %v, want %v", id, err, inventory.ErrNotFound)
		}
		_, err = st.History(context.Background(), id)
		if !errors.Is(err, inventory.ErrNotFound) {
			t.Fatalf("History %q: error %v, want %v", id, err, inventory.ErrNotFound)
		}
		_, err = st.Blame(context.Background(), id)
		if !errors.Is(err, inventory.ErrNotFound) {
			t.Fatalf("Blame %q: error %v, want %v", id, err, inventory.ErrNotFound)
		}
	}
}

func TestMethodsRejectBadContext(t *testing.T) {
	st, dir := openStore(t)
	rec, _ := mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	calls := []struct {
		name string
		call func(context.Context) error
	}{
		{"put", func(ctx context.Context) error {
			_, _, err := st.Put(ctx, changeFor(vpc(inventory.StatusManaged)))
			return err
		}},
		{"get", func(ctx context.Context) error {
			_, err := st.Get(ctx, rec.ID)
			return err
		}},
		{"list", func(ctx context.Context) error {
			_, err := st.List(ctx, inventory.StatusManaged)
			return err
		}},
		{"history", func(ctx context.Context) error {
			_, err := st.History(ctx, rec.ID)
			return err
		}},
		{"blame", func(ctx context.Context) error {
			_, err := st.Blame(ctx, rec.ID)
			return err
		}},
	}
	for _, call := range calls {
		t.Run(call.name+" nil", func(t *testing.T) {
			err := call.call(nil)
			if !errors.Is(err, inventory.ErrNilContext) {
				t.Fatalf("error %v, want %v", err, inventory.ErrNilContext)
			}
		})
		t.Run(call.name+" canceled", func(t *testing.T) {
			err := call.call(canceled)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error %v, want %v", err, context.Canceled)
			}
		})
	}
	hist, err := st.History(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 {
		t.Fatal("a rejected Put added a version")
	}
	if _, err := os.Stat(versionFile(t, dir)); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptFiles(t *testing.T) {
	st, dir := openStore(t)
	rec, _ := mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
	path := versionFile(t, dir)
	original := fileBytes(t, path)
	second := changeFor(vpc(inventory.StatusManaged))
	second.Resource.Attributes = map[string]string{"cidr_block": "10.2.0.0/16"}
	second.Reason = "poll saw a cidr change"
	second.Source = inventory.SourcePoll
	mustPut(t, st, second)
	two := fileBytes(t, path)

	restore := func(t *testing.T, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := bytes.Split(bytes.TrimSuffix(two, []byte("\n")), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("lines %d, want 2", len(lines))
	}

	type storedLine struct {
		Number   int                `json:"number"`
		Author   string             `json:"author"`
		Reason   string             `json:"reason"`
		Source   string             `json:"source"`
		Time     string             `json:"time"`
		Resource inventory.Resource `json:"resource"`
	}
	decode := func(t *testing.T, raw []byte) storedLine {
		t.Helper()
		var line storedLine
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatal(err)
		}
		return line
	}
	encode := func(t *testing.T, line storedLine) []byte {
		t.Helper()
		data, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	withSecond := func(t *testing.T, edit func(*storedLine)) []byte {
		t.Helper()
		line := decode(t, lines[1])
		edit(&line)
		return bytes.Join([][]byte{lines[0], encode(t, line)}, []byte("\n"))
	}

	cases := []struct {
		name string
		data []byte
		text string
	}{
		{name: "empty", data: nil, text: "file is empty"},
		{name: "newline", data: []byte("\n"), text: "file is empty"},
		{name: "spaces", data: []byte("   \n"), text: "file is empty"},
		{name: "bad json", data: []byte("not-json\n"), text: "line is not JSON"},
		{name: "zero number", data: []byte("{}\n"), text: "version number"},
		{name: "trailing junk", data: append(append([]byte(nil), lines[0]...), []byte(" trailing\n")...), text: "line is not JSON"},
		{name: "blank line", data: append(append(append([]byte(nil), lines[0]...), '\n', '\n'), lines[1]...), text: "line 2 is empty"},
		{name: "bad number", data: withSecond(t, func(line *storedLine) { line.Number = 3 }), text: "version number"},
		{name: "empty author", data: withSecond(t, func(line *storedLine) { line.Author = "  " }), text: "author is empty"},
		{name: "empty reason", data: withSecond(t, func(line *storedLine) { line.Reason = "" }), text: "reason is empty"},
		{name: "empty source", data: withSecond(t, func(line *storedLine) { line.Source = "" }), text: "source is empty"},
		{name: "bad time", data: withSecond(t, func(line *storedLine) { line.Time = "yesterday" }), text: "time is not RFC3339"},
		{name: "offset time", data: bytes.Replace(original, []byte("2026-12-04T21:15:00Z"), []byte("2026-12-04T23:15:00+02:00"), 1), text: ""},
		{name: "bad status", data: withSecond(t, func(line *storedLine) { line.Resource.Managed = "maybe" }), text: "resource is not valid"},
		{name: "missing type", data: withSecond(t, func(line *storedLine) { line.Resource.Type = "" }), text: "resource is not valid"},
		{name: "changed id", data: withSecond(t, func(line *storedLine) { line.Resource.ID = "vpc-other" }), text: "resource id changed"},
		{name: "wrong resource", data: func() []byte {
			line := decode(t, original)
			line.Resource.Type = "aws_subnet"
			line.Resource.ID = "subnet-0e1f2a3b"
			return append(encode(t, line), '\n')
		}(), text: "resource id does not match"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restore(t, append([]byte(nil), tc.data...))
			if tc.name == "offset time" {
				got, err := st.Get(context.Background(), rec.ID)
				if err != nil {
					t.Fatalf("Get: unexpected error: %v", err)
				}
				if !got.Version.Time.Equal(fixedTime.UTC()) {
					t.Fatalf("time %s, want %s", got.Version.Time, fixedTime.UTC())
				}
				return
			}
			_, err := st.Get(context.Background(), rec.ID)
			if !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Get: error %v, want %v", err, inventory.ErrCorrupt)
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("Get: error %q does not contain %q", err, tc.text)
			}
			if _, err := st.History(context.Background(), rec.ID); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("History: error %v, want %v", err, inventory.ErrCorrupt)
			}
			if _, err := st.Blame(context.Background(), rec.ID); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Blame: error %v, want %v", err, inventory.ErrCorrupt)
			}
			if _, err := st.List(context.Background(), inventory.StatusManaged); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("List: error %v, want %v", err, inventory.ErrCorrupt)
			}
			change := changeFor(vpc(inventory.StatusManaged))
			change.Resource.Attributes = map[string]string{"cidr_block": "10.9.0.0/16"}
			change.Reason = "poll saw a cidr change"
			_, added, err := st.Put(context.Background(), change)
			if !errors.Is(err, inventory.ErrCorrupt) || added {
				t.Fatalf("Put: added %v error %v", added, err)
			}
		})
	}

	t.Run("file name", func(t *testing.T) {
		restore(t, two)
		extra := filepath.Join(dir, "extra.jsonl")
		if err := os.WriteFile(extra, two, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(extra) })
		_, err := st.List(context.Background(), inventory.StatusManaged)
		if !errors.Is(err, inventory.ErrCorrupt) || !strings.Contains(err.Error(), "file name") {
			t.Fatalf("List: error %v", err)
		}
		got, err := st.Get(context.Background(), rec.ID)
		if err != nil || got.Version.Number != 2 {
			t.Fatalf("Get after a bad extra file: %v %+v", err, got.Version)
		}
	})

	t.Run("no trailing newline", func(t *testing.T) {
		restore(t, bytes.TrimSuffix(original, []byte("\n")))
		got, err := st.Get(context.Background(), rec.ID)
		if err != nil {
			t.Fatalf("Get: unexpected error: %v", err)
		}
		if got.Version.Number != 1 {
			t.Fatalf("number %d, want 1", got.Version.Number)
		}
	})
}

func TestReadAndWriteErrors(t *testing.T) {
	t.Run("read", func(t *testing.T) {
		st, dir := openStore(t)
		rec, _ := mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
		path := versionFile(t, dir)
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
		_, err := st.Get(context.Background(), rec.ID)
		if err == nil || errors.Is(err, inventory.ErrNotFound) || errors.Is(err, inventory.ErrCorrupt) {
			t.Fatalf("Get: error %v, want a read error", err)
		}
		if _, err := st.List(context.Background(), inventory.StatusManaged); err == nil {
			t.Fatal("List: got no error, want a read error")
		}
		change := changeFor(vpc(inventory.StatusManaged))
		change.Resource.Attributes = map[string]string{"cidr_block": "10.8.0.0/16"}
		_, added, err := st.Put(context.Background(), change)
		if err == nil || added {
			t.Fatalf("Put: added %v error %v, want a read error", added, err)
		}
	})

	t.Run("create", func(t *testing.T) {
		st, dir := openStore(t)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		_, added, err := st.Put(context.Background(), changeFor(vpc(inventory.StatusManaged)))
		if err == nil || added {
			t.Fatalf("Put: added %v error %v, want a create error", added, err)
		}
	})

	t.Run("list directory", func(t *testing.T) {
		st, dir := openStore(t)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		_, err := st.List(context.Background(), "maybe")
		if !errors.Is(err, inventory.ErrInvalidStatus) {
			t.Fatalf("List: error %v, want %v", err, inventory.ErrInvalidStatus)
		}
		_, err = st.List(context.Background(), inventory.StatusManaged)
		if err == nil || errors.Is(err, inventory.ErrInvalidStatus) {
			t.Fatalf("List: error %v, want a directory error", err)
		}
	})
}

func TestConcurrentPut(t *testing.T) {
	st, _ := openStore(t)
	base := vpc(inventory.StatusManaged)
	const goroutines = 2
	const writes = 8
	var wg sync.WaitGroup
	errCh := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for j := 0; j < writes; j++ {
				res := base
				res.Attributes = map[string]string{"seq": string(rune('a'+g)) + "-" + string(rune('a'+j))}
				_, _, err := st.Put(context.Background(), changeFor(res))
				if err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("Put: unexpected error: %v", err)
	}
	hist, err := st.History(context.Background(), resourceKey(t, base))
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != goroutines*writes {
		t.Fatalf("history %d, want %d", len(hist), goroutines*writes)
	}
	for i, rec := range hist {
		if rec.Version.Number != i+1 {
			t.Fatalf("version %d, want %d", rec.Version.Number, i+1)
		}
	}
}
