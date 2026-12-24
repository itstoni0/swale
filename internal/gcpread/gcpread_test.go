package gcpread_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/gcpread/gcptest"
)

const project = "sample-project"

var (
	projectCall  = gcpread.Call{Method: "GET", Host: gcpread.HostResourceManager, Path: "/v3/projects/" + project}
	servicesCall = gcpread.Call{Method: "GET", Host: gcpread.HostServiceUsage, Path: "/v1/projects/" + project + "/services"}
)

// open returns a session that sends each call to handler.
func open(t *testing.T, handler http.HandlerFunc) *gcpread.Session {
	t.Helper()
	s, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: gcptest.Transport(t, handler)})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// noToken fails the test when err holds the token.
func noToken(t *testing.T, err error) {
	t.Helper()
	for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err)} {
		if strings.Contains(text, gcptest.Token) || strings.Contains(text, "fake-refresh") {
			t.Fatalf("the error holds a credential: %s", text)
		}
	}
}

func TestReadSendsTheToken(t *testing.T) {
	s := open(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != gcpread.HostResourceManager || r.URL.Path != projectCall.Path || r.Method != "GET" {
			t.Errorf("request = %s %s%s", r.Method, r.Host, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+gcptest.Token {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Values("X-Goog-User-Project"); len(got) != 0 {
			t.Errorf("quota project = %q", got)
		}
		fmt.Fprint(w, `{"projectId":"sample-project"}`)
	})
	var out struct{ ProjectID string }
	if err := s.Read(t.Context(), projectCall, &out); err != nil || out.ProjectID != project || s.Project() != project {
		t.Fatalf("Read = %+v, %v", out, err)
	}
}

func TestRefusedCallsStayInTheProcess(t *testing.T) {
	s := open(t, func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a refused call left the process: %s %s%s", r.Method, r.Host, r.URL)
	})
	path := projectCall.Path
	tests := map[string]gcpread.Call{
		"delete":               {Method: "DELETE", Host: gcpread.HostResourceManager, Path: path},
		"patch":                {Method: "PATCH", Host: gcpread.HostResourceManager, Path: path},
		"post":                 {Method: "POST", Host: gcpread.HostServiceUsage, Path: servicesCall.Path, Body: "{}"},
		"empty method":         {Host: gcpread.HostServiceUsage, Path: servicesCall.Path + "/x"},
		"lower-case method":    {Method: "get", Host: gcpread.HostResourceManager, Path: path},
		"unlisted path":        {Method: "GET", Host: gcpread.HostResourceManager, Path: "/v3/projects"},
		"custom verb":          {Method: "GET", Host: gcpread.HostResourceManager, Path: path + ":undelete"},
		"longer path":          {Method: "GET", Host: gcpread.HostServiceUsage, Path: servicesCall.Path + "/run.googleapis.com"},
		"other project":        {Method: "GET", Host: gcpread.HostResourceManager, Path: "/v3/projects/other-project"},
		"path of other host":   {Method: "GET", Host: gcpread.HostServiceUsage, Path: path},
		"other host":           {Method: "GET", Host: "example.com", Path: path},
		"host suffix":          {Method: "GET", Host: gcpread.HostResourceManager + ".example.com", Path: path},
		"host with port":       {Method: "GET", Host: gcpread.HostResourceManager + ":8443", Path: path},
		"user in host":         {Method: "GET", Host: "user@" + gcpread.HostResourceManager, Path: path},
		"path in host":         {Method: "GET", Host: "example.com/" + gcpread.HostResourceManager, Path: path},
		"empty host":           {Method: "GET", Path: path},
		"dot segments":         {Method: "GET", Host: gcpread.HostResourceManager, Path: "/v3/projects/x/../" + project},
		"encoded slash":        {Method: "GET", Host: gcpread.HostResourceManager, Path: "/v3/projects%2F" + project},
		"double slash":         {Method: "GET", Host: gcpread.HostResourceManager, Path: "/" + path},
		"trailing slash":       {Method: "GET", Host: gcpread.HostResourceManager, Path: path + "/"},
		"query in path":        {Method: "GET", Host: gcpread.HostResourceManager, Path: path + "?x=1"},
		"unlisted query":       {Method: "GET", Host: gcpread.HostResourceManager, Path: path, Query: url.Values{"access_token": {"x"}}},
		"method in query":      {Method: "GET", Host: gcpread.HostServiceUsage, Path: servicesCall.Path, Query: url.Values{"$httpMethod": {"DELETE"}}},
		"method with a space":  {Method: "GET /x", Host: gcpread.HostResourceManager, Path: path},
		"API key value":        {Method: "GET", Host: gcpread.HostAPIKeys, Path: "/v2/projects/" + project + "/locations/global/keys/key-1/keyString"},
		"API key lookup":       {Method: "GET", Host: gcpread.HostAPIKeys, Path: "/v2/keys:lookupKey", Query: url.Values{"keyString": {"x"}}},
		"app configuration":    {Method: "GET", Host: gcpread.HostFirebase, Path: "/v1beta1/projects/" + project + "/androidApps/1:2:android:3/config"},
		"admin configuration":  {Method: "GET", Host: gcpread.HostFirebase, Path: "/v1beta1/projects/" + project + "/adminSdkConfig"},
		"new account key":      {Method: "POST", Host: gcpread.HostIAM, Path: "/v1/projects/" + project + "/serviceAccounts/a@example.com/keys", Body: "{}"},
		"account token":        {Method: "POST", Host: gcpread.HostIAM, Path: "/v1/projects/" + project + "/serviceAccounts/a@example.com:signJwt", Body: "{}"},
		"set IAM policy":       {Method: "POST", Host: gcpread.HostResourceManager, Path: path + ":setIamPolicy", Body: "{}"},
		"deleted API keys":     {Method: "GET", Host: gcpread.HostAPIKeys, Path: "/v2/projects/" + project + "/locations/global/keys", Query: url.Values{"showDeleted": {"true"}}},
		"host with a new line": {Method: "GET", Host: "a\nb", Path: path},
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			err := s.Read(t.Context(), call, &struct{}{})
			if err == nil {
				t.Fatal("accepted the call")
			}
			// net/http refuses a call that is not a valid request before the guard sees it.
			malformed := strings.ContainsAny(call.Method+call.Host, " \n/@")
			if !malformed && call.Host != "" && !errors.Is(err, gcpread.ErrNotReadOnly) {
				t.Fatalf("error = %v", err)
			}
			noToken(t, err)
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	for _, target := range []string{"https://example.com/steal", "https://" + gcpread.HostResourceManager + projectCall.Path} {
		calls := 0
		s := open(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		})
		var api *gcpread.APIError
		if err := s.Read(t.Context(), projectCall, &struct{}{}); !errors.As(err, &api) || api.Code != 307 || calls != 1 {
			t.Fatalf("redirect to %s = %v after %d calls", target, err, calls)
		}
	}
}

func TestAPIErrors(t *testing.T) {
	disabled := `{"error":{"code":403,"message":"` + gcptest.Token + `","status":"PERMISSION_DENIED","details":[{"@type":"x"},{"reason":"SERVICE_DISABLED"}]}}`
	tests := []struct {
		name, body, want string
		code             int
		disabled         bool
	}{
		{"disabled", disabled, "the API is not enabled, or a user credential has no quota project in GOOGLE_CLOUD_QUOTA_PROJECT: the API answered with status 403 PERMISSION_DENIED SERVICE_DISABLED", 403, true},
		{"denied", `{"error":{"status":"PERMISSION_DENIED"}}`, "the API answered with status 403 PERMISSION_DENIED", 403, false},
		{"echo", `{"error":{"status":"` + gcptest.Token + `","details":[{"reason":"` + gcptest.Token + `"}]}}`, "the API answered with status 401", 401, false},
		{"not JSON", gcptest.Token, "the API answered with status 502", 502, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := open(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.code)
				fmt.Fprint(w, test.body)
			})
			err := s.Read(t.Context(), projectCall, &struct{}{})
			if err == nil || err.Error() != "GET "+projectCall.Host+projectCall.Path+": "+test.want || errors.Is(err, gcpread.ErrAPIDisabled) != test.disabled {
				t.Fatalf("error = %v", err)
			}
			noToken(t, err)
		})
	}
}

func TestBadAnswers(t *testing.T) {
	tests := []struct {
		name string
		send http.HandlerFunc
		want error
	}{
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, gcptest.Token) }, gcpread.ErrBadAnswer},
		{"too large", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, strings.Repeat(" ", 16<<20+1)) }, gcpread.ErrAnswerSize},
		{"cut", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "10")
			fmt.Fprint(w, "{}")
		}, nil},
		{"no answer", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := open(t, test.send).Read(t.Context(), projectCall, &struct{}{})
			if err == nil || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("error = %v", err)
			}
			noToken(t, err)
		})
	}
}

func TestCancelledContext(t *testing.T) {
	s := open(t, func(http.ResponseWriter, *http.Request) {})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Read(ctx, projectCall, &struct{}{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

type item struct{ Name string }

func TestListReadsEachPage(t *testing.T) {
	var queries []string
	s := open(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		switch r.URL.Query().Get("pageToken") {
		case "":
			fmt.Fprint(w, `{"services":[{"name":"a"},{"name":"b"}],"nextPageToken":"p 2"}`)
		case "p 2":
			fmt.Fprint(w, `{"nextPageToken":"p3"}`)
		default:
			fmt.Fprint(w, `{"services":[{"name":"c"}],"nextPageToken":""}`)
		}
	})
	call := servicesCall
	call.Query = url.Values{"pageSize": {"2"}}
	got, err := gcpread.List[item](t.Context(), s, call, "services")
	if err != nil || !slices.Equal(got, []item{{"a"}, {"b"}, {"c"}}) {
		t.Fatalf("List = %v, %v", got, err)
	}
	if want := []string{"pageSize=2", "pageSize=2&pageToken=p+2", "pageSize=2&pageToken=p3"}; !slices.Equal(queries, want) {
		t.Fatalf("queries = %q", queries)
	}
	if len(call.Query) != 1 {
		t.Fatalf("List changed the query of the caller: %v", call.Query)
	}
}

func TestListReturnsNoPartialList(t *testing.T) {
	for name, test := range map[string]struct {
		second string
		want   error
	}{
		"failed page":      {"", nil},
		"repeated page":    {`{"nextPageToken":"p2"}`, gcpread.ErrRepeatedPage},
		"null page":        {`null`, gcpread.ErrBadAnswer},
		"wrong items":      {`{"services":"x"}`, gcpread.ErrBadAnswer},
		"wrong page token": {`{"nextPageToken":7}`, gcpread.ErrBadAnswer},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Get("pageToken") == "":
					fmt.Fprint(w, `{"services":[{"name":"a"}],"nextPageToken":"p2"}`)
				case test.second == "":
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					fmt.Fprint(w, test.second)
				}
			})
			got, err := gcpread.List[item](t.Context(), s, servicesCall, "services")
			if err == nil || got != nil || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("List = %v, %v", got, err)
			}
		})
	}
}

func TestOpenRejectsBadSettings(t *testing.T) {
	gcptest.Transport(t, http.NotFoundHandler())
	for _, id := range []string{"", "123456789012", "Sample-Project", "short", "sample-project-", "sample/project", "../projects", "sample-project\n", "example.com:sample-project"} {
		if _, err := gcpread.Open(t.Context(), gcpread.Settings{Project: id}); !errors.Is(err, gcpread.ErrProject) {
			t.Fatalf("project %q = %v", id, err)
		}
	}
	if _, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project}); err != nil {
		t.Fatalf("default transport: %v", err)
	}
	t.Setenv(gcpread.QuotaEnv, "Bad Project")
	if _, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project}); !errors.Is(err, gcpread.ErrProject) || !strings.Contains(err.Error(), "quota project") {
		t.Fatalf("quota project = %v", err)
	}
}

func TestTokenThatIsNotAHeaderValue(t *testing.T) {
	transport := gcptest.Transport(t, http.NotFoundHandler())
	t.Setenv(gcpread.TokenEnv, gcptest.Token+"\nX-Other: 1")
	s, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Read(t.Context(), projectCall, &struct{}{})
	if err == nil {
		t.Fatal("accepted the token")
	}
	noToken(t, err)
}

// credentialFile makes Application Default Credentials use a fake user credential.
func credentialFile(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "adc.json")
	data := `{"type":"authorized_user","client_id":"id","client_secret":"fake-refresh-secret","refresh_token":"fake-refresh","quota_project_id":"quota-project"}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(gcpread.TokenEnv, "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

func TestApplicationDefaultCredentials(t *testing.T) {
	quota := ""
	transport := gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "oauth2.googleapis.com" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"`+gcptest.Token+`","token_type":"Bearer","expires_in":3600}`)
			return
		}
		quota = r.Header.Get("X-Goog-User-Project")
		if r.Header.Get("Authorization") != "Bearer "+gcptest.Token {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, "{}")
	}))
	credentialFile(t)
	for env, want := range map[string]string{"": "quota-project", "other-quota": "other-quota"} {
		t.Setenv(gcpread.QuotaEnv, env)
		s, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: transport})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Read(t.Context(), projectCall, &struct{}{}); err != nil || quota != want {
			t.Fatalf("quota project = %q, want %q, error %v", quota, want, err)
		}
	}
}

// TestEachHostGetsItsScope reads the scope that a service account key asks for.
func TestEachHostGetsItsScope(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	file, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "reader@sample-project.iam.gserviceaccount.com", "private_key_id": "fake",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	// The token of each scope is the last part of the scope.
	transport := gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "oauth2.googleapis.com" {
			fmt.Fprintf(w, `{"got":%q}`, r.Header.Get("Authorization"))
			return
		}
		parts := strings.Split(r.FormValue("assertion"), ".")
		if len(parts) != 3 {
			t.Errorf("the assertion has %d parts", len(parts))
			return
		}
		data, err := base64.RawURLEncoding.DecodeString(parts[1])
		var claims struct{ Scope string }
		if err != nil || json.Unmarshal(data, &claims) != nil {
			t.Errorf("assertion = %q, %v", data, err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, path.Base(claims.Scope))
	}))
	name := filepath.Join(t.TempDir(), "account.json")
	if err := os.WriteFile(name, file, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(gcpread.TokenEnv, "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", name)
	s, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	for call, want := range map[*gcpread.Call]string{
		&projectCall:  "Bearer cloud-platform.read-only",
		&servicesCall: "Bearer cloud-platform.read-only",
		{Method: "GET", Host: gcpread.HostIAM, Path: "/v1/projects/" + project + "/serviceAccounts"}: "Bearer iam",
	} {
		var out struct{ Got string }
		if err := s.Read(t.Context(), *call, &out); err != nil || out.Got != want {
			t.Fatalf("%s got %q, want %q, error %v", call.Host, out.Got, want, err)
		}
	}
}

func TestTokenErrorsHoldNoCredential(t *testing.T) {
	for name, test := range map[string]struct {
		send http.HandlerFunc
		want string
	}{
		"refused": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"fake-refresh `+gcptest.Token+`"}`)
		}, "status 400"},
		"no answer": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "the token call failed"},
	} {
		t.Run(name, func(t *testing.T) {
			transport := gcptest.Transport(t, test.send)
			credentialFile(t)
			s, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project, Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			err = s.Read(t.Context(), projectCall, &struct{}{})
			if !errors.Is(err, gcpread.ErrToken) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v", err)
			}
			noToken(t, err)
		})
	}
}

func TestNoCredentials(t *testing.T) {
	t.Setenv(gcpread.TokenEnv, " ")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing.json"))
	_, err := gcpread.Open(t.Context(), gcpread.Settings{Project: project})
	if !errors.Is(err, gcpread.ErrToken) || !strings.Contains(err.Error(), gcpread.TokenEnv) {
		t.Fatalf("error = %v", err)
	}
}
