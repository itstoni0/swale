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

const gcpProject = "sample-project"

// gcpService returns an enabled service of a project.
func gcpService(project, name string) inventory.Resource {
	return inventory.Resource{Type: "google_project_service", ID: project + "/" + name, Account: project, Managed: inventory.StatusUnknown}
}

// gcpRequest returns a scan of project with the real type lists of the source and a fixed reader.
func gcpRequest(st inventory.Store, project string, when time.Time, read scan.Discoverer) scan.Request {
	sources := scan.GCPSources(nil)[:1]
	sources[0].Read = read
	req := request(st, when, sources...)
	req.Scope = scan.Scope{Account: project}
	return req
}

func TestGCPSourcesAreGlobal(t *testing.T) {
	seen := map[string]bool{}
	for _, src := range scan.GCPSources(nil) {
		if src.Name == "" || src.Read == nil || len(src.Types) == 0 || !slices.Equal(src.Types, src.Global) {
			t.Fatalf("source = %+v", src)
		}
		for _, typ := range src.Types {
			if seen[typ] || !strings.HasPrefix(typ, "google_") {
				t.Fatalf("type %s is not a Google Cloud type or has two sources", typ)
			}
			seen[typ] = true
		}
		if _, err := src.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "session is nil") {
			t.Fatalf("source %s with no session = %v", src.Name, err)
		}
	}
}

// TestGCPRemovalStaysInTheProject scans one project in a store that also holds an AWS account and another project.
func TestGCPRemovalStaysInTheProject(t *testing.T) {
	st := openStore(t)
	mustRun(t, request(st, firstTime, netSource(res("aws_vpc", "vpc-1"))))
	mustRun(t, gcpRequest(st, "other-project", firstTime, fixed(gcpService("other-project", "run"))))
	mustRun(t, gcpRequest(st, gcpProject, firstTime, fixed(gcpService(gcpProject, "run"), gcpService(gcpProject, "iam"))))

	summary := mustRun(t, gcpRequest(st, gcpProject, firstTime.Add(time.Hour), fixed(gcpService(gcpProject, "iam"))))
	if strings.Join(summary.Removed, ",") != "google_project_service/sample-project/run" || summary.Unchanged != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	// An AWS scan does not remove a Google Cloud resource.
	mustRun(t, request(st, firstTime.Add(2*time.Hour), netSource(res("aws_vpc", "vpc-1"))))
	want := "aws_vpc/vpc-1,google_project_service/other-project/run,google_project_service/sample-project/iam"
	if got := strings.Join(ids(t, st), ","); got != want {
		t.Fatalf("current = %s", got)
	}
}

func TestGCPFailedSourceRecordsNoRemoval(t *testing.T) {
	st := openStore(t)
	mustRun(t, gcpRequest(st, gcpProject, firstTime, fixed(gcpService(gcpProject, "run"))))
	for _, read := range []scan.Discoverer{failing(boom), fixed(gcpService("other-project", "run"))} {
		summary, err := scan.Run(context.Background(), gcpRequest(st, gcpProject, firstTime.Add(time.Hour), read))
		if err == nil || strings.Join(summary.Failed, ",") != "project" || len(summary.Removed)+len(summary.Added) != 0 {
			t.Fatalf("Run = %+v, %v", summary, err)
		}
	}
	if got := strings.Join(ids(t, st), ","); got != "google_project_service/sample-project/run" {
		t.Fatalf("current = %s", got)
	}
}

// TestGCPTypeMustBeGlobal makes sure that a new source cannot leave a type out of its Global list.
func TestGCPTypeMustBeGlobal(t *testing.T) {
	req := gcpRequest(openStore(t), gcpProject, firstTime, fixed())
	req.Sources[0].Global = req.Sources[0].Global[:1]
	if _, err := scan.Run(context.Background(), req); !errors.Is(err, scan.ErrEmptyScope) || !strings.Contains(err.Error(), "google_project_service") {
		t.Fatalf("error = %v", err)
	}
}

// Read must name a type only when each of its resources is in the store.
func TestReadNamesTheTypesOfACompleteRead(t *testing.T) {
	bad := errors.New("no mark")
	gone, kept := res("aws_vpc", "gone"), res("aws_vpc", "kept")
	tests := []struct {
		name  string
		store faultStore
		mark  scan.Marker
		read  scan.Discoverer
		want  []string
	}{
		{name: "complete", want: []string{"aws_s3_bucket", "aws_subnet", "aws_vpc"}},
		{name: "source failed", read: failing(boom), want: []string{"aws_s3_bucket"}},
		{name: "put failed", store: faultStore{put: boom}, want: []string{"aws_s3_bucket", "aws_subnet"}},
		{name: "remove failed", store: faultStore{remove: boom}, want: []string{"aws_s3_bucket", "aws_subnet"}},
		{name: "resource without an ID", read: fixed(kept, res("aws_vpc", "")), want: []string{"aws_s3_bucket", "aws_subnet"}},
		{name: "mark failed", mark: func(context.Context, inventory.Inventory) (inventory.Inventory, error) {
			return inventory.Inventory{}, bad
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := openStore(t)
			mustRun(t, request(st, firstTime, netSource(gone, kept), buckets()))
			tc.store.FileStore = st
			changed := kept
			changed.Tags = map[string]string{"name": "new"}
			net := netSource(changed)
			if tc.read != nil {
				net.Read = tc.read
			}
			req := request(&tc.store, firstTime.Add(time.Hour), net, buckets())
			if tc.mark != nil {
				req.Mark = tc.mark
			}
			summary, _ := scan.Run(t.Context(), req)
			if !slices.Equal(summary.Read, tc.want) || summary.Scope != scope {
				t.Fatalf("read = %v in %v, want %v", summary.Read, summary.Scope, tc.want)
			}
		})
	}
}
