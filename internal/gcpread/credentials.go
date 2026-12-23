package gcpread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	// TokenEnv is the environment variable that holds an access token.
	// The Terraform provider for Google Cloud reads the same variable.
	TokenEnv = "GOOGLE_OAUTH_ACCESS_TOKEN"

	// QuotaEnv is the environment variable that holds the quota project.
	QuotaEnv = "GOOGLE_CLOUD_QUOTA_PROJECT"

	// scope is the read-only OAuth scope of the access token.
	scope = "https://www.googleapis.com/auth/cloud-platform.read-only"
)

// credentials returns the token source and the quota project.
// The token comes from TokenEnv, or else from Application Default Credentials.
// The quota project comes from QuotaEnv, or else from the credential file.
// The calls that get a token use base and not the guard, because they go to a token server.
func credentials(ctx context.Context, base http.RoundTripper) (oauth2.TokenSource, string, error) {
	quota := strings.TrimSpace(os.Getenv(QuotaEnv))
	var source oauth2.TokenSource
	if token := strings.TrimSpace(os.Getenv(TokenEnv)); token != "" {
		source = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	} else {
		found, err := google.FindDefaultCredentials(context.WithValue(ctx, oauth2.HTTPClient, httpClient(base)), scope)
		if err != nil {
			return nil, "", fmt.Errorf("%w: set %s or configure Application Default Credentials: %w", ErrToken, TokenEnv, err)
		}
		source = found.TokenSource
		if quota == "" {
			quota = fileQuota(found.JSON)
		}
	}
	if quota != "" {
		if err := CheckProject(quota); err != nil {
			return nil, "", fmt.Errorf("quota project: %w", err)
		}
	}
	return source, quota, nil
}

// fileQuota returns the quota project of a credential file.
// Credentials from the metadata server have no file.
func fileQuota(data []byte) string {
	var file struct {
		QuotaProject string `json:"quota_project_id"`
	}
	_ = json.Unmarshal(data, &file)
	return file.QuotaProject
}

// tokenError returns an error for a failed token call.
// The cause can quote the answer of the token server, so the error holds only the HTTP status.
func tokenError(err error) error {
	detail := "the token call failed"
	var answer *oauth2.RetrieveError
	if errors.As(err, &answer) && answer.Response != nil {
		detail = fmt.Sprintf("the token server answered with status %d", answer.Response.StatusCode)
	}
	return fmt.Errorf("%w: %s: renew the credentials", ErrToken, detail)
}
