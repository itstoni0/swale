// Package gcp discovers a Google Cloud project, its enabled services, its API keys, and its IAM resources.
// Each Discover function reads one part, so that a failure of one part does not hide the others.
// The package reads through a gcpread session and makes no write call.
package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/inventory"
)

// These resource types match the Terraform resource types.
const (
	TypeProject = "google_project"
	TypeService = "google_project_service"
)

// RelationMemberOf links a resource to its project.
const RelationMemberOf = "member_of"

// These errors tell why Discover failed.
var (
	ErrNilSession = errors.New("session is nil")
	ErrProject    = errors.New("the answer is for a different project")
	ErrService    = errors.New("the answer holds a service that is not valid")
)

// project is the part of the Resource Manager answer that Discover uses.
type project struct {
	Name        string            `json:"name"`
	ProjectID   string            `json:"projectId"`
	Parent      string            `json:"parent"`
	State       string            `json:"state"`
	DisplayName string            `json:"displayName"`
	CreateTime  string            `json:"createTime"`
	Labels      map[string]string `json:"labels"`
}

// service is the part of a Service Usage item that Discover uses.
type service struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// ProjectID returns the inventory ID of a project.
// The ID is the ID in Terraform state.
func ProjectID(id string) string { return "projects/" + id }

// ProjectLink returns the link from a resource to its project.
func ProjectLink(id string) inventory.Link {
	return inventory.Link{Relation: RelationMemberOf, TargetType: TypeProject, TargetID: ProjectID(id)}
}

// Discover reads the project of the session and its enabled services.
// Discover returns no resource when a call fails.
func Discover(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover project: %w", ErrNilSession)
	}
	id := session.Project()
	var p project
	err := session.Read(ctx, gcpread.Call{Method: http.MethodGet, Host: gcpread.HostResourceManager, Path: "/v3/projects/" + id}, &p)
	if err != nil {
		return nil, fmt.Errorf("discover project: %w", err)
	}
	number, ok := strings.CutPrefix(p.Name, "projects/")
	if p.ProjectID != id || !ok || number == "" {
		return nil, fmt.Errorf("discover project: %w", ErrProject)
	}
	services, err := gcpread.List[service](ctx, session, gcpread.Call{
		Method: http.MethodGet,
		Host:   gcpread.HostServiceUsage,
		Path:   "/v1/projects/" + id + "/services",
		Query:  url.Values{"filter": {"state:ENABLED"}, "pageSize": {"200"}},
	}, "services")
	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}
	out := []inventory.Resource{{
		Type:    TypeProject,
		ID:      ProjectID(id),
		Account: id,
		Managed: inventory.StatusUnknown,
		Tags:    p.Labels,
		Attributes: map[string]string{
			"project_id":  id,
			"number":      number,
			"name":        p.DisplayName,
			"parent":      p.Parent,
			"state":       p.State,
			"create_time": p.CreateTime,
		},
	}}
	for _, svc := range services {
		if svc.State != "ENABLED" {
			continue
		}
		name, err := serviceName(svc.Name, id, number)
		if err != nil {
			return nil, fmt.Errorf("discover services: %w", err)
		}
		out = append(out, inventory.Resource{
			Type:       TypeService,
			ID:         id + "/" + name,
			Account:    id,
			Managed:    inventory.StatusUnknown,
			Attributes: map[string]string{"project": id, "service": name},
			Links:      []inventory.Link{ProjectLink(id)},
		})
	}
	return out, nil
}

// serviceName returns the service in a name such as projects/123/services/run.googleapis.com.
// The second part must be the number or the ID of the project.
func serviceName(name, id, number string) (string, error) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "projects" || parts[2] != "services" || parts[3] == "" {
		return "", fmt.Errorf("%w: %q", ErrService, name)
	}
	if parts[1] != number && parts[1] != id {
		return "", fmt.Errorf("%w: %q", ErrProject, name)
	}
	return parts[3], nil
}
