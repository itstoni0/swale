package inventory_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

func removalFor(id string) inventory.Removal {
	return inventory.Removal{
		ID:     id,
		Author: "swale",
		Reason: "not found by discovery",
		Source: inventory.SourcePoll,
		Time:   fixedTime.Add(time.Hour),
	}
}

func TestRemoveAppendsRemovalVersion(t *testing.T) {
	st, dir := openStore(t)
	ctx := context.Background()
	res := vpc(inventory.StatusUnmanaged)
	mustPut(t, st, changeFor(res))
	id := resourceKey(t, res)
	before := fileBytes(t, versionFile(t, dir))

	rec, added, err := st.Remove(ctx, removalFor(id))
	if err != nil {
		t.Fatalf("Remove: unexpected error: %v", err)
	}
	if !added || !rec.Removed || rec.Version.Number != 2 || rec.ID != id {
		t.Fatalf("Remove = %+v, %v", rec, added)
	}
	if rec.Version.Source != inventory.SourcePoll || !rec.Version.Time.Equal(fixedTime.Add(time.Hour)) {
		t.Fatalf("Remove version = %+v", rec.Version)
	}
	if rec.Resource.Attributes["cidr_block"] != "10.0.0.0/16" {
		t.Fatalf("Remove did not keep the last document: %+v", rec.Resource)
	}
	after := fileBytes(t, versionFile(t, dir))
	if !strings.HasPrefix(string(after), string(before)) {
		t.Fatal("Remove changed an old line")
	}
	if !strings.Contains(string(after[len(before):]), `"removed":true`) {
		t.Fatalf("removal line = %s", after[len(before):])
	}

	again, added, err := st.Remove(ctx, removalFor(id))
	if err != nil || added || again.Version.Number != 2 {
		t.Fatalf("second Remove = %+v, %v, %v", again, added, err)
	}

	got, err := st.Get(ctx, id)
	if err != nil || !got.Removed {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	listed, err := st.List(ctx, inventory.StatusUnmanaged)
	if err != nil || len(listed) != 0 {
		t.Fatalf("List = %+v, %v", listed, err)
	}
	history, err := st.History(ctx, id)
	if err != nil || len(history) != 2 || history[0].Removed || !history[1].Removed {
		t.Fatalf("History = %+v, %v", history, err)
	}
	blame, err := st.Blame(ctx, id)
	if err != nil {
		t.Fatalf("Blame: unexpected error: %v", err)
	}
	found := false
	for _, b := range blame {
		if b.Field == "removed" {
			found = b.Version == 2 && b.Reason == "not found by discovery"
		}
		if b.Field == "attributes/cidr_block" && b.Version != 1 {
			t.Fatalf("cidr_block blame = %+v", b)
		}
	}
	if !found {
		t.Fatalf("Blame has no removal field: %+v", blame)
	}
}

func TestPutAfterRemoveRestoresResource(t *testing.T) {
	st, _ := openStore(t)
	ctx := context.Background()
	res := vpc(inventory.StatusManaged)
	mustPut(t, st, changeFor(res))
	id := resourceKey(t, res)
	if _, _, err := st.Remove(ctx, removalFor(id)); err != nil {
		t.Fatal(err)
	}
	rec, added := mustPut(t, st, changeFor(res))
	if !added || rec.Removed || rec.Version.Number != 3 {
		t.Fatalf("Put after Remove = %+v, %v", rec, added)
	}
	blame, err := st.Blame(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blame {
		if b.Field == "removed" {
			t.Fatalf("restored resource still has a removal field: %+v", b)
		}
	}
	listed, err := st.List(ctx, inventory.StatusManaged)
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = %+v, %v", listed, err)
	}
}

func TestRemoveRejectsBadRequest(t *testing.T) {
	st, _ := openStore(t)
	res := vpc(inventory.StatusManaged)
	mustPut(t, st, changeFor(res))
	id := resourceKey(t, res)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		removal func(inventory.Removal) inventory.Removal
		want    error
	}{
		{"nil context", nil, func(r inventory.Removal) inventory.Removal { return r }, inventory.ErrNilContext},
		{"done context", cancelled, func(r inventory.Removal) inventory.Removal { return r }, context.Canceled},
		{"author", context.Background(), func(r inventory.Removal) inventory.Removal { r.Author = " "; return r }, inventory.ErrEmptyAuthor},
		{"reason", context.Background(), func(r inventory.Removal) inventory.Removal { r.Reason = ""; return r }, inventory.ErrEmptyReason},
		{"source", context.Background(), func(r inventory.Removal) inventory.Removal { r.Source = ""; return r }, inventory.ErrEmptySource},
		{"unknown", context.Background(), func(r inventory.Removal) inventory.Removal { r.ID = "aws_vpc/vpc-missing"; return r }, inventory.ErrNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, added, err := st.Remove(test.ctx, test.removal(removalFor(id)))
			if added || !errors.Is(err, test.want) {
				t.Fatalf("Remove = %v, %v, want %v", added, err, test.want)
			}
		})
	}
}

func TestRemoveUsesCurrentTime(t *testing.T) {
	st, _ := openStore(t)
	res := vpc(inventory.StatusManaged)
	mustPut(t, st, changeFor(res))
	removal := removalFor(resourceKey(t, res))
	removal.Time = time.Time{}
	start := time.Now().UTC()
	rec, _, err := st.Remove(context.Background(), removal)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Version.Time.Before(start) || rec.Version.Time.Location() != time.UTC {
		t.Fatalf("time = %v", rec.Version.Time)
	}
}

func TestRemoveReturnsReadError(t *testing.T) {
	st, dir := openStore(t)
	res := vpc(inventory.StatusManaged)
	mustPut(t, st, changeFor(res))
	if err := os.WriteFile(versionFile(t, dir), []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Remove(context.Background(), removalFor(resourceKey(t, res))); !errors.Is(err, inventory.ErrCorrupt) {
		t.Fatalf("Remove error = %v", err)
	}
}

func TestCurrentListsEachStatus(t *testing.T) {
	st, _ := openStore(t)
	ctx := context.Background()
	for i, status := range []inventory.ManagedStatus{inventory.StatusUnknown, inventory.StatusManaged, inventory.StatusUnmanaged} {
		res := vpc(status)
		res.ID = "vpc-" + string(rune('c'-i))
		mustPut(t, st, changeFor(res))
	}
	gone := vpc(inventory.StatusManaged)
	gone.ID = "vpc-d"
	mustPut(t, st, changeFor(gone))
	if _, _, err := st.Remove(ctx, removalFor(resourceKey(t, gone))); err != nil {
		t.Fatal(err)
	}
	recs, err := inventory.Current(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, rec := range recs {
		ids = append(ids, rec.ID)
	}
	if strings.Join(ids, ",") != "aws_vpc/vpc-a,aws_vpc/vpc-b,aws_vpc/vpc-c" {
		t.Fatalf("Current = %v", ids)
	}
	if _, err := inventory.Current(nil, st); !errors.Is(err, inventory.ErrNilContext) {
		t.Fatalf("Current nil context = %v", err)
	}
}

// TestOldStoreFileLoads reads a version line without the removed field.
// Store files from before removal tracking have this form.
func TestOldStoreFileLoads(t *testing.T) {
	st, dir := openStore(t)
	res := vpc(inventory.StatusManaged)
	mustPut(t, st, changeFor(res))
	data := fileBytes(t, versionFile(t, dir))
	if strings.Contains(string(data), "removed") {
		t.Fatalf("a present version wrote the removed field: %s", data)
	}
	rec, err := st.Get(context.Background(), resourceKey(t, res))
	if err != nil || rec.Removed {
		t.Fatalf("Get = %+v, %v", rec, err)
	}
}
