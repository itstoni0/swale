// Package gcptest gives a fake Google Cloud to a test.
// A test that uses this package does not call Google Cloud.
package gcptest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/gcpread"
)

// Token is the access token that Transport puts in the environment.
const Token = "ya29.fake-token"

// Transport starts a server for handler and returns a transport that sends each request to it.
// The handler sees the original host in Request.Host.
// Transport also sets the environment, so that a session uses Token and no credential of the machine.
func Transport(t testing.TB, handler http.Handler) http.RoundTripper {
	t.Helper()
	t.Setenv(gcpread.TokenEnv, Token)
	t.Setenv(gcpread.QuotaEnv, "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", os.DevNull)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return redirect{address: strings.TrimPrefix(server.URL, "http://"), client: server.Client().Transport}
}

// redirect sends each request to address.
type redirect struct {
	address string
	client  http.RoundTripper
}

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Host = req.URL.Host
	req.URL.Scheme, req.URL.Host = "http", r.address
	return r.client.RoundTrip(req)
}
