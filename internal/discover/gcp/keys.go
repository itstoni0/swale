package gcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/inventory"
)

// TypeAPIKey matches the Terraform resource type.
const TypeAPIKey = "google_apikeys_key"

// RelationUses links a key to its service account, and an app to its API key.
const RelationUses = "uses"

// ErrAPIKey tells that the answer holds an API key that is not valid.
var ErrAPIKey = errors.New("the answer holds an API key that is not valid")

// apiKey is the part of an API Keys item that DiscoverAPIKeys uses.
// apiKey has no field for the value of the key, so that a value in an answer is never decoded.
type apiKey struct {
	Name           string `json:"name"`
	UID            string `json:"uid"`
	DisplayName    string `json:"displayName"`
	CreateTime     string `json:"createTime"`
	DeleteTime     string `json:"deleteTime"`
	ServiceAccount string `json:"serviceAccountEmail"`
	Restrictions   struct {
		APITargets []apiTarget `json:"apiTargets"`
		Android    *struct {
			Applications []androidApplication `json:"allowedApplications"`
		} `json:"androidKeyRestrictions"`
		IOS *struct {
			BundleIDs []string `json:"allowedBundleIds"`
		} `json:"iosKeyRestrictions"`
		Browser *struct {
			Referrers []string `json:"allowedReferrers"`
		} `json:"browserKeyRestrictions"`
		Server *struct {
			IPs []string `json:"allowedIps"`
		} `json:"serverKeyRestrictions"`
	} `json:"restrictions"`
}

// apiTarget is one API that a key can call.
type apiTarget struct {
	Service string   `json:"service"`
	Methods []string `json:"methods,omitempty"`
}

// androidApplication is one Android app that can use a key.
type androidApplication struct {
	PackageName     string `json:"packageName"`
	SHA1Fingerprint string `json:"sha1Fingerprint"`
}

// DiscoverAPIKeys reads the API keys of the project and their restrictions.
// DiscoverAPIKeys does not read the value of a key.
// DiscoverAPIKeys returns no resource when a call fails.
func DiscoverAPIKeys(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover API keys: %w", ErrNilSession)
	}
	project := session.Project()
	keys, err := gcpread.List[apiKey](ctx, session, gcpread.Call{
		Method: http.MethodGet,
		Host:   gcpread.HostAPIKeys,
		Path:   "/v2/projects/" + project + "/locations/global/keys",
		Query:  url.Values{"pageSize": {"300"}},
	}, "keys")
	if err != nil {
		return nil, fmt.Errorf("discover API keys: %w", err)
	}
	var out []inventory.Resource
	for _, key := range keys {
		if key.DeleteTime != "" {
			continue
		}
		// The name holds the project number, and the ID in Terraform state holds the project ID.
		parts := strings.Split(key.Name, "/")
		if len(parts) != 6 || parts[0] != "projects" || parts[2] != "locations" || parts[3] != "global" || parts[4] != "keys" || parts[5] == "" {
			return nil, fmt.Errorf("discover API keys: %w: %q", ErrAPIKey, key.Name)
		}
		res := inventory.Resource{
			Type:    TypeAPIKey,
			ID:      ProjectID(project) + "/locations/global/keys/" + parts[5],
			Account: project,
			Managed: inventory.StatusUnknown,
			Attributes: map[string]string{
				"name":         parts[5],
				"uid":          key.UID,
				"display_name": key.DisplayName,
				"create_time":  key.CreateTime,
			},
			Links: []inventory.Link{ProjectLink(project)},
		}
		addRestrictions(res.Attributes, key)
		if key.ServiceAccount != "" {
			res.Attributes["service_account_email"] = key.ServiceAccount
			// An account of a different project is not in this scan.
			if strings.HasSuffix(key.ServiceAccount, "@"+project+".iam.gserviceaccount.com") {
				res.Links = append(res.Links, serviceAccountLink(project, key.ServiceAccount))
			}
		}
		out = append(out, res)
	}
	return out, nil
}

// addRestrictions adds each restriction of key to attributes.
// An empty api_targets list means that the key can call each enabled API.
// A key has at most one application restriction.
// The attribute application_restriction names it.
func addRestrictions(attributes map[string]string, key apiKey) {
	targets := key.Restrictions.APITargets
	for i := range targets {
		slices.Sort(targets[i].Methods)
	}
	attributes["api_targets"] = sortedJSON(targets, func(a, b apiTarget) int {
		return cmp.Or(strings.Compare(a.Service, b.Service), slices.Compare(a.Methods, b.Methods))
	})
	attributes["application_restriction"] = "none"
	if r := key.Restrictions.Android; r != nil {
		attributes["application_restriction"] = "android"
		attributes["allowed_android_applications"] = sortedJSON(r.Applications, func(a, b androidApplication) int {
			return cmp.Or(strings.Compare(a.PackageName, b.PackageName), strings.Compare(a.SHA1Fingerprint, b.SHA1Fingerprint))
		})
	}
	if r := key.Restrictions.IOS; r != nil {
		attributes["application_restriction"] = "ios"
		attributes["allowed_bundle_ids"] = sortedJSON(r.BundleIDs, strings.Compare)
	}
	if r := key.Restrictions.Browser; r != nil {
		attributes["application_restriction"] = "browser"
		attributes["allowed_referrers"] = sortedJSON(r.Referrers, strings.Compare)
	}
	if r := key.Restrictions.Server; r != nil {
		attributes["application_restriction"] = "server"
		attributes["allowed_ips"] = sortedJSON(r.IPs, strings.Compare)
	}
}

// sortedJSON returns items as a JSON list in a stable order.
// The order of an answer has no meaning, so a different order must not add a version.
func sortedJSON[T any](items []T, compare func(a, b T) int) string {
	items = append([]T{}, items...)
	slices.SortFunc(items, compare)
	// These types hold only text, so Marshal cannot fail.
	data, _ := json.Marshal(items)
	return string(data)
}
