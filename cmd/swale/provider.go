package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/scan"
)

// These are the values of the -provider flag.
const (
	providerAWS = "aws"
	providerGCP = "gcp"
)

// gcpTransport sends each Google Cloud call.
// Tests replace it, so that they do not call Google Cloud.
var gcpTransport = http.DefaultTransport

// providerFlags adds the flags that select the cloud of a scan to fs.
func (w *workspace) providerFlags(fs *flag.FlagSet) {
	fs.StringVar(&w.provider, "provider", providerAWS, "cloud `provider` of the scan: aws or gcp")
	fs.StringVar(&w.project, "project", "", "Google Cloud project `ID` that the scan reads; only for -provider gcp")
}

// checkProvider checks the provider and the project.
// An empty provider means AWS.
func (w workspace) checkProvider() error {
	switch w.provider {
	case "", providerAWS:
		if w.project != "" {
			return errors.New("-project needs -provider gcp")
		}
		return nil
	case providerGCP:
		if w.project == "" {
			return errors.New("-provider gcp needs -project")
		}
		return gcpread.CheckProject(w.project)
	}
	return fmt.Errorf("unknown provider %q: use aws or gcp", w.provider)
}

// target opens the read-only session of the provider.
// target returns the sources and the scope of one scan.
func (w workspace) target(ctx context.Context) ([]scan.Source, scan.Scope, error) {
	if w.provider == providerGCP {
		session, err := gcpread.Open(ctx, gcpread.Settings{Project: w.project, Transport: gcpTransport})
		if err != nil {
			return nil, scan.Scope{}, err
		}
		return scan.GCPSources(session), scan.Scope{Account: session.Project()}, nil
	}
	session, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		return nil, scan.Scope{}, err
	}
	caller, err := callerOf(ctx, session)
	if err != nil {
		return nil, scan.Scope{}, err
	}
	return sources(session), scan.Scope{Account: caller.AccountID, Region: caller.Region}, nil
}
