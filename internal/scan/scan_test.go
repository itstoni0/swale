package scan_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/scan"
)

const (
	account = "111122223333"
	region  = "eu-west-1"
)

var (
	scope     = scan.Scope{Account: account, Region: region}
	firstTime = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	boom      = errors.New("boom")
)

func res(typ, id string) inventory.Resource {
	return inventory.Resource{Type: typ, ID: id, Account: account, Region: region, Managed: inventory.StatusUnknown}
}

func fixed(resources ...inventory.Resource) scan.Discoverer {
	return func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
		return resources, nil
	}
}

func failing(err error) scan.Discoverer {
	return func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
		return nil, err
	}
}

// markAll marks each resource unmanaged, so that the test sees the marker output in the store.
func markAll(_ context.Context, inv inventory.Inventory) (inventory.Inventory, error) {
	out := inventory.Inventory{}
	for _, r := range inv.Resources {
		r.Managed = inventory.StatusUnmanaged
		out.Resources = append(out.Resources, r)
	}
	return out, nil
}

func openStore(t *testing.T) *inventory.FileStore {
	t.Helper()
	st, err := inventory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func request(st inventory.Store, when time.Time, sources ...scan.Source) scan.Request {
	return scan.Request{Session: &awsread.Session{}, Store: st, Sources: sources, Mark: markAll, Scope: scope, Time: when}
}

func netSource(resources ...inventory.Resource) scan.Source {
	return scan.Source{Name: "network", Types: []string{"aws_vpc", "aws_subnet"}, Read: fixed(resources...)}
}

func buckets(resources ...inventory.Resource) scan.Source {
	return scan.Source{Name: "s3", Types: []string{"aws_s3_bucket"}, Read: fixed(resources...)}
}

func mustRun(t *testing.T, req scan.Request) scan.Summary {
	t.Helper()
	summary, err := scan.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: unexpected error: %v", err)
	}
	return summary
}

func ids(t *testing.T, st inventory.Store) []string {
	t.Helper()
	recs, err := inventory.Current(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, rec := range recs {
		out = append(out, rec.ID)
	}
	return out
}

func TestFirstScanThenUnchangedScan(t *testing.T) {
	st := openStore(t)
	vpc, subnet, bucket := res("aws_vpc", "vpc-1"), res("aws_subnet", "subnet-1"), res("aws_s3_bucket", "logs")
	first := mustRun(t, request(st, firstTime, netSource(subnet, vpc, vpc), buckets(bucket)))
	if first.Source != inventory.SourceStartupDiscovery || !first.Time.Equal(firstTime) {
		t.Fatalf("first summary = %+v", first)
	}
	if strings.Join(first.Added, ",") != "aws_s3_bucket/logs,aws_subnet/subnet-1,aws_vpc/vpc-1" {
		t.Fatalf("added = %v", first.Added)
	}
	if first.Counts["aws_vpc"] != 1 || first.Counts["aws_subnet"] != 1 || first.Counts["aws_s3_bucket"] != 1 {
		t.Fatalf("counts = %v", first.Counts)
	}
	rec, err := st.Get(context.Background(), "aws_vpc/vpc-1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Resource.Managed != inventory.StatusUnmanaged || rec.Version.Author != scan.Author ||
		rec.Version.Reason != scan.ReasonStartup || rec.Version.Source != inventory.SourceStartupDiscovery {
		t.Fatalf("stored record = %+v", rec)
	}

	second := mustRun(t, request(st, firstTime.Add(time.Hour), netSource(vpc, subnet), buckets(bucket)))
	if second.Source != inventory.SourcePoll || second.Unchanged != 3 ||
		len(second.Added)+len(second.Changed)+len(second.Removed)+len(second.Failed) != 0 {
		t.Fatalf("second summary = %+v", second)
	}
	history, err := st.History(context.Background(), "aws_vpc/vpc-1")
	if err != nil || len(history) != 1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

func TestScanRecordsChangeRemovalAndReturn(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	vpc, subnet := res("aws_vpc", "vpc-1"), res("aws_subnet", "subnet-1")
	mustRun(t, request(st, firstTime, netSource(vpc, subnet)))

	changed := vpc
	changed.Tags = map[string]string{"Name": "main"}
	second := mustRun(t, request(st, firstTime.Add(time.Hour), netSource(changed)))
	if strings.Join(second.Changed, ",") != "aws_vpc/vpc-1" || strings.Join(second.Removed, ",") != "aws_subnet/subnet-1" {
		t.Fatalf("second summary = %+v", second)
	}
	gone, err := st.Get(ctx, "aws_subnet/subnet-1")
	if err != nil || !gone.Removed || gone.Version.Reason != scan.ReasonRemoved || gone.Version.Source != inventory.SourcePoll {
		t.Fatalf("removed record = %+v, %v", gone, err)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_vpc/vpc-1" {
		t.Fatalf("current = %v", got)
	}

	third := mustRun(t, request(st, firstTime.Add(2*time.Hour), netSource(changed, subnet)))
	if strings.Join(third.Added, ",") != "aws_subnet/subnet-1" || third.Unchanged != 1 {
		t.Fatalf("third summary = %+v", third)
	}
	history, err := st.History(ctx, "aws_subnet/subnet-1")
	if err != nil || len(history) != 3 || history[2].Removed {
		t.Fatalf("subnet history = %+v, %v", history, err)
	}
}

func TestFailedSourceRecordsNoRemoval(t *testing.T) {
	st := openStore(t)
	vpc, bucket := res("aws_vpc", "vpc-1"), res("aws_s3_bucket", "logs")
	mustRun(t, request(st, firstTime, netSource(vpc), buckets(bucket)))

	broken := scan.Source{Name: "s3", Types: []string{"aws_s3_bucket"}, Read: failing(boom)}
	summary, err := scan.Run(context.Background(), request(st, firstTime.Add(time.Hour), netSource(), broken))
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "source s3") {
		t.Fatalf("error = %v", err)
	}
	if strings.Join(summary.Failed, ",") != "s3" || strings.Join(summary.Removed, ",") != "aws_vpc/vpc-1" {
		t.Fatalf("summary = %+v", summary)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_s3_bucket/logs" {
		t.Fatalf("current = %v", got)
	}
}

func TestSourceWithUnexpectedResourceFails(t *testing.T) {
	st := openStore(t)
	vpc := res("aws_vpc", "vpc-1")
	mustRun(t, request(st, firstTime, netSource(vpc)))
	other := res("aws_vpc", "vpc-2")
	other.Account = "999988887777"
	tests := []struct {
		name string
		src  scan.Source
		want error
	}{
		{"type", netSource(res("aws_s3_bucket", "logs")), scan.ErrUnexpectedType},
		{"scope", netSource(other), scan.ErrOutOfScope},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			summary, err := scan.Run(context.Background(), request(st, firstTime.Add(time.Hour), test.src))
			if !errors.Is(err, test.want) || len(summary.Removed) != 0 || len(summary.Added) != 0 {
				t.Fatalf("Run = %+v, %v", summary, err)
			}
		})
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_vpc/vpc-1" {
		t.Fatalf("current = %v", got)
	}
}

func TestRemovalStaysInScope(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	for _, r := range []inventory.Resource{
		{Type: "aws_vpc", ID: "vpc-other-account", Account: "999988887777", Region: region, Managed: inventory.StatusUnknown},
		{Type: "aws_vpc", ID: "vpc-other-region", Account: account, Region: "us-east-1", Managed: inventory.StatusUnknown},
		res("aws_vpc", "vpc-here"),
	} {
		if _, _, err := st.Put(ctx, inventory.Change{Resource: r, Author: "test", Reason: "seed", Source: inventory.SourcePoll}); err != nil {
			t.Fatal(err)
		}
	}
	summary := mustRun(t, request(st, firstTime, netSource()))
	if strings.Join(summary.Removed, ",") != "aws_vpc/vpc-here" {
		t.Fatalf("removed = %v", summary.Removed)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_vpc/vpc-other-account,aws_vpc/vpc-other-region" {
		t.Fatalf("current = %v", got)
	}
}

func TestMarkerFailureWritesNothing(t *testing.T) {
	st := openStore(t)
	req := request(st, firstTime, netSource(res("aws_vpc", "vpc-1")), scan.Source{Name: "s3", Types: []string{"aws_s3_bucket"}, Read: failing(errors.New("denied"))})
	req.Mark = func(context.Context, inventory.Inventory) (inventory.Inventory, error) {
		return inventory.Inventory{}, boom
	}
	summary, err := scan.Run(context.Background(), req)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %v", err)
	}
	if strings.Join(summary.Failed, ",") != "s3" || len(summary.Added) != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if got := ids(t, st); len(got) != 0 {
		t.Fatalf("current = %v", got)
	}
}

func TestScanUsesCurrentTime(t *testing.T) {
	st := openStore(t)
	start := time.Now().UTC()
	summary := mustRun(t, request(st, time.Time{}, netSource(res("aws_vpc", "vpc-1"))))
	if summary.Time.Before(start) || summary.Time.Location() != time.UTC {
		t.Fatalf("time = %v", summary.Time)
	}
}

func TestRunRejectsBadRequest(t *testing.T) {
	st := openStore(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	good := request(st, firstTime, netSource())
	tests := []struct {
		name string
		ctx  context.Context
		edit func(*scan.Request)
		want error
	}{
		{"nil context", nil, func(*scan.Request) {}, scan.ErrNilContext},
		{"done context", cancelled, func(*scan.Request) {}, context.Canceled},
		{"session", context.Background(), func(r *scan.Request) { r.Session = nil }, scan.ErrNilSession},
		{"store", context.Background(), func(r *scan.Request) { r.Store = nil }, scan.ErrNilStore},
		{"marker", context.Background(), func(r *scan.Request) { r.Mark = nil }, scan.ErrNilMarker},
		{"account", context.Background(), func(r *scan.Request) { r.Scope.Account = "" }, scan.ErrEmptyScope},
		{"region", context.Background(), func(r *scan.Request) { r.Scope.Region = "" }, scan.ErrEmptyScope},
		{"reader", context.Background(), func(r *scan.Request) { r.Sources = []scan.Source{{Name: "x", Types: []string{"t"}}} }, scan.ErrNilDiscoverer},
		{"types", context.Background(), func(r *scan.Request) { r.Sources = []scan.Source{{Name: "x", Read: fixed()}} }, scan.ErrNoTypes},
		{"duplicate", context.Background(), func(r *scan.Request) { r.Sources = []scan.Source{netSource(), netSource()} }, scan.ErrDuplicateType},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := good
			test.edit(&req)
			if _, err := scan.Run(test.ctx, req); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

// faultStore wraps a FileStore and fails one kind of call.
type faultStore struct {
	*inventory.FileStore
	list, put, remove error
	putCalls          int
	cancel            context.CancelFunc
	cancelAfterPuts   int
}

func (f *faultStore) List(ctx context.Context, status inventory.ManagedStatus) ([]inventory.Record, error) {
	if f.list != nil {
		return nil, f.list
	}
	return f.FileStore.List(ctx, status)
}

func (f *faultStore) Put(ctx context.Context, change inventory.Change) (inventory.Record, bool, error) {
	f.putCalls++
	if f.cancel != nil && f.putCalls == f.cancelAfterPuts {
		f.cancel()
	}
	if f.put != nil {
		return inventory.Record{}, false, f.put
	}
	return f.FileStore.Put(ctx, change)
}

func (f *faultStore) Remove(ctx context.Context, removal inventory.Removal) (inventory.Record, bool, error) {
	if f.remove != nil {
		return inventory.Record{}, false, f.remove
	}
	return f.FileStore.Remove(ctx, removal)
}

func TestStoreErrors(t *testing.T) {
	st := openStore(t)
	mustRun(t, request(st, firstTime, netSource(res("aws_vpc", "vpc-1"))))

	if _, err := scan.Run(context.Background(), request(&faultStore{FileStore: st, list: boom}, firstTime, netSource())); !errors.Is(err, boom) {
		t.Fatalf("list error = %v", err)
	}

	summary, err := scan.Run(context.Background(), request(&faultStore{FileStore: st, put: boom}, firstTime, netSource(res("aws_vpc", "vpc-1"), res("aws_vpc", "vpc-2"), res("aws_vpc", ""))))
	if !errors.Is(err, boom) || !errors.Is(err, inventory.ErrMissingID) || len(summary.Added) != 0 {
		t.Fatalf("put error = %+v, %v", summary, err)
	}

	summary, err = scan.Run(context.Background(), request(&faultStore{FileStore: st, remove: boom}, firstTime, netSource()))
	if !errors.Is(err, boom) || len(summary.Removed) != 0 {
		t.Fatalf("remove error = %+v, %v", summary, err)
	}
	if got := ids(t, st); strings.Join(got, ",") != "aws_vpc/vpc-1" {
		t.Fatalf("current = %v", got)
	}
}

// TestRemoveOfRemovedResourceIsNotCounted covers a store that already has the removal.
// A different process can record the removal between List and Remove.
func TestRemoveOfRemovedResourceIsNotCounted(t *testing.T) {
	st := openStore(t)
	mustRun(t, request(st, firstTime, netSource(res("aws_vpc", "vpc-1"))))
	racing := &raceStore{FileStore: st}
	summary := mustRun(t, request(racing, firstTime.Add(time.Hour), netSource()))
	if len(summary.Removed) != 0 {
		t.Fatalf("removed = %v", summary.Removed)
	}
}

type raceStore struct{ *inventory.FileStore }

func (r *raceStore) Remove(ctx context.Context, removal inventory.Removal) (inventory.Record, bool, error) {
	if _, _, err := r.FileStore.Remove(ctx, removal); err != nil {
		return inventory.Record{}, false, err
	}
	return r.FileStore.Remove(ctx, removal)
}

func TestCancelStopsTheScan(t *testing.T) {
	t.Run("during read", func(t *testing.T) {
		st := openStore(t)
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		cancelling := scan.Source{Name: "network", Types: []string{"aws_vpc"}, Read: func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			calls++
			cancel()
			return []inventory.Resource{res("aws_vpc", "vpc-1")}, nil
		}}
		_, err := scan.Run(ctx, request(st, firstTime, cancelling, buckets(res("aws_s3_bucket", "logs"))))
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("Run = %v, calls %d", err, calls)
		}
		if got := ids(t, st); len(got) != 0 {
			t.Fatalf("current = %v", got)
		}
	})
	t.Run("during writes", func(t *testing.T) {
		st := openStore(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fault := &faultStore{FileStore: st, cancel: cancel, cancelAfterPuts: 1}
		_, err := scan.Run(ctx, request(fault, firstTime, netSource(res("aws_vpc", "vpc-1"), res("aws_vpc", "vpc-2"))))
		if !errors.Is(err, context.Canceled) || fault.putCalls != 1 {
			t.Fatalf("Run = %v, puts %d", err, fault.putCalls)
		}
	})
	t.Run("before removals", func(t *testing.T) {
		st := openStore(t)
		mustRun(t, request(st, firstTime, netSource(res("aws_vpc", "vpc-1"))))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fault := &faultStore{FileStore: st, cancel: cancel, cancelAfterPuts: 1}
		_, err := scan.Run(ctx, request(fault, firstTime.Add(time.Hour), netSource(res("aws_vpc", "vpc-2"))))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
		if got := ids(t, st); !slices.Contains(got, "aws_vpc/vpc-1") {
			t.Fatalf("a cancelled scan recorded a removal: %v", got)
		}
	})
}

func TestAsDiscoverer(t *testing.T) {
	if _, err := scan.AsDiscoverer(nil)(context.Background(), nil); !errors.Is(err, scan.ErrNilDiscoverer) {
		t.Fatalf("nil discoverer error = %v", err)
	}
	_, err := scan.AsDiscoverer(func(context.Context, *awsread.Session) (inventory.Inventory, error) {
		return inventory.Inventory{}, boom
	})(context.Background(), nil)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v", err)
	}
	got, err := scan.AsDiscoverer(func(context.Context, *awsread.Session) (inventory.Inventory, error) {
		return inventory.Inventory{Resources: []inventory.Resource{res("aws_vpc", "vpc-1")}}, nil
	})(context.Background(), nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestDefaultSourcesOwnEachTypeOnce(t *testing.T) {
	seen := map[string]string{}
	for _, src := range scan.DefaultSources() {
		if src.Name == "" || src.Read == nil || len(src.Types) == 0 {
			t.Fatalf("source = %+v", src)
		}
		for _, typ := range src.Types {
			if other, ok := seen[typ]; ok {
				t.Fatalf("%s is owned by %s and %s", typ, other, src.Name)
			}
			seen[typ] = src.Name
		}
	}
	if len(seen) != 17 {
		t.Fatalf("types = %d, want 17", len(seen))
	}
}
