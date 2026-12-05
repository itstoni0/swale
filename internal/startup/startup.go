// Package startup loads discovered resources into the inventory store.
// Load runs each discoverer through a read-only session.
// Load writes each resource with the source startup-discovery.
// One failed discoverer does not stop the other discoverers.
// Load makes no AWS write call.
package startup

import (
	"context"
	"errors"
	"fmt"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	// Author is the author on each startup write.
	Author = "swale"

	// Reason is the reason on each startup write.
	Reason = "startup discovery"
)

// These errors tell why Load or AsDiscoverer refused the call.
var (
	ErrNilSession    = errors.New("session is nil")
	ErrNilContext    = errors.New("context is nil")
	ErrNilStore      = errors.New("store is nil")
	ErrNilDiscoverer = errors.New("discoverer is nil")
)

// Discoverer reads resources through the read-only session.
// A Discoverer returns the resources that it found.
type Discoverer func(context.Context, *awsread.Session) ([]inventory.Resource, error)

// Summary is the result of one Load call.
// CountByType holds the number of accepted resources for each type.
// An accepted resource is a resource that Put stored or left unchanged.
// NewVersions holds the number of new versions.
// Unchanged holds the number of resources with the same document.
type Summary struct {
	CountByType map[string]int
	NewVersions int
	Unchanged   int
}

// AsDiscoverer adapts a discovery function to a Discoverer.
// The discovery function returns an inventory.
// Add one line in DefaultDiscoverers to register a discoverer.
func AsDiscoverer(discover func(context.Context, *awsread.Session) (inventory.Inventory, error)) Discoverer {
	return func(ctx context.Context, session *awsread.Session) ([]inventory.Resource, error) {
		if discover == nil {
			return nil, ErrNilDiscoverer
		}
		inv, err := discover(ctx, session)
		if err != nil {
			return nil, err
		}
		return inv.Resources, nil
	}
}

// DefaultDiscoverers returns the discoverers that startup runs.
// Add one line to this list to register a discoverer.
func DefaultDiscoverers() []Discoverer {
	return []Discoverer{
		AsDiscoverer(network.Discover),
		AsDiscoverer(s3.Discover),
		AsDiscoverer(iam.Discover),
		ecs.Discover,
		alb.Discover,
		rds.Discover,
	}
}

// Load runs each discoverer and writes each resource.
// The source is startup-discovery.
// The author is swale.
// The reason is startup discovery.
// One failed discoverer does not stop the other discoverers.
// Load returns the summary and a joined error.
func Load(ctx context.Context, session *awsread.Session, store inventory.Store, discoverers []Discoverer) (Summary, error) {
	if err := ready(ctx, session, store); err != nil {
		return Summary{}, fmt.Errorf("load inventory: %w", err)
	}
	summary := Summary{CountByType: map[string]int{}}
	var errs []error
	for i, discover := range discoverers {
		if err := ctx.Err(); err != nil {
			errs = append(errs, fmt.Errorf("load inventory: %w", err))
			break
		}
		if discover == nil {
			errs = append(errs, fmt.Errorf("load inventory: discoverer %d: %w", i+1, ErrNilDiscoverer))
			continue
		}
		resources, err := discover(ctx, session)
		if err != nil {
			errs = append(errs, fmt.Errorf("load inventory: discoverer %d: %w", i+1, err))
			continue
		}
		putErrs, stop := putResources(ctx, store, resources, &summary)
		errs = append(errs, putErrs...)
		if stop {
			break
		}
	}
	return summary, errors.Join(errs...)
}

// ready checks the arguments for Load.
func ready(ctx context.Context, session *awsread.Session, store inventory.Store) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if session == nil {
		return ErrNilSession
	}
	if store == nil {
		return ErrNilStore
	}
	return nil
}

// putResources writes each resource.
// The bool is true when the context is done and Load must stop.
func putResources(ctx context.Context, store inventory.Store, resources []inventory.Resource, summary *Summary) ([]error, bool) {
	var errs []error
	for _, res := range resources {
		if err := ctx.Err(); err != nil {
			errs = append(errs, fmt.Errorf("load inventory: %w", err))
			return errs, true
		}
		rec, added, err := store.Put(ctx, inventory.Change{
			Resource: res,
			Author:   Author,
			Reason:   Reason,
			Source:   inventory.SourceStartupDiscovery,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("load inventory: put %s/%s: %w", res.Type, res.ID, err))
			continue
		}
		summary.CountByType[rec.Resource.Type]++
		if added {
			summary.NewVersions++
			continue
		}
		summary.Unchanged++
	}
	return errs, false
}
