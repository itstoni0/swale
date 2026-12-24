// Package firebase discovers the Firebase project, the Android apps, and the Apple apps of a Google Cloud project.
// The package reads through a gcpread session and makes no write call.
package firebase

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/discover/gcp"
	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/inventory"
)

// These resource types match the Terraform resource types.
const (
	TypeProject    = "google_firebase_project"
	TypeAndroidApp = "google_firebase_android_app"
	TypeAppleApp   = "google_firebase_apple_app"
)

// ErrApp tells that the answer holds an app that is not valid.
var ErrApp = errors.New("the answer holds an app that is not valid")

// project is the part of a Firebase project that Discover uses.
type project struct {
	ProjectID     string `json:"projectId"`
	ProjectNumber string `json:"projectNumber"`
	DisplayName   string `json:"displayName"`
	State         string `json:"state"`
}

// app is the part of an Android app or of an Apple app that Discover uses.
type app struct {
	Name         string   `json:"name"`
	AppID        string   `json:"appId"`
	DisplayName  string   `json:"displayName"`
	State        string   `json:"state"`
	APIKeyID     string   `json:"apiKeyId"`
	PackageName  string   `json:"packageName"`
	SHA1Hashes   []string `json:"sha1Hashes"`
	SHA256Hashes []string `json:"sha256Hashes"`
	BundleID     string   `json:"bundleId"`
	AppStoreID   string   `json:"appStoreId"`
	TeamID       string   `json:"teamId"`
}

// Discover reads the Firebase project of the session and its apps.
// An app names its API key by UID, so Discover also reads the list of API keys.
// When the API Keys API refuses that call, an app has no link to its key and keeps the UID.
// Discover returns no resource when a different call fails.
func Discover(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover firebase: %w", gcp.ErrNilSession)
	}
	id := session.Project()
	path := "/v1beta1/" + gcp.ProjectID(id)
	var p project
	if err := session.Read(ctx, gcpread.Call{Method: http.MethodGet, Host: gcpread.HostFirebase, Path: path}, &p); err != nil {
		return nil, fmt.Errorf("discover firebase project: %w", err)
	}
	if p.ProjectID != id {
		return nil, fmt.Errorf("discover firebase project: %w", gcp.ErrProject)
	}
	out := []inventory.Resource{{
		Type:    TypeProject,
		ID:      gcp.ProjectID(id),
		Account: id,
		Managed: inventory.StatusUnknown,
		Attributes: map[string]string{
			"project_id":   id,
			"number":       p.ProjectNumber,
			"display_name": p.DisplayName,
			"state":        p.State,
		},
		Links: []inventory.Link{gcp.ProjectLink(id)},
	}}
	for _, kind := range []struct{ typ, collection string }{{TypeAndroidApp, "androidApps"}, {TypeAppleApp, "iosApps"}} {
		apps, err := gcpread.List[app](ctx, session, gcpread.Call{
			Method: http.MethodGet, Host: gcpread.HostFirebase, Path: path + "/" + kind.collection, Query: url.Values{"pageSize": {"100"}},
		}, "apps")
		if err != nil {
			return nil, fmt.Errorf("discover firebase apps: %w", err)
		}
		for _, a := range apps {
			if a.State == "DELETED" {
				continue
			}
			if a.AppID == "" || a.Name != gcp.ProjectID(id)+"/"+kind.collection+"/"+a.AppID {
				return nil, fmt.Errorf("discover firebase apps: %w: %q", ErrApp, a.Name)
			}
			out = append(out, resource(kind.typ, id, a))
		}
	}
	if err := linkKeys(ctx, session, out); err != nil {
		return nil, fmt.Errorf("discover firebase apps: %w", err)
	}
	return out, nil
}

// resource returns the inventory resource of one app.
func resource(typ, id string, a app) inventory.Resource {
	attributes := map[string]string{
		"app_id":       a.AppID,
		"display_name": a.DisplayName,
		"state":        a.State,
		"api_key_id":   a.APIKeyID,
	}
	if typ == TypeAndroidApp {
		attributes["package_name"] = a.PackageName
		attributes["sha1_hashes"] = joinSorted(a.SHA1Hashes)
		attributes["sha256_hashes"] = joinSorted(a.SHA256Hashes)
	} else {
		attributes["bundle_id"] = a.BundleID
		attributes["app_store_id"] = a.AppStoreID
		attributes["team_id"] = a.TeamID
	}
	return inventory.Resource{
		Type:       typ,
		ID:         a.Name,
		Account:    id,
		Managed:    inventory.StatusUnknown,
		Attributes: attributes,
		Links:      []inventory.Link{gcp.ProjectLink(id)},
	}
}

// joinSorted joins hashes in a stable order.
func joinSorted(hashes []string) string {
	hashes = slices.Clone(hashes)
	slices.Sort(hashes)
	return strings.Join(hashes, ",")
}

// linkKeys adds to each app the link to its API key.
// A refused call is a stable state, so the apps stay in the inventory without the links.
// A different failure can end soon, so linkKeys returns it and the scan keeps the stored apps.
func linkKeys(ctx context.Context, session *gcpread.Session, apps []inventory.Resource) error {
	if !slices.ContainsFunc(apps, func(res inventory.Resource) bool { return res.Attributes["api_key_id"] != "" }) {
		return nil
	}
	keys, err := gcp.DiscoverAPIKeys(ctx, session)
	var refused *gcpread.APIError
	if errors.As(err, &refused) && refused.Code == http.StatusForbidden {
		return nil
	}
	if err != nil {
		return err
	}
	for i := range apps {
		uid := apps[i].Attributes["api_key_id"]
		for _, key := range keys {
			if uid != "" && key.Attributes["uid"] == uid {
				apps[i].Links = append(apps[i].Links, inventory.Link{Relation: gcp.RelationUses, TargetType: key.Type, TargetID: key.ID})
			}
		}
	}
	return nil
}
