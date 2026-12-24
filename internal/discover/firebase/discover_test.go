package firebase_test

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/discover/firebase"
	"github.com/itstoni0/swale/internal/discover/gcp"
	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/gcpread/gcptest"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	project    = "sample-project"
	base       = "firebase.googleapis.com/v1beta1/projects/sample-project"
	androidURL = base + "/androidApps?pageSize=100"
	appleURL   = base + "/iosApps?pageSize=100"
	keysURL    = "apikeys.googleapis.com/v2/projects/sample-project/locations/global/keys?pageSize=300"
	androidID  = "projects/sample-project/androidApps/1:23:android:"
	appleID    = "projects/sample-project/iosApps/1:23:ios:"
	keyID      = "projects/sample-project/locations/global/keys/android"
)

// answers returns the answers for a project with two pages of Android apps and one Apple app.
func answers() map[string]string {
	return map[string]string{
		base: `{"projectId":"sample-project","projectNumber":"123456789012","displayName":"Sample","state":"ACTIVE","etag":"x"}`,
		androidURL: `{"nextPageToken":"p2","apps":[
			{"name":"` + androidID + `a","appId":"1:23:android:a","displayName":"App","state":"ACTIVE","apiKeyId":"uid-1","packageName":"com.example.app","sha1Hashes":["bb","aa"],"sha256Hashes":["dd","cc"]},
			{"name":"` + androidID + `b","appId":"1:23:android:b","state":"DELETED"}]}`,
		androidURL + "&pageToken=p2": `{"apps":[{"name":"` + androidID + `c","appId":"1:23:android:c","apiKeyId":"uid-other"}]}`,
		appleURL:                     `{"apps":[{"name":"` + appleID + `a","appId":"1:23:ios:a","bundleId":"com.example.app","appStoreId":"42","teamId":"TEAM"}]}`,
		keysURL:                      `{"keys":[{"name":"projects/123456789012/locations/global/keys/other","uid":"uid-2"},{"name":"projects/123456789012/locations/global/keys/android","uid":"uid-1","keyString":"fake-secret"}]}`,
	}
}

// discover runs Discover against one fixed answer for each URL.
// An answer that is a number is the status of a failed call.
func discover(t *testing.T, answers map[string]string) ([]inventory.Resource, error) {
	t.Helper()
	session, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.Host+r.URL.String()]
		if !ok {
			t.Errorf("unexpected call %s%s", r.Host, r.URL)
		}
		var status int
		if n, _ := fmt.Sscanf(answer, "%d", &status); n == 1 {
			w.WriteHeader(status)
			return
		}
		fmt.Fprint(w, answer)
	}))})
	if err != nil {
		t.Fatal(err)
	}
	return firebase.Discover(t.Context(), session)
}

func resource(typ, id string, attributes map[string]string, links ...inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type: typ, ID: id, Account: project, Managed: inventory.StatusUnknown, Attributes: attributes,
		Links: append([]inventory.Link{{Relation: "member_of", TargetType: "google_project", TargetID: "projects/sample-project"}}, links...),
	}
}

func want(keys ...inventory.Link) []inventory.Resource {
	return []inventory.Resource{
		resource("google_firebase_project", "projects/sample-project", map[string]string{"project_id": project, "number": "123456789012", "display_name": "Sample", "state": "ACTIVE"}),
		resource("google_firebase_android_app", androidID+"a", map[string]string{
			"app_id": "1:23:android:a", "display_name": "App", "state": "ACTIVE", "api_key_id": "uid-1",
			"package_name": "com.example.app", "sha1_hashes": "aa,bb", "sha256_hashes": "cc,dd",
		}, keys...),
		resource("google_firebase_android_app", androidID+"c", map[string]string{
			"app_id": "1:23:android:c", "display_name": "", "state": "", "api_key_id": "uid-other", "package_name": "", "sha1_hashes": "", "sha256_hashes": "",
		}),
		resource("google_firebase_apple_app", appleID+"a", map[string]string{
			"app_id": "1:23:ios:a", "display_name": "", "state": "", "api_key_id": "", "bundle_id": "com.example.app", "app_store_id": "42", "team_id": "TEAM",
		}),
	}
}

func TestDiscover(t *testing.T) {
	got, err := discover(t, answers())
	if err != nil {
		t.Fatal(err)
	}
	if want := want(inventory.Link{Relation: "uses", TargetType: "google_apikeys_key", TargetID: keyID}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// TestRefusedAPIKeysKeepTheApps covers a project where the API Keys API is not enabled.
func TestRefusedAPIKeysKeepTheApps(t *testing.T) {
	list := answers()
	list[keysURL] = "403"
	got, err := discover(t, list)
	if err != nil || !reflect.DeepEqual(got, want()) {
		t.Fatalf("Discover = %+v, %v", got, err)
	}
}

// TestNoAppKeyNeedsNoKeyCall makes sure that a project without apps does not need the API Keys API.
func TestNoAppKeyNeedsNoKeyCall(t *testing.T) {
	got, err := discover(t, map[string]string{base: answers()[base], androidURL: `{}`, appleURL: `{}`})
	if err != nil || !reflect.DeepEqual(got, want()[:1]) {
		t.Fatalf("Discover = %+v, %v", got, err)
	}
}

func TestDiscoverFailures(t *testing.T) {
	for name, test := range map[string]struct {
		url, answer string
		want        error
		text        string
	}{
		"project call":     {base, "403", nil, "discover firebase project"},
		"other project":    {base, `{"projectId":"other-project"}`, gcp.ErrProject, "discover firebase project"},
		"android call":     {androidURL, "500", nil, "discover firebase apps"},
		"second page":      {androidURL + "&pageToken=p2", "500", nil, "discover firebase apps"},
		"apple call":       {appleURL, "500", nil, "discover firebase apps"},
		"app of other":     {appleURL, `{"apps":[{"name":"projects/other-project/iosApps/a","appId":"a"}]}`, firebase.ErrApp, "discover firebase apps"},
		"app with no ID":   {appleURL, `{"apps":[{"name":"projects/sample-project/iosApps/"}]}`, firebase.ErrApp, "discover firebase apps"},
		"keys call failed": {keysURL, "503", nil, "discover firebase apps: discover API keys"},
	} {
		t.Run(name, func(t *testing.T) {
			list := answers()
			list[test.url] = test.answer
			got, err := discover(t, list)
			if err == nil || got != nil || !strings.Contains(err.Error(), test.text) || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("Discover = %v, %v", got, err)
			}
		})
	}
	if _, err := firebase.Discover(t.Context(), nil); !errors.Is(err, gcp.ErrNilSession) {
		t.Fatalf("nil session = %v", err)
	}
}
