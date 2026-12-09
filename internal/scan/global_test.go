package scan_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/scan"
)

const otherRegion = "us-east-1"

// role returns an IAM role as a discoverer returns it.
// The Region is the Region of the discovery run.
func role(id, inRegion string) inventory.Resource {
	return inventory.Resource{Type: "aws_iam_role", ID: id, Account: account, Region: inRegion, Managed: inventory.StatusUnknown}
}

// roles is an IAM source that marks the role type global.
func roles(resources ...inventory.Resource) scan.Source {
	return scan.Source{Name: "iam", Types: []string{"aws_iam_role"}, Global: []string{"aws_iam_role"}, Read: fixed(resources...)}
}

// requestIn returns a scan request for one Region of the test account.
func requestIn(st inventory.Store, inRegion string, when time.Time, sources ...scan.Source) scan.Request {
	req := request(st, when, sources...)
	req.Scope.Region = inRegion
	return req
}

func history(t *testing.T, st inventory.Store, id string) []inventory.Record {
	t.Helper()
	recs, err := st.History(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func TestGlobalResourceKeepsOneVersionAcrossRegions(t *testing.T) {
	st := openStore(t)
	first := mustRun(t, requestIn(st, region, firstTime, roles(role("app", region))))
	if strings.Join(first.Added, ",") != "aws_iam_role/app" {
		t.Fatalf("first summary = %+v", first)
	}
	second := mustRun(t, requestIn(st, otherRegion, firstTime.Add(time.Hour), roles(role("app", otherRegion))))
	if second.Unchanged != 1 || len(second.Added)+len(second.Changed)+len(second.Removed) != 0 {
		t.Fatalf("second summary = %+v", second)
	}
	third := mustRun(t, requestIn(st, region, firstTime.Add(2*time.Hour), roles(role("app", region))))
	if third.Unchanged != 1 || len(third.Changed) != 0 {
		t.Fatalf("third summary = %+v", third)
	}
	recs := history(t, st, "aws_iam_role/app")
	if len(recs) != 1 {
		t.Fatalf("history = %+v", recs)
	}
	got := recs[0].Resource
	if got.Region != "" || got.Account != account {
		t.Fatalf("stored role = %+v", got)
	}
}

func TestRegionScanDoesNotRemoveGlobalResourceFoundElsewhere(t *testing.T) {
	st := openStore(t)
	vpc := res("aws_vpc", "vpc-1")
	mustRun(t, requestIn(st, region, firstTime, netSource(vpc), roles(role("app", region))))

	// The other Region has no VPC, and IAM lists the same role.
	second := mustRun(t, requestIn(st, otherRegion, firstTime.Add(time.Hour), netSource(), roles(role("app", otherRegion))))
	if len(second.Removed) != 0 || len(second.Changed) != 0 || second.Unchanged != 1 {
		t.Fatalf("second summary = %+v", second)
	}

	// A failed IAM read in the other Region records no removal of the role.
	broken := scan.Source{Name: "iam", Types: []string{"aws_iam_role"}, Global: []string{"aws_iam_role"}, Read: failing(boom)}
	third, err := scan.Run(context.Background(), requestIn(st, otherRegion, firstTime.Add(2*time.Hour), netSource(), broken))
	if !errors.Is(err, boom) || len(third.Removed) != 0 {
		t.Fatalf("third = %+v, %v", third, err)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_iam_role/app,aws_vpc/vpc-1" {
		t.Fatalf("current = %v", got)
	}
}

func TestGlobalResourceRemovalUsesTheAccountScope(t *testing.T) {
	st := openStore(t)
	mustRun(t, requestIn(st, region, firstTime, roles(role("app", region), role("old", region))))

	// IAM lists each role of the account in each Region.
	// A complete listing in any Region that does not have a role shows that the role is gone.
	second := mustRun(t, requestIn(st, otherRegion, firstTime.Add(time.Hour), roles(role("app", otherRegion))))
	if strings.Join(second.Removed, ",") != "aws_iam_role/old" {
		t.Fatalf("second summary = %+v", second)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_iam_role/app" {
		t.Fatalf("current = %v", got)
	}
}

func TestGlobalRemovalStaysInTheAccount(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	elsewhere := role("elsewhere", "")
	elsewhere.Account = "999988887777"
	if _, _, err := st.Put(ctx, inventory.Change{Resource: elsewhere, Author: "test", Reason: "seed", Source: inventory.SourcePoll}); err != nil {
		t.Fatal(err)
	}
	summary := mustRun(t, requestIn(st, otherRegion, firstTime, roles()))
	if len(summary.Removed) != 0 {
		t.Fatalf("removed = %v", summary.Removed)
	}
}

func TestGlobalResourceFromAnotherAccountFails(t *testing.T) {
	st := openStore(t)
	other := role("app", region)
	other.Account = "999988887777"
	summary, err := scan.Run(context.Background(), requestIn(st, region, firstTime, roles(other)))
	if !errors.Is(err, scan.ErrOutOfScope) || strings.Join(summary.Failed, ",") != "iam" {
		t.Fatalf("Run = %+v, %v", summary, err)
	}
}

// TestExistingStoreMovesRolesToTheGlobalScope checks the migration path.
// A store from an earlier release keeps the scan Region on each role.
// The first scan after the upgrade appends one version that clears the Region.
// The stable ID does not change.
// Later scans of each Region append no version.
func TestExistingStoreMovesRolesToTheGlobalScope(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	for _, r := range []inventory.Resource{role("app", region), role("gone", otherRegion)} {
		if _, _, err := st.Put(ctx, inventory.Change{Resource: r, Author: scan.Author, Reason: scan.ReasonStartup, Source: inventory.SourceStartupDiscovery, Time: firstTime}); err != nil {
			t.Fatal(err)
		}
	}

	upgrade := mustRun(t, requestIn(st, otherRegion, firstTime.Add(time.Hour), roles(role("app", otherRegion))))
	if strings.Join(upgrade.Changed, ",") != "aws_iam_role/app" || strings.Join(upgrade.Removed, ",") != "aws_iam_role/gone" {
		t.Fatalf("upgrade summary = %+v", upgrade)
	}
	for _, inRegion := range []string{region, otherRegion} {
		later := mustRun(t, requestIn(st, inRegion, firstTime.Add(2*time.Hour), roles(role("app", inRegion))))
		if later.Unchanged != 1 || len(later.Changed)+len(later.Removed) != 0 {
			t.Fatalf("later summary in %s = %+v", inRegion, later)
		}
	}
	recs := history(t, st, "aws_iam_role/app")
	if len(recs) != 2 || recs[0].ID != "aws_iam_role/app" || recs[1].ID != recs[0].ID {
		t.Fatalf("history = %+v", recs)
	}
	if recs[0].Resource.Region != region || recs[1].Resource.Region != "" {
		t.Fatalf("regions = %q, %q", recs[0].Resource.Region, recs[1].Resource.Region)
	}
}

func TestDiscovererOutputIsNotChanged(t *testing.T) {
	st := openStore(t)
	found := []inventory.Resource{role("app", region)}
	src := roles()
	src.Read = fixed(found...)
	mustRun(t, requestIn(st, region, firstTime, src))
	if found[0].Region != region {
		t.Fatalf("the scan changed the discoverer output: %+v", found[0])
	}
}

func TestRunRejectsGlobalTypeThatTheSourceDoesNotOwn(t *testing.T) {
	st := openStore(t)
	src := scan.Source{Name: "iam", Types: []string{"aws_iam_role"}, Global: []string{"aws_iam_policy"}, Read: fixed()}
	_, err := scan.Run(context.Background(), request(st, firstTime, src))
	if !errors.Is(err, scan.ErrGlobalNotOwned) || !strings.Contains(err.Error(), "aws_iam_policy") {
		t.Fatalf("error = %v", err)
	}
}

func TestDefaultSourcesMarkGlobalTypes(t *testing.T) {
	var global []string
	for _, src := range scan.DefaultSources() {
		for _, typ := range src.Global {
			if !slices.Contains(src.Types, typ) {
				t.Fatalf("source %s marks %s global but does not own it", src.Name, typ)
			}
			global = append(global, typ)
		}
	}
	if strings.Join(global, ",") != "aws_s3_account_public_access_block,aws_iam_role" {
		t.Fatalf("global types = %v", global)
	}
}
