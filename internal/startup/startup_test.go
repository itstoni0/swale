package startup_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/startup"
)

const account = "111122223333"

func TestLoadSummary(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	session := &awsread.Session{}
	vpcA := resource("aws_vpc", "vpc-0a1b2c3d")
	vpcB := resource("aws_vpc", "vpc-0b1b2c3d")
	bucket := resource("aws_s3_bucket", "swale-bucket")
	var gotSession *awsread.Session

	first, err := startup.Load(ctx, session, store, []startup.Discoverer{
		func(_ context.Context, sess *awsread.Session) ([]inventory.Resource, error) {
			gotSession = sess
			return []inventory.Resource{vpcA, vpcB}, nil
		},
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return nil, nil
		},
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return []inventory.Resource{bucket}, nil
		},
	})
	if err != nil {
		t.Fatalf("Load: unexpected error: %v", err)
	}
	if gotSession != session {
		t.Fatal("Load did not pass the session to the discoverer")
	}
	if first.NewVersions != 3 || first.Unchanged != 0 {
		t.Fatalf("first summary new %d unchanged %d, want 3 and 0", first.NewVersions, first.Unchanged)
	}
	if first.CountByType["aws_vpc"] != 2 || first.CountByType["aws_s3_bucket"] != 1 {
		t.Fatalf("first counts %#v", first.CountByType)
	}
	rec := mustGet(t, ctx, store, vpcA)
	if rec.Version.Number != 1 {
		t.Fatalf("version %d, want 1", rec.Version.Number)
	}
	if rec.Version.Author != "swale" || startup.Author != "swale" {
		t.Fatalf("author %q", rec.Version.Author)
	}
	if rec.Version.Reason != "startup discovery" || startup.Reason != "startup discovery" {
		t.Fatalf("reason %q", rec.Version.Reason)
	}
	if rec.Version.Source != "startup-discovery" {
		t.Fatalf("source %q", rec.Version.Source)
	}
	if rec.Version.Time.IsZero() || rec.Version.Time.Location() != time.UTC {
		t.Fatalf("time %v", rec.Version.Time)
	}

	second, err := startup.Load(ctx, session, store, []startup.Discoverer{
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return []inventory.Resource{vpcA, vpcB, bucket}, nil
		},
	})
	if err != nil {
		t.Fatalf("second Load: unexpected error: %v", err)
	}
	if second.NewVersions != 0 || second.Unchanged != 3 {
		t.Fatalf("second summary new %d unchanged %d, want 0 and 3", second.NewVersions, second.Unchanged)
	}
	if second.CountByType["aws_vpc"] != 2 || second.CountByType["aws_s3_bucket"] != 1 {
		t.Fatalf("second counts %#v", second.CountByType)
	}
	history, err := store.History(ctx, rec.ID)
	if err != nil {
		t.Fatalf("History: unexpected error: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history length %d, want 1", len(history))
	}

	changed := bucket
	changed.Attributes = map[string]string{"versioning": "Enabled"}
	third, err := startup.Load(ctx, session, store, []startup.Discoverer{
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return []inventory.Resource{vpcA, vpcB, changed}, nil
		},
	})
	if err != nil {
		t.Fatalf("third Load: unexpected error: %v", err)
	}
	if third.NewVersions != 1 || third.Unchanged != 2 {
		t.Fatalf("third summary new %d unchanged %d, want 1 and 2", third.NewVersions, third.Unchanged)
	}
	if third.CountByType["aws_vpc"] != 2 || third.CountByType["aws_s3_bucket"] != 1 {
		t.Fatalf("third counts %#v", third.CountByType)
	}
}

func TestLoadContinuesAfterDiscovererError(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	vpc := resource("aws_vpc", "vpc-0a1b2c3d")
	skipped := resource("aws_s3_bucket", "swale-skipped")
	role := resource("aws_iam_role", "swale-role")
	boom := errors.New("s3 failed")
	calls := 0
	summary, err := startup.Load(ctx, &awsread.Session{}, store, []startup.Discoverer{
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			calls++
			return []inventory.Resource{vpc}, nil
		},
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			calls++
			return []inventory.Resource{skipped}, boom
		},
		nil,
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			calls++
			return []inventory.Resource{role}, nil
		},
	})
	if !errors.Is(err, boom) || !errors.Is(err, startup.ErrNilDiscoverer) {
		t.Fatalf("Load error %v", err)
	}
	text := err.Error()
	if !strings.Contains(text, "discoverer 2:") || !strings.Contains(text, "discoverer 3:") {
		t.Fatalf("error text %q", text)
	}
	if calls != 3 {
		t.Fatalf("calls %d, want 3", calls)
	}
	if summary.NewVersions != 2 || summary.Unchanged != 0 {
		t.Fatalf("summary new %d unchanged %d, want 2 and 0", summary.NewVersions, summary.Unchanged)
	}
	if summary.CountByType["aws_vpc"] != 1 || summary.CountByType["aws_iam_role"] != 1 {
		t.Fatalf("counts %#v", summary.CountByType)
	}
	if _, ok := summary.CountByType["aws_s3_bucket"]; ok {
		t.Fatalf("failed discoverer added a count: %#v", summary.CountByType)
	}
	mustGet(t, ctx, store, vpc)
	mustGet(t, ctx, store, role)
	if _, err := store.Get(ctx, mustID(t, skipped)); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("skipped resource error %v, want not found", err)
	}
}

func TestLoadContinuesAfterPutError(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	bad := resource("aws_vpc", "vpc-bad")
	bad.Managed = ""
	good := resource("aws_subnet", "subnet-1")
	summary, err := startup.Load(ctx, &awsread.Session{}, store, []startup.Discoverer{
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			return []inventory.Resource{bad, good}, nil
		},
	})
	if !errors.Is(err, inventory.ErrInvalidStatus) {
		t.Fatalf("Load error %v", err)
	}
	if !strings.Contains(err.Error(), "put aws_vpc/vpc-bad:") {
		t.Fatalf("error text %q", err.Error())
	}
	if summary.NewVersions != 1 || summary.Unchanged != 0 {
		t.Fatalf("summary new %d unchanged %d, want 1 and 0", summary.NewVersions, summary.Unchanged)
	}
	if summary.CountByType["aws_subnet"] != 1 || summary.CountByType["aws_vpc"] != 0 {
		t.Fatalf("counts %#v", summary.CountByType)
	}
	mustGet(t, ctx, store, good)
}

func TestLoadRejectsBadArguments(t *testing.T) {
	store := openStore(t)
	session := &awsread.Session{}
	ctx := context.Background()
	discoverers := []startup.Discoverer{
		func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
			t.Fatal("discoverer ran")
			return nil, nil
		},
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	tests := []struct {
		name    string
		ctx     context.Context
		session *awsread.Session
		store   inventory.Store
		want    error
	}{
		{name: "nil context", session: session, store: store, want: startup.ErrNilContext},
		{name: "canceled context", ctx: canceled, session: session, store: store, want: context.Canceled},
		{name: "nil session", ctx: ctx, store: store, want: startup.ErrNilSession},
		{name: "nil store", ctx: ctx, session: session, want: startup.ErrNilStore},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			summary, err := startup.Load(test.ctx, test.session, test.store, discoverers)
			if !errors.Is(err, test.want) {
				t.Fatalf("Load error %v, want %v", err, test.want)
			}
			if summary.CountByType != nil || summary.NewVersions != 0 || summary.Unchanged != 0 {
				t.Fatalf("summary %#v, want zero", summary)
			}
		})
	}

	summary, err := startup.Load(ctx, session, store, nil)
	if err != nil {
		t.Fatalf("empty list: unexpected error: %v", err)
	}
	if summary.NewVersions != 0 || summary.Unchanged != 0 || len(summary.CountByType) != 0 {
		t.Fatalf("empty summary %#v", summary)
	}
}

func TestLoadStopsWhenContextEnds(t *testing.T) {
	store := openStore(t)
	session := &awsread.Session{}

	t.Run("before the next discoverer", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		second := false
		summary, err := startup.Load(ctx, session, store, []startup.Discoverer{
			func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
				cancel()
				return nil, nil
			},
			func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
				second = true
				return []inventory.Resource{resource("aws_vpc", "vpc-late")}, nil
			},
		})
		if second {
			t.Fatal("second discoverer ran")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Load error %v", err)
		}
		if summary.NewVersions != 0 || summary.Unchanged != 0 {
			t.Fatalf("summary %#v", summary)
		}
	})

	t.Run("before the next resource", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		second := false
		summary, err := startup.Load(ctx, session, store, []startup.Discoverer{
			func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
				cancel()
				return []inventory.Resource{
					resource("aws_vpc", "vpc-stop"),
					resource("aws_subnet", "subnet-stop"),
				}, nil
			},
			func(context.Context, *awsread.Session) ([]inventory.Resource, error) {
				second = true
				return nil, nil
			},
		})
		if second {
			t.Fatal("second discoverer ran")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Load error %v", err)
		}
		if summary.NewVersions != 0 {
			t.Fatalf("summary %#v", summary)
		}
		if _, err := store.Get(context.Background(), mustID(t, resource("aws_vpc", "vpc-stop"))); !errors.Is(err, inventory.ErrNotFound) {
			t.Fatalf("stopped resource error %v, want not found", err)
		}
	})
}

func TestAsDiscoverer(t *testing.T) {
	_, err := startup.AsDiscoverer(nil)(context.Background(), nil)
	if !errors.Is(err, startup.ErrNilDiscoverer) {
		t.Fatalf("nil discover error %v", err)
	}

	sentinel := errors.New("read failed")
	_, err = startup.AsDiscoverer(func(context.Context, *awsread.Session) (inventory.Inventory, error) {
		return inventory.Inventory{Resources: []inventory.Resource{resource("aws_vpc", "vpc-skip")}}, sentinel
	})(context.Background(), nil)
	if !errors.Is(err, sentinel) {
		t.Fatalf("discover error %v", err)
	}

	want := resource("aws_vpc", "vpc-1")
	got, err := startup.AsDiscoverer(func(context.Context, *awsread.Session) (inventory.Inventory, error) {
		return inventory.Inventory{Resources: []inventory.Resource{want}}, nil
	})(context.Background(), nil)
	if err != nil {
		t.Fatalf("AsDiscoverer: unexpected error: %v", err)
	}
	if len(got) != 1 || got[0].ID != want.ID || got[0].Type != want.Type {
		t.Fatalf("resources %#v", got)
	}

	got, err = startup.AsDiscoverer(func(context.Context, *awsread.Session) (inventory.Inventory, error) {
		return inventory.Inventory{}, nil
	})(context.Background(), nil)
	if err != nil {
		t.Fatalf("empty inventory: unexpected error: %v", err)
	}
	if got != nil {
		t.Fatalf("resources %#v, want nil", got)
	}
}

func TestDefaultDiscoverers(t *testing.T) {
	list := startup.DefaultDiscoverers()
	if len(list) != 6 {
		t.Fatalf("discoverers %d, want 6", len(list))
	}
	wants := []string{
		"discover network",
		"discover buckets",
		"discover roles",
		"discover ecs",
		"discover load balancers",
		"discover databases",
	}
	for i, discover := range list {
		if discover == nil {
			t.Fatalf("discoverer %d is nil", i+1)
		}
		resources, err := discover(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), wants[i]) {
			t.Fatalf("discoverer %d error %v, want %q", i+1, err, wants[i])
		}
		if resources != nil {
			t.Fatalf("discoverer %d resources %#v", i+1, resources)
		}
	}
}

func openStore(t *testing.T) *inventory.FileStore {
	t.Helper()
	store, err := inventory.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	return store
}

func resource(resType, id string) inventory.Resource {
	return inventory.Resource{
		Type:    resType,
		ID:      id,
		Account: account,
		Region:  "us-east-1",
		Managed: inventory.StatusUnknown,
	}
}

func mustGet(t *testing.T, ctx context.Context, store inventory.Store, res inventory.Resource) inventory.Record {
	t.Helper()
	rec, err := store.Get(ctx, mustID(t, res))
	if err != nil {
		t.Fatalf("Get %s: unexpected error: %v", res.ID, err)
	}
	if rec.Resource.ID != res.ID || rec.Resource.Type != res.Type {
		t.Fatalf("record %#v", rec.Resource)
	}
	return rec
}

func mustID(t *testing.T, res inventory.Resource) string {
	t.Helper()
	id, err := inventory.ResourceID(res)
	if err != nil {
		t.Fatalf("ResourceID: unexpected error: %v", err)
	}
	return id
}
