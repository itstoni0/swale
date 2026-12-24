package gcpread

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

// TestAllowedCallsAreReads makes sure that a new entry is a GET call, or a POST call with a read verb.
func TestAllowedCallsAreReads(t *testing.T) {
	for _, r := range allowed {
		_, verb, _ := strings.Cut(r.path, ":")
		if r.method != http.MethodGet && (r.method != http.MethodPost || !strings.HasPrefix(verb, "get")) {
			t.Errorf("%s %s%s is not a read", r.method, r.host, r.path)
		}
		if !strings.HasSuffix(r.host, ".googleapis.com") || !strings.Contains(r.path, "/projects/{project}") {
			t.Errorf("%s%s is not a call for one project", r.host, r.path)
		}
		// These calls are reads that return a credential or a value of an API key.
		for _, word := range []string{"keyString", "getConfig", "/config", "adminSdkConfig", ":lookupKey"} {
			if strings.Contains(r.path, word) {
				t.Errorf("%s%s returns a credential", r.host, r.path)
			}
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestRuleForms checks the rule forms that the first source does not use: a read with POST and an {id} segment.
func TestRuleForms(t *testing.T) {
	var sent []string
	s := &Session{
		project: "sample-project",
		token:   oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "fake"}),
		rules: []rule{
			{method: "POST", host: HostResourceManager, path: "/v3/projects/{project}:getIamPolicy"},
			{method: "GET", host: HostServiceUsage, path: "/v1/projects/{project}/services/{id}"},
		},
		base: transportFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			sent = append(sent, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body))
			rec := httptest.NewRecorder()
			_, _ = rec.WriteString("{}")
			return rec.Result(), nil
		}),
	}
	s.client = httpClient(guard{s})
	read := func(method, host, path, body string) error {
		return s.Read(t.Context(), Call{Method: method, Host: host, Path: path, Body: body}, &struct{}{})
	}
	if err := read("POST", HostResourceManager, "/v3/projects/sample-project:getIamPolicy", `{"options":{}}`); err != nil {
		t.Fatal(err)
	}
	if err := read("GET", HostServiceUsage, "/v1/projects/sample-project/services/reader@sample.example.com", ""); err != nil {
		t.Fatal(err)
	}
	if want := "POST /v3/projects/sample-project:getIamPolicy application/json {\"options\":{}}\nGET /v1/projects/sample-project/services/reader@sample.example.com  "; strings.Join(sent, "\n") != want {
		t.Fatalf("sent = %q", sent)
	}
	for _, id := range []string{"", ".", "..", "a/b", "a%2Fb", "a:disable", "a b"} {
		if read("GET", HostServiceUsage, "/v1/projects/sample-project/services/"+id, "") == nil {
			t.Fatalf("accepted the segment %q", id)
		}
	}
	if read("POST", HostResourceManager, "/v3/projects/sample-project:setIamPolicy", "{}") == nil {
		t.Fatal("accepted setIamPolicy")
	}
}

// TestGuardChecksTheRequest checks requests that Read does not make.
func TestGuardChecksTheRequest(t *testing.T) {
	s := &Session{project: "sample-project", rules: allowed}
	good := "https://" + HostResourceManager + "/v3/projects/sample-project"
	if !s.allows(httptest.NewRequest("GET", good, nil)) {
		t.Fatal("refused a listed call")
	}
	other := httptest.NewRequest("GET", good, nil)
	other.Host = "example.com"
	for _, req := range []*http.Request{
		other,
		httptest.NewRequest("GET", strings.Replace(good, "https", "http", 1), nil),
		httptest.NewRequest("GET", strings.Replace(good, "https://", "https://user@", 1), nil),
		httptest.NewRequest("GET", strings.Replace(good, "sample-", "%73ample-", 1), nil),
		httptest.NewRequest("GET", good+"?a;b", nil),
	} {
		if s.allows(req) {
			t.Errorf("accepted %s for host %s", req.URL, req.Host)
		}
	}
}
