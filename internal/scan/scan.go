// Package scan reads the supported cloud resources and writes them to the inventory store.
// A scan does not know the cloud of a source.
// AWSSources and GCPSources bind each source to the read-only session of its cloud.
// One scan marks the managed status of each resource once.
// One scan records a removal for each stored resource that discovery no longer finds.
// A global resource, such as an IAM role, has the account scope and no Region.
// A scan makes no write call to a cloud.
package scan

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/discover/firebase"
	"github.com/itstoni0/swale/internal/discover/gcp"
	"github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	// Author is the author on each scan write.
	Author = "swale"

	// ReasonStartup is the reason on each write of the first scan of a store.
	ReasonStartup = "startup discovery"

	// ReasonPoll is the reason on each write of a later scan.
	ReasonPoll = "scheduled discovery"

	// ReasonRemoved is the reason on each removal.
	ReasonRemoved = "discovery did not find the resource"
)

// These errors tell why Run refused the call.
var (
	ErrNilContext     = errors.New("context is nil")
	ErrNilStore       = errors.New("store is nil")
	ErrNilMarker      = errors.New("marker is nil")
	ErrNilDiscoverer  = errors.New("discoverer is nil")
	ErrEmptyScope     = errors.New("scope account or Region is empty")
	ErrNoTypes        = errors.New("source owns no resource type")
	ErrDuplicateType  = errors.New("two sources own the same resource type")
	ErrUnexpectedType = errors.New("source returned a resource type that it does not own")
	ErrOutOfScope     = errors.New("source returned a resource outside the scan scope")
	ErrGlobalNotOwned = errors.New("source marks a resource type global that it does not own")
)

// Discoverer reads the resources of one source.
// Bind and AsDiscoverer make a Discoverer that holds the read-only session of its cloud.
type Discoverer func(context.Context) ([]inventory.Resource, error)

// Source is one discoverer and the resource types that it owns.
// A scan records a removal only for a type that a source owns.
// A scan records that removal only when the source completed without an error.
// Global holds the owned types that have the account scope, such as an IAM role.
// A resource of a global type has no Region.
// The scan clears the Region of each resource of a global type.
// A scan of each Region thus writes the same document for a global resource.
type Source struct {
	Name   string
	Types  []string
	Global []string
	Read   Discoverer
}

// Marker sets the managed status of each resource.
// A Marker returns a new inventory and leaves its input unchanged.
type Marker func(context.Context, inventory.Inventory) (inventory.Inventory, error)

// Scope is the account and the Region that one scan reads.
// For AWS, Account is the account ID.
// For Google Cloud, Account is the project ID and Region is empty.
// Region can be empty only when each source type is global.
// A scan records a removal only for a stored resource in this scope.
// A resource of a global type is in the scope when it is in the account.
type Scope struct {
	Account string
	Region  string
}

// Request is the input of one scan.
// A zero Time makes Run use the current time in UTC for each write.
type Request struct {
	Store   inventory.Store
	Sources []Source
	Mark    Marker
	Scope   Scope
	Time    time.Time
}

// Summary is the result of one scan.
// Source is startup-discovery when the store had no present resource before the scan.
// Source is poll for each later scan.
// Counts holds the number of present resources for each type that a source read.
// Added, Changed, and Removed hold stable resource IDs in order.
// Failed holds the names of the sources that returned an error.
// Scope is the scope of the scan.
// Read holds, in order, each type that the scan read and wrote to the store without an error.
// Read is empty when the scan stopped before its end.
// The JSON of a summary does not hold Scope and Read.
type Summary struct {
	Source    string         `json:"source"`
	Time      time.Time      `json:"time"`
	Counts    map[string]int `json:"counts"`
	Added     []string       `json:"added"`
	Changed   []string       `json:"changed"`
	Removed   []string       `json:"removed"`
	Unchanged int            `json:"unchanged"`
	Failed    []string       `json:"failed"`
	Scope     Scope          `json:"-"`
	Read      []string       `json:"-"`
}

// Bind gives session to a discovery function that returns a resource list.
func Bind[S any](session S, discover func(context.Context, S) ([]inventory.Resource, error)) Discoverer {
	return func(ctx context.Context) ([]inventory.Resource, error) {
		return discover(ctx, session)
	}
}

// AsDiscoverer gives session to a discovery function that returns an inventory.
func AsDiscoverer[S any](session S, discover func(context.Context, S) (inventory.Inventory, error)) Discoverer {
	return func(ctx context.Context) ([]inventory.Resource, error) {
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

// AWSSources returns the sources that each scan of an AWS account runs.
// Add one entry to this list to register a source.
func AWSSources(session *awsread.Session) []Source {
	return []Source{
		{Name: "network", Read: AsDiscoverer(session, network.Discover), Types: []string{
			network.TypeVPC, network.TypeSubnet, network.TypeRouteTable,
			network.TypeInternetGateway, network.TypeNATGateway, network.TypeSecurityGroup,
		}},
		{Name: "s3", Read: AsDiscoverer(session, s3.Discover), Types: []string{s3.TypeBucket, s3.TypeAccountPublicAccessBlock}, Global: []string{s3.TypeAccountPublicAccessBlock}},
		{Name: "iam", Read: AsDiscoverer(session, iam.Discover), Types: []string{iam.TypeRole}, Global: []string{iam.TypeRole}},
		{Name: "ecs", Read: Bind(session, ecs.Discover), Types: []string{ecs.TypeCluster, ecs.TypeService, ecs.TypeTaskDefinition}},
		{Name: "alb", Read: Bind(session, alb.Discover), Types: []string{alb.TypeLoadBalancer, alb.TypeListener, alb.TypeTargetGroup}},
		{Name: "rds", Read: Bind(session, rds.Discover), Types: []string{rds.TypeDBInstance, rds.TypeDBSubnetGroup}},
	}
}

// GCPSources returns the sources that each scan of a Google Cloud project runs.
// Add one entry to this list to register a source.
// Each type is global, because the scan scope of Google Cloud is the project.
// Each part of the project that has its own permission is its own source.
// A disabled API or a missing permission thus fails only the source that needs it.
func GCPSources(session *gcpread.Session) []Source {
	out := []Source{
		{Name: "project", Read: Bind(session, gcp.Discover), Types: []string{gcp.TypeProject, gcp.TypeService}},
		{Name: "firebase", Read: Bind(session, firebase.Discover), Types: []string{firebase.TypeProject, firebase.TypeAndroidApp, firebase.TypeAppleApp}},
		{Name: "api-keys", Read: Bind(session, gcp.DiscoverAPIKeys), Types: []string{gcp.TypeAPIKey}},
		{Name: "service-accounts", Read: Bind(session, gcp.DiscoverServiceAccounts), Types: []string{gcp.TypeServiceAccount, gcp.TypeServiceAccountKey}},
		{Name: "custom-roles", Read: Bind(session, gcp.DiscoverRoles), Types: []string{gcp.TypeCustomRole}},
		{Name: "project-iam", Read: Bind(session, gcp.DiscoverMembers), Types: []string{gcp.TypeIAMMember}},
	}
	for i := range out {
		out[i].Global = out[i].Types
	}
	return out
}

// Run does one scan.
// Run reads each source, marks the managed status once, and then writes to the store.
// A failed source does not stop the other sources, and Run records no removal for its types.
// When Mark fails, Run writes nothing.
// Run returns the summary and a joined error.
func Run(ctx context.Context, req Request) (Summary, error) {
	if err := ready(ctx, req); err != nil {
		return Summary{}, fmt.Errorf("scan: %w", err)
	}
	when := req.Time
	if when.IsZero() {
		when = time.Now()
	}
	summary := Summary{
		Time:    when.UTC(),
		Counts:  map[string]int{},
		Added:   []string{},
		Changed: []string{},
		Removed: []string{},
		Failed:  []string{},
		Scope:   req.Scope,
	}
	before, err := inventory.Current(ctx, req.Store)
	if err != nil {
		return Summary{}, fmt.Errorf("scan: %w", err)
	}
	summary.Source = inventory.SourcePoll
	reason := ReasonPoll
	if len(before) == 0 {
		summary.Source, reason = inventory.SourceStartupDiscovery, ReasonStartup
	}

	global := globalTypes(req.Sources)
	found, complete, errs := read(ctx, req, global, &summary)
	if err := ctx.Err(); err != nil {
		return summary, fmt.Errorf("scan: %w", errors.Join(append(errs, err)...))
	}
	marked, err := req.Mark(ctx, inventory.Inventory{Resources: found})
	if err != nil {
		return summary, fmt.Errorf("scan: mark managed status: %w", errors.Join(append(errs, err)...))
	}

	present := make(map[string]bool, len(before))
	for _, rec := range before {
		present[rec.ID] = true
	}
	seen := map[string]bool{}
	notWritten := map[string]bool{}
	for _, res := range marked.Resources {
		if err := ctx.Err(); err != nil {
			return summary, fmt.Errorf("scan: %w", errors.Join(append(errs, err)...))
		}
		id, err := inventory.ResourceID(res)
		if err != nil {
			errs = append(errs, fmt.Errorf("scan: %w", err))
			notWritten[res.Type] = true
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		summary.Counts[res.Type]++
		_, added, err := req.Store.Put(ctx, inventory.Change{
			Resource: res, Author: Author, Reason: reason, Source: summary.Source, Time: summary.Time,
		})
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("scan: put %s: %w", id, err))
			notWritten[res.Type] = true
		case !added:
			summary.Unchanged++
		case present[id]:
			summary.Changed = append(summary.Changed, id)
		default:
			summary.Added = append(summary.Added, id)
		}
	}

	for _, rec := range before {
		if err := ctx.Err(); err != nil {
			return summary, fmt.Errorf("scan: %w", errors.Join(append(errs, err)...))
		}
		if seen[rec.ID] || !complete[rec.Resource.Type] || !inScope(rec.Resource, req.Scope, global) {
			continue
		}
		_, added, err := req.Store.Remove(ctx, inventory.Removal{
			ID: rec.ID, Author: Author, Reason: ReasonRemoved, Source: summary.Source, Time: summary.Time,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("scan: remove %s: %w", rec.ID, err))
			notWritten[rec.Resource.Type] = true
			continue
		}
		if added {
			summary.Removed = append(summary.Removed, rec.ID)
		}
	}
	slices.Sort(summary.Added)
	slices.Sort(summary.Changed)
	slices.Sort(summary.Removed)
	for _, typ := range slices.Sorted(maps.Keys(complete)) {
		if !notWritten[typ] {
			summary.Read = append(summary.Read, typ)
		}
	}
	return summary, errors.Join(errs...)
}

// globalTypes returns the set of global types of sources.
func globalTypes(sources []Source) map[string]bool {
	global := map[string]bool{}
	for _, src := range sources {
		for _, typ := range src.Global {
			global[typ] = true
		}
	}
	return global
}

// read runs each source.
// read returns the resources, the types of each source that completed, and the source errors.
// Each returned resource of a global type has no Region.
func read(ctx context.Context, req Request, global map[string]bool, summary *Summary) ([]inventory.Resource, map[string]bool, []error) {
	var found []inventory.Resource
	var errs []error
	complete := map[string]bool{}
	for _, src := range req.Sources {
		if ctx.Err() != nil {
			break
		}
		resources, err := src.Read(ctx)
		if err == nil {
			err = owned(src, resources, req.Scope, global)
		}
		if err != nil {
			summary.Failed = append(summary.Failed, src.Name)
			errs = append(errs, fmt.Errorf("scan: source %s: %w", src.Name, err))
			continue
		}
		for _, typ := range src.Types {
			complete[typ] = true
		}
		for _, res := range resources {
			if global[res.Type] {
				res.Region = ""
			}
			found = append(found, res)
		}
	}
	return found, complete, errs
}

// owned checks that each resource has a type that src owns and is in scope.
func owned(src Source, resources []inventory.Resource, scope Scope, global map[string]bool) error {
	for _, res := range resources {
		if !slices.Contains(src.Types, res.Type) {
			return fmt.Errorf("%w: %s", ErrUnexpectedType, res.Type)
		}
		if !inScope(res, scope, global) {
			return fmt.Errorf("%w: %s/%s in %s %s", ErrOutOfScope, res.Type, res.ID, res.Account, res.Region)
		}
	}
	return nil
}

// inScope reports whether res is in the account and the Region of scope.
// A resource of a global type is in scope when it is in the account.
// The Region of a global resource is not part of the check.
// A store from an earlier release can keep a Region on a global resource.
func inScope(res inventory.Resource, scope Scope, global map[string]bool) bool {
	if res.Account != scope.Account {
		return false
	}
	return global[res.Type] || res.Region == scope.Region
}

// ready checks the arguments for Run.
func ready(ctx context.Context, req Request) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case req.Store == nil:
		return ErrNilStore
	case req.Mark == nil:
		return ErrNilMarker
	case req.Scope.Account == "":
		return ErrEmptyScope
	}
	types := map[string]bool{}
	for i, src := range req.Sources {
		if src.Read == nil {
			return fmt.Errorf("source %d %q: %w", i+1, src.Name, ErrNilDiscoverer)
		}
		if len(src.Types) == 0 {
			return fmt.Errorf("source %d %q: %w", i+1, src.Name, ErrNoTypes)
		}
		for _, typ := range src.Types {
			if types[typ] {
				return fmt.Errorf("source %d %q: %w: %s", i+1, src.Name, ErrDuplicateType, typ)
			}
			types[typ] = true
			if req.Scope.Region == "" && !slices.Contains(src.Global, typ) {
				return fmt.Errorf("source %d %q: %w: %s is not global", i+1, src.Name, ErrEmptyScope, typ)
			}
		}
		for _, typ := range src.Global {
			if !slices.Contains(src.Types, typ) {
				return fmt.Errorf("source %d %q: %w: %s", i+1, src.Name, ErrGlobalNotOwned, typ)
			}
		}
	}
	return nil
}
