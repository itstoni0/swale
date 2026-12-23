package inventory_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
)

func TestSinceReturnsVersionsInOrder(t *testing.T) {
	ctx := t.Context()
	st, _ := openStore(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	subnet := inventory.Resource{Type: "aws_subnet", ID: "subnet-1", Managed: inventory.StatusUnmanaged}
	put := func(res inventory.Resource, when time.Time) {
		t.Helper()
		change := changeFor(res)
		change.Time = when
		mustPut(t, st, change)
	}
	put(vpc(inventory.StatusManaged), base)
	put(subnet, base.Add(time.Hour))
	changed := vpc(inventory.StatusManaged)
	changed.Tags = map[string]string{"Name": "renamed"}
	put(changed, base.Add(2*time.Hour))
	// Two versions with the same time are ordered by resource ID.
	put(inventory.Resource{Type: "aws_subnet", ID: "subnet-0", Managed: inventory.StatusUnknown}, base.Add(2*time.Hour))
	if _, _, err := st.Remove(ctx, inventory.Removal{ID: "aws_subnet/subnet-1", Author: "swale", Reason: "gone", Source: inventory.SourcePoll, Time: base.Add(3 * time.Hour)}); err != nil {
		t.Fatal(err)
	}

	all, err := st.Since(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"aws_vpc/vpc-0a1b2c3d#1", "aws_subnet/subnet-1#1", "aws_subnet/subnet-0#1", "aws_vpc/vpc-0a1b2c3d#2", "aws_subnet/subnet-1#2"}
	if got := versionKeys(all); !slices.Equal(got, want) {
		t.Fatalf("Since(zero) = %v, want %v", got, want)
	}
	if !all[len(all)-1].Removed {
		t.Fatal("Since did not return the removal version")
	}

	// The since time is inclusive.
	later, err := st.Since(ctx, base.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := versionKeys(later); !slices.Equal(got, want[2:]) {
		t.Fatalf("Since(+2h) = %v, want %v", got, want[2:])
	}

	none, err := st.Since(ctx, base.Add(4*time.Hour))
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("Since(+4h) = %v, %v, want an empty list", none, err)
	}
}

func TestSinceOrdersVersionsOfOneResource(t *testing.T) {
	st, _ := openStore(t)
	when := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	first := changeFor(vpc(inventory.StatusManaged))
	first.Time = when
	mustPut(t, st, first)
	second := changeFor(vpc(inventory.StatusUnmanaged))
	second.Time = when
	mustPut(t, st, second)
	recs, err := st.Since(t.Context(), when)
	if err != nil {
		t.Fatal(err)
	}
	if got := versionKeys(recs); !slices.Equal(got, []string{"aws_vpc/vpc-0a1b2c3d#1", "aws_vpc/vpc-0a1b2c3d#2"}) {
		t.Fatalf("Since = %v", got)
	}
}

func TestSinceRejectsBadInput(t *testing.T) {
	st, dir := openStore(t)
	var nilCtx context.Context
	if _, err := st.Since(nilCtx, time.Time{}); !errors.Is(err, inventory.ErrNilContext) {
		t.Fatalf("nil context error = %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := st.Since(canceled, time.Time{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.jsonl"), []byte("invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Since(t.Context(), time.Time{}); !errors.Is(err, inventory.ErrCorrupt) {
		t.Fatalf("corrupt store error = %v", err)
	}
}

func TestRedactHidesSecretValues(t *testing.T) {
	res := inventory.Resource{Type: "aws_db_instance", ID: "db-1", Managed: inventory.StatusUnknown, Attributes: map[string]string{"master_password": "hunter2", "engine": "postgres"}}
	got := inventory.Redact(res)
	if got.Attributes["master_password"] != inventory.Redacted || got.Attributes["engine"] != "postgres" {
		t.Fatalf("Redact = %v", got.Attributes)
	}
	if res.Attributes["master_password"] != "hunter2" {
		t.Fatal("Redact changed its input")
	}
}

func versionKeys(recs []inventory.Record) []string {
	out := make([]string, 0, len(recs))
	for _, rec := range recs {
		out = append(out, rec.ID+"#"+strconv.Itoa(rec.Version.Number))
	}
	return out
}

func TestRemovedReturnsOnlyResourcesThatAreGone(t *testing.T) {
	ctx := t.Context()
	st, _ := openStore(t)
	for _, id := range []string{"subnet-3", "subnet-2", "subnet-1"} {
		mustPut(t, st, changeFor(inventory.Resource{Type: "aws_subnet", ID: id, Managed: inventory.StatusManaged}))
	}
	for _, id := range []string{"subnet-3", "subnet-2", "subnet-1"} {
		if _, _, err := st.Remove(ctx, inventory.Removal{ID: "aws_subnet/" + id, Author: "swale", Reason: "gone", Source: inventory.SourcePoll}); err != nil {
			t.Fatal(err)
		}
	}
	// A resource that came back is not removed.
	mustPut(t, st, changeFor(inventory.Resource{Type: "aws_subnet", ID: "subnet-2", Managed: inventory.StatusManaged}))
	mustPut(t, st, changeFor(vpc(inventory.StatusManaged)))
	recs, err := inventory.Removed(ctx, st)
	if err != nil || len(recs) != 2 || recs[0].ID != "aws_subnet/subnet-1" || recs[1].ID != "aws_subnet/subnet-3" {
		t.Fatalf("Removed = %+v, %v", recs, err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := inventory.Removed(stopped, st); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}
