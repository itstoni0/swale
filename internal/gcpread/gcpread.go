// Package gcpread calls Google Cloud read APIs for discovery.
// The package uses net/http and not a Google Cloud SDK.
// A Session belongs to one project.
// A Session sends only the calls in the allowed list, and only for its project.
// A Session refuses each other call before the call leaves the process.
// No error of this package holds the access token or the text of an API answer.
// The file docs/google-cloud-read-permissions.md gives the permissions for discovery.
package gcpread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// These hosts serve the APIs that a Session can call.
const (
	HostResourceManager = "cloudresourcemanager.googleapis.com"
	HostServiceUsage    = "serviceusage.googleapis.com"
	HostFirebase        = "firebase.googleapis.com"
	HostAPIKeys         = "apikeys.googleapis.com"
	HostIAM             = "iam.googleapis.com"
)

const (
	// timeout is the maximum time of one HTTP call.
	timeout = 30 * time.Second

	// maxAnswer is the maximum size of one API answer in bytes.
	maxAnswer = 16 << 20
)

// These errors tell why a call failed.
var (
	ErrNotReadOnly  = errors.New("call is not in the read-only list")
	ErrProject      = errors.New("project ID is not valid")
	ErrToken        = errors.New("no access token")
	ErrAPIDisabled  = errors.New("the API is not enabled, or a user credential has no quota project in " + QuotaEnv)
	ErrBadAnswer    = errors.New("the API answer is not valid")
	ErrAnswerSize   = errors.New("the API answer is too large")
	ErrRepeatedPage = errors.New("the API repeated a page")
)

// rule allows one method on one host and one path, with the named query parameters.
// The text {project} in path matches only the project of the session.
// A path segment {id} matches one resource name without a slash, a colon, or a percent sign.
type rule struct {
	method string
	host   string
	path   string
	query  []string
}

// allowed is the complete list of the calls that a Session can send.
// Add one entry to this list for each new read call.
// An entry must not change a resource and must not return a credential.
var allowed = []rule{
	{method: http.MethodGet, host: HostResourceManager, path: "/v3/projects/{project}"},
	{method: http.MethodGet, host: HostServiceUsage, path: "/v1/projects/{project}/services", query: []string{"filter", "pageSize", "pageToken"}},
	{method: http.MethodPost, host: HostResourceManager, path: "/v3/projects/{project}:getIamPolicy"},
	{method: http.MethodGet, host: HostFirebase, path: "/v1beta1/projects/{project}"},
	{method: http.MethodGet, host: HostFirebase, path: "/v1beta1/projects/{project}/androidApps", query: []string{"pageSize", "pageToken"}},
	{method: http.MethodGet, host: HostFirebase, path: "/v1beta1/projects/{project}/iosApps", query: []string{"pageSize", "pageToken"}},
	{method: http.MethodGet, host: HostAPIKeys, path: "/v2/projects/{project}/locations/global/keys", query: []string{"pageSize", "pageToken"}},
	{method: http.MethodGet, host: HostIAM, path: "/v1/projects/{project}/serviceAccounts", query: []string{"pageSize", "pageToken"}},
	{method: http.MethodGet, host: HostIAM, path: "/v1/projects/{project}/serviceAccounts/{id}/keys", query: []string{"keyTypes"}},
	{method: http.MethodGet, host: HostIAM, path: "/v1/projects/{project}/roles", query: []string{"pageToken", "view"}},
}

var (
	// projectID is the format of a project ID.
	// A project number and an ID with a domain prefix do not match.
	projectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

	// segment is the format of a path segment that matches {id}.
	segment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)

	// statusWord is the format of a status and of a reason in an API error.
	statusWord = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

// CheckProject returns an error when id is not a project ID.
func CheckProject(id string) error {
	if !projectID.MatchString(id) {
		return fmt.Errorf("%w: %q: use the project ID, not the project number or the display name", ErrProject, id)
	}
	return nil
}

// Settings controls Open.
type Settings struct {
	// Project is the ID of the project that the session reads.
	Project string

	// Transport sends each HTTP call.
	// A nil Transport uses http.DefaultTransport.
	Transport http.RoundTripper
}

// Session is a read-only session for one Google Cloud project.
type Session struct {
	project string
	quota   string
	token   oauth2.TokenSource
	iam     oauth2.TokenSource
	base    http.RoundTripper
	rules   []rule
	client  *http.Client
}

// Open finds the credentials and returns a session for settings.Project.
// Open does not call a Google Cloud API.
func Open(ctx context.Context, settings Settings) (*Session, error) {
	if err := CheckProject(settings.Project); err != nil {
		return nil, fmt.Errorf("open google cloud session: %w", err)
	}
	base := settings.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	token, iam, quota, err := credentials(ctx, base)
	if err != nil {
		return nil, fmt.Errorf("open google cloud session: %w", err)
	}
	s := &Session{project: settings.Project, quota: quota, token: token, iam: iam, base: base, rules: allowed}
	s.client = httpClient(guard{s})
	return s, nil
}

// httpClient returns a client that does not follow a redirect.
func httpClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Project returns the ID of the project that the session reads.
func (s *Session) Project() string { return s.project }

// Call is one API call.
// Host is one of the Host constants.
// Path starts with a slash and holds the project ID of the session.
// Body is the JSON text of a read that uses POST. It is empty for each other read.
type Call struct {
	Method string
	Host   string
	Path   string
	Query  url.Values
	Body   string
}

// Read sends call and decodes the JSON answer into out.
// Read refuses a call that is not in the allowed list.
// Read returns an *APIError when the API answers with a status other than 200.
func (s *Session) Read(ctx context.Context, call Call, out any) error {
	if err := s.read(ctx, call, out); err != nil {
		return fmt.Errorf("%s %s%s: %w", call.Method, call.Host, call.Path, err)
	}
	return nil
}

func (s *Session) read(ctx context.Context, call Call, out any) error {
	target := url.URL{Scheme: "https", Host: call.Host, Path: call.Path, RawQuery: call.Query.Encode()}
	req, err := http.NewRequestWithContext(ctx, call.Method, target.String(), strings.NewReader(call.Body))
	if err != nil {
		return err
	}
	if call.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// The client puts the complete URL in its error. Read names the call without the query.
		return errors.Unwrap(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return err
	}
	if len(data) > maxAnswer {
		return ErrAnswerSize
	}
	if resp.StatusCode != http.StatusOK {
		return newAPIError(resp.StatusCode, data)
	}
	// The decode error can quote the answer, so the error does not hold it.
	if json.Unmarshal(data, out) != nil {
		return ErrBadAnswer
	}
	return nil
}

// List reads each page of a list call and returns the items of the JSON field named field.
// List returns no item when a page fails, so that a caller never sees a partial list.
// The call must accept the query parameter pageToken when the API has more than one page.
func List[T any](ctx context.Context, s *Session, call Call, field string) ([]T, error) {
	call.Query = maps.Clone(call.Query)
	if call.Query == nil {
		call.Query = url.Values{}
	}
	var out []T
	seen := map[string]bool{}
	for {
		var page map[string]json.RawMessage
		if err := s.Read(ctx, call, &page); err != nil {
			return nil, err
		}
		var items []T
		var next string
		if page == nil || !decode(page[field], &items) || !decode(page["nextPageToken"], &next) {
			return nil, fmt.Errorf("%s %s%s: %w", call.Method, call.Host, call.Path, ErrBadAnswer)
		}
		out = append(out, items...)
		if next == "" {
			return out, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("%s %s%s: %w", call.Method, call.Host, call.Path, ErrRepeatedPage)
		}
		seen[next] = true
		call.Query.Set("pageToken", next)
	}
}

// decode reads one optional JSON field into out.
// decode reports whether the field is absent or valid.
func decode(raw json.RawMessage, out any) bool {
	return len(raw) == 0 || json.Unmarshal(raw, out) == nil
}

// guard checks each request that the HTTP client sends.
// guard adds the access token only after the check.
// Only a call to the IAM API gets the token with the IAM scope.
type guard struct{ s *Session }

// RoundTrip refuses a request that is not in the allowed list.
func (g guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if !g.s.allows(req) {
		return nil, ErrNotReadOnly
	}
	source := g.s.token
	if req.URL.Host == HostIAM {
		source = g.s.iam
	}
	token, err := source.Token()
	if err != nil {
		return nil, tokenError(err)
	}
	// A RoundTripper must not change its request.
	req = req.Clone(req.Context())
	token.SetAuthHeader(req)
	if g.s.quota != "" {
		req.Header.Set("X-Goog-User-Project", g.s.quota)
	}
	return g.s.base.RoundTrip(req)
}

// allows reports whether req is in the allowed list.
// allows checks the request as it goes on the wire, so an encoded path does not match.
func (s *Session) allows(req *http.Request) bool {
	u := req.URL
	if u.Scheme != "https" || u.User != nil || req.Host != u.Host || u.EscapedPath() != u.Path {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(s.rules, func(r rule) bool {
		if r.method != req.Method || r.host != u.Host || !matchPath(r.path, u.Path, s.project) {
			return false
		}
		for name := range query {
			if !slices.Contains(r.query, name) {
				return false
			}
		}
		return true
	})
}

// matchPath reports whether path matches pattern for project.
func matchPath(pattern, path, project string) bool {
	want := strings.Split(strings.ReplaceAll(pattern, "{project}", project), "/")
	got := strings.Split(path, "/")
	return slices.EqualFunc(want, got, func(w, g string) bool {
		if w == "{id}" {
			return segment.MatchString(g)
		}
		return w == g
	})
}

// APIError is an API answer with a status other than 200.
// Status and Reason are code words, for example PERMISSION_DENIED and SERVICE_DISABLED.
// APIError does not hold the message of the API, because the message can quote the request.
// An APIError for an API that is not enabled matches ErrAPIDisabled.
type APIError struct {
	Code   int
	Status string
	Reason string
}

// newAPIError reads the code words of an error answer.
// newAPIError ignores an answer that does not have the Google Cloud error format.
func newAPIError(code int, data []byte) *APIError {
	var doc struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	e := &APIError{Code: code}
	if json.Unmarshal(data, &doc) != nil {
		return e
	}
	if statusWord.MatchString(doc.Error.Status) {
		e.Status = doc.Error.Status
	}
	for _, detail := range doc.Error.Details {
		if statusWord.MatchString(detail.Reason) {
			e.Reason = detail.Reason
			break
		}
	}
	return e
}

// Error gives the HTTP status and the code words.
func (e *APIError) Error() string {
	text := fmt.Sprintf("the API answered with status %d", e.Code)
	for _, word := range []string{e.Status, e.Reason} {
		if word != "" {
			text += " " + word
		}
	}
	if err := e.Unwrap(); err != nil {
		text = err.Error() + ": " + text
	}
	return text
}

// Unwrap returns ErrAPIDisabled when the API is not enabled.
// Google gives the same reason when a user credential has no quota project.
func (e *APIError) Unwrap() error {
	if e.Reason == "SERVICE_DISABLED" {
		return ErrAPIDisabled
	}
	return nil
}
