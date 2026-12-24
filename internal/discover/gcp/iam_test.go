package gcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	keysURL     = "GET apikeys.googleapis.com/v2/projects/sample-project/locations/global/keys?pageSize=300"
	accountsURL = "GET iam.googleapis.com/v1/projects/sample-project/serviceAccounts?pageSize=100"
	rolesURL    = "GET iam.googleapis.com/v1/projects/sample-project/roles?view=FULL"
	policyURL   = "POST cloudresourcemanager.googleapis.com/v3/projects/sample-project:getIamPolicy"
	reader      = "reader@sample-project.iam.gserviceaccount.com"
	readerID    = "projects/sample-project/serviceAccounts/" + reader
	readerKeys  = "GET iam.googleapis.com/v1/" + readerID + "/keys?keyTypes=USER_MANAGED"
)

type discoverer func(context.Context, *gcpread.Session) ([]inventory.Resource, error)

// serve runs read against one fixed answer for each URL.
// A URL without an answer gives a refused call.
func serve(t *testing.T, read discoverer, answers map[string]string) ([]inventory.Resource, error) {
	t.Helper()
	session, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.Method+" "+r.Host+r.URL.String()]
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if body, err := io.ReadAll(r.Body); err != nil || r.Method == http.MethodPost && string(body) != `{"options":{"requestedPolicyVersion":3}}` {
			t.Errorf("body = %s, %v", body, err)
		}
		fmt.Fprint(w, answer)
	}))})
	if err != nil {
		t.Fatal(err)
	}
	return read(t.Context(), session)
}

func resource(typ, id string, attributes map[string]string, links ...inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type: typ, ID: id, Account: project, Managed: inventory.StatusUnknown, Attributes: attributes,
		Links: append([]inventory.Link{{Relation: "member_of", TargetType: "google_project", TargetID: "projects/sample-project"}}, links...),
	}
}

func check(t *testing.T, got []inventory.Resource, err error, want []inventory.Resource) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "fake-secret") {
		t.Fatalf("the resources hold a key value: %s, %v", data, err)
	}
}

var usesReader = inventory.Link{Relation: "uses", TargetType: "google_service_account", TargetID: readerID}

func TestDiscoverAPIKeys(t *testing.T) {
	const prefix = "projects/123456789012/locations/global/keys/"
	got, err := serve(t, gcp.DiscoverAPIKeys, map[string]string{
		keysURL: `{"nextPageToken":"p2","keys":[
			{"name":"` + prefix + `android","uid":"uid-1","displayName":"Android","createTime":"2026-01-02T03:04:05Z","keyString":"fake-secret","restrictions":{
				"apiTargets":[{"service":"b.googleapis.com","methods":["Set","Get"]},{"service":"a.googleapis.com"}],
				"androidKeyRestrictions":{"allowedApplications":[{"packageName":"com.example.b","sha1Fingerprint":"BB"},{"packageName":"com.example.a","sha1Fingerprint":"AA"}]}}},
			{"name":"` + prefix + `gone","deleteTime":"2026-01-02T03:04:05Z"}]}`,
		keysURL + "&pageToken=p2": `{"keys":[
			{"name":"` + prefix + `ios","restrictions":{"iosKeyRestrictions":{"allowedBundleIds":["com.example.b","com.example.a"]}}},
			{"name":"` + prefix + `web","restrictions":{"browserKeyRestrictions":{"allowedReferrers":["b.example.com","a.example.com"]}}},
			{"name":"` + prefix + `server","serviceAccountEmail":"` + reader + `","restrictions":{"serverKeyRestrictions":{"allowedIps":["192.0.2.2","192.0.2.1"]}}},
			{"name":"` + prefix + `open","serviceAccountEmail":"reader@other-project.iam.gserviceaccount.com"}]}`,
	})
	key := func(name string, more map[string]string, links ...inventory.Link) inventory.Resource {
		attributes := map[string]string{"name": name, "uid": "", "display_name": "", "create_time": "", "api_targets": "[]"}
		for k, v := range more {
			attributes[k] = v
		}
		return resource("google_apikeys_key", "projects/sample-project/locations/global/keys/"+name, attributes, links...)
	}
	check(t, got, err, []inventory.Resource{
		key("android", map[string]string{
			"uid": "uid-1", "display_name": "Android", "create_time": "2026-01-02T03:04:05Z",
			"api_targets":                  `[{"service":"a.googleapis.com"},{"service":"b.googleapis.com","methods":["Get","Set"]}]`,
			"application_restriction":      "android",
			"allowed_android_applications": `[{"packageName":"com.example.a","sha1Fingerprint":"AA"},{"packageName":"com.example.b","sha1Fingerprint":"BB"}]`,
		}),
		key("ios", map[string]string{"application_restriction": "ios", "allowed_bundle_ids": `["com.example.a","com.example.b"]`}),
		key("web", map[string]string{"application_restriction": "browser", "allowed_referrers": `["a.example.com","b.example.com"]`}),
		key("server", map[string]string{"application_restriction": "server", "allowed_ips": `["192.0.2.1","192.0.2.2"]`, "service_account_email": reader}, usesReader),
		key("open", map[string]string{"application_restriction": "none", "service_account_email": "reader@other-project.iam.gserviceaccount.com"}),
	})
}

func TestDiscoverServiceAccounts(t *testing.T) {
	const other = "123456789012-compute@developer.gserviceaccount.com"
	got, err := serve(t, gcp.DiscoverServiceAccounts, map[string]string{
		accountsURL:                   `{"nextPageToken":"p2","accounts":[{"name":"` + readerID + `","projectId":"sample-project","email":"` + reader + `","uniqueId":"42","displayName":"Reader","description":"Reads"}]}`,
		accountsURL + "&pageToken=p2": `{"accounts":[{"projectId":"sample-project","email":"` + other + `","disabled":true}]}`,
		readerKeys: `{"keys":[
			{"name":"` + readerID + `/keys/ab12","keyType":"USER_MANAGED","keyOrigin":"GOOGLE_PROVIDED","keyAlgorithm":"KEY_ALG_RSA_2048","validAfterTime":"2026-01-02T03:04:05Z","validBeforeTime":"9999-12-31T23:59:59Z","disabled":true,"disableReason":"USER_INITIATED","privateKeyData":"fake-secret","publicKeyData":"fake-secret"},
			{"name":"` + readerID + `/keys/cd34","keyType":"SYSTEM_MANAGED"}]}`,
		"GET iam.googleapis.com/v1/projects/sample-project/serviceAccounts/" + other + "/keys?keyTypes=USER_MANAGED": `{}`,
	})
	check(t, got, err, []inventory.Resource{
		resource("google_service_account", readerID, map[string]string{"email": reader, "unique_id": "42", "display_name": "Reader", "description": "Reads", "disabled": "false"}),
		resource("google_service_account_key", readerID+"/keys/ab12", map[string]string{
			"key_id": "ab12", "service_account_email": reader, "key_type": "USER_MANAGED", "key_origin": "GOOGLE_PROVIDED", "key_algorithm": "KEY_ALG_RSA_2048",
			"valid_after": "2026-01-02T03:04:05Z", "valid_before": "9999-12-31T23:59:59Z", "disabled": "true", "disable_reason": "USER_INITIATED",
		}, usesReader),
		resource("google_service_account", "projects/sample-project/serviceAccounts/"+other, map[string]string{"email": other, "unique_id": "", "display_name": "", "description": "", "disabled": "true"}),
	})
}

func TestDiscoverRoles(t *testing.T) {
	got, err := serve(t, gcp.DiscoverRoles, map[string]string{
		rolesURL: `{"nextPageToken":"p2","roles":[{"name":"projects/sample-project/roles/old","deleted":true}]}`,
		"GET iam.googleapis.com/v1/projects/sample-project/roles?pageToken=p2&view=FULL": `{"roles":[{"name":"projects/sample-project/roles/reader","title":"Reader","description":"Reads","stage":"GA","includedPermissions":["b.items.get","a.items.get"]}]}`,
	})
	check(t, got, err, []inventory.Resource{
		resource("google_project_iam_custom_role", "projects/sample-project/roles/reader", map[string]string{
			"role_id": "reader", "title": "Reader", "description": "Reads", "stage": "GA", "permissions": `["a.items.get","b.items.get"]`,
		}),
	})
}

func TestDiscoverMembers(t *testing.T) {
	got, err := serve(t, gcp.DiscoverMembers, map[string]string{policyURL: `{"version":3,"etag":"x","bindings":[
		{"role":"roles/viewer","members":["user:Ada@example.com","allUsers"]},
		{"role":"roles/viewer","members":["user:ada@example.com"],"condition":{"title":"May","description":"d","expression":"true"}}]}`})
	check(t, got, err, []inventory.Resource{
		resource("google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com", map[string]string{"project": project, "role": "roles/viewer", "member": "user:ada@example.com"}),
		resource("google_project_iam_member", "sample-project/roles/viewer/allUsers", map[string]string{"project": project, "role": "roles/viewer", "member": "allUsers"}),
		resource("google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com/May/d/true", map[string]string{
			"project": project, "role": "roles/viewer", "member": "user:ada@example.com",
			"condition_title": "May", "condition_description": "d", "condition_expression": "true",
		}),
	})
}

func TestIAMFailures(t *testing.T) {
	account := `{"accounts":[{"projectId":"sample-project","email":"` + reader + `"}]}`
	for name, test := range map[string]struct {
		read    discoverer
		answers map[string]string
		want    error
		text    string
	}{
		"keys call":               {gcp.DiscoverAPIKeys, nil, nil, "discover API keys"},
		"keys second page":        {gcp.DiscoverAPIKeys, map[string]string{keysURL: `{"nextPageToken":"p2"}`}, nil, "discover API keys"},
		"key name":                {gcp.DiscoverAPIKeys, map[string]string{keysURL: `{"keys":[{"name":"projects/1/locations/global/keys/"}]}`}, gcp.ErrAPIKey, "discover API keys"},
		"accounts call":           {gcp.DiscoverServiceAccounts, nil, nil, "discover service accounts"},
		"account of other":        {gcp.DiscoverServiceAccounts, map[string]string{accountsURL: strings.Replace(account, project, "other-project", 1)}, gcp.ErrServiceAccount, "discover service accounts"},
		"account keys call":       {gcp.DiscoverServiceAccounts, map[string]string{accountsURL: account}, nil, "discover service account keys"},
		"key of other account":    {gcp.DiscoverServiceAccounts, map[string]string{accountsURL: account, readerKeys: `{"keys":[{"name":"projects/sample-project/serviceAccounts/x@example.com/keys/ab"}]}`}, gcp.ErrServiceAccount, "discover service account keys"},
		"account outside of path": {gcp.DiscoverServiceAccounts, map[string]string{accountsURL: strings.Replace(account, reader, "x/../y", 1)}, gcpread.ErrNotReadOnly, "discover service account keys"},
		"roles call":              {gcp.DiscoverRoles, nil, nil, "discover custom roles"},
		"predefined role":         {gcp.DiscoverRoles, map[string]string{rolesURL: `{"roles":[{"name":"roles/viewer"}]}`}, gcp.ErrRole, "discover custom roles"},
		"policy call":             {gcp.DiscoverMembers, nil, nil, "discover IAM members"},
		"policy with no etag":     {gcp.DiscoverMembers, map[string]string{policyURL: `{}`}, gcp.ErrPolicy, "discover IAM members"},
		"binding with no role":    {gcp.DiscoverMembers, map[string]string{policyURL: `{"etag":"x","bindings":[{"members":["user:ada@example.com"]}]}`}, gcp.ErrPolicy, "discover IAM members"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := serve(t, test.read, test.answers)
			if err == nil || got != nil || !strings.Contains(err.Error(), test.text) || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
	for _, read := range []discoverer{gcp.DiscoverAPIKeys, gcp.DiscoverServiceAccounts, gcp.DiscoverRoles, gcp.DiscoverMembers} {
		if _, err := read(t.Context(), nil); !errors.Is(err, gcp.ErrNilSession) {
			t.Fatalf("nil session = %v", err)
		}
	}
}
