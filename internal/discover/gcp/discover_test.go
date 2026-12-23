package gcp_test

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/discover/gcp"
	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/gcpread/gcptest"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	project     = "sample-project"
	projectJSON = `{"name":"projects/123456789012","projectId":"sample-project","parent":"folders/42","state":"ACTIVE","displayName":"Sample","createTime":"2026-01-02T03:04:05Z","updateTime":"2026-02-02T03:04:05Z","etag":"x","labels":{"env":"test"}}`
)

// discover runs Discover against fixed answers.
// services gives the answer for each page token.
func discover(t *testing.T, projectAnswer string, services map[string]string) ([]inventory.Resource, error) {
	t.Helper()
	send := func(w http.ResponseWriter, answer string) {
		if answer == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, answer)
	}
	session, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == gcpread.HostResourceManager {
			send(w, projectAnswer)
			return
		}
		if q := r.URL.Query(); q.Get("filter") != "state:ENABLED" || q.Get("pageSize") != "200" {
			t.Errorf("query = %v", q)
		}
		send(w, services[r.URL.Query().Get("pageToken")])
	}))})
	if err != nil {
		t.Fatal(err)
	}
	return gcp.Discover(t.Context(), session)
}

func serviceResource(name string) inventory.Resource {
	return inventory.Resource{
		Type: "google_project_service", ID: "sample-project/" + name, Account: project, Managed: inventory.StatusUnknown,
		Attributes: map[string]string{"project": project, "service": name},
		Links:      []inventory.Link{{Relation: "member_of", TargetType: "google_project", TargetID: "projects/sample-project"}},
	}
}

func TestDiscover(t *testing.T) {
	got, err := discover(t, projectJSON, map[string]string{
		"":   `{"services":[{"name":"projects/123456789012/services/run.googleapis.com","state":"ENABLED"},{"name":"projects/123456789012/services/old.googleapis.com","state":"DISABLED"}],"nextPageToken":"p2"}`,
		"p2": `{"services":[{"name":"projects/sample-project/services/iam.googleapis.com","state":"ENABLED"}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []inventory.Resource{
		{
			Type: "google_project", ID: "projects/sample-project", Account: project, Managed: inventory.StatusUnknown,
			Tags: map[string]string{"env": "test"},
			Attributes: map[string]string{
				"project_id": project, "number": "123456789012", "name": "Sample", "parent": "folders/42",
				"state": "ACTIVE", "create_time": "2026-01-02T03:04:05Z",
			},
		},
		serviceResource("run.googleapis.com"),
		serviceResource("iam.googleapis.com"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Discover = %+v", got)
	}
}

func TestDiscoverFailures(t *testing.T) {
	page := func(name string) map[string]string {
		return map[string]string{"": `{"services":[{"name":"` + name + `","state":"ENABLED"}]}`}
	}
	tests := []struct {
		name, project string
		services      map[string]string
		want          error
		text          string
	}{
		{"project call", "", nil, nil, "discover project"},
		{"other project", strings.Replace(projectJSON, project, "other-project", 1), nil, gcp.ErrProject, "discover project"},
		{"no number", `{"projectId":"sample-project","name":"projects/"}`, nil, gcp.ErrProject, "discover project"},
		{"bad name", `{"projectId":"sample-project","name":"123"}`, nil, gcp.ErrProject, "discover project"},
		{"services call", projectJSON, nil, nil, "discover services"},
		{"second page", projectJSON, map[string]string{"": `{"nextPageToken":"p2"}`}, nil, "discover services"},
		{"service of other project", projectJSON, page("projects/999/services/run.googleapis.com"), gcp.ErrProject, "discover services"},
		{"short service name", projectJSON, page("run.googleapis.com"), gcp.ErrService, "discover services"},
		{"empty service name", projectJSON, page("projects/123456789012/services/"), gcp.ErrService, "discover services"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := discover(t, test.project, test.services)
			if err == nil || got != nil || !strings.Contains(err.Error(), test.text) || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("Discover = %v, %v", got, err)
			}
		})
	}
	if _, err := gcp.Discover(t.Context(), nil); !errors.Is(err, gcp.ErrNilSession) {
		t.Fatalf("nil session = %v", err)
	}
}
