// Package generate writes plain Terraform roots for unmanaged resources.
//
// A unit is the code for one resource, which is a module block or a resource block with its import blocks.
// A root is one directory that holds one unit, or the units of linked resources.
//
// Write reads an inventory and a catalog.
// Write fills module inputs from inventory attributes.
// Write puts linked resources of one account and Region into one root.
// Write gives each root a terraform block and a provider block, but no backend.
// Write does not write a secret value.
// Write does not replace an existing file.
package generate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Write refused the call.
var (
	ErrEmptyDir     = errors.New("output path is empty")
	ErrNotDirectory = errors.New("output path is not a directory")
	ErrExists       = errors.New("output file exists")
	ErrConvert      = errors.New("value does not convert")
	ErrResource     = errors.New("resource is not valid")
	ErrNoARN        = errors.New("resource ARN is empty")
	ErrNoAccount    = errors.New("resource has no AWS account ID")
	ErrNoRegion     = errors.New("resource has no Region")
	ErrNoMapping    = errors.New("no catalog entry for the resource type")
)

// reasonNoEntry is the reason for a resource whose type is not in the catalog.
const reasonNoEntry = "catalog has no entry"

// Report is the result of one generation.
// Files holds the path of each file, and Roots holds the directory of each Terraform root.
// Stacks holds each root that has more than one resource.
type Report struct {
	Files    []string
	Roots    []string
	Stacks   []string
	Unmapped []Item
	Skipped  []Item
}

// Item is one skipped resource or one unmapped attribute.
type Item struct {
	Type   string
	ID     string
	Name   string
	Reason string
}

type planned struct {
	rel  string
	body string
}

// Write writes Terraform roots for unmanaged resources.
// Write reads inv and mapping.
// Write creates files under dir.
// Write does not change inv.
// Write returns ErrExists when a target file is already present or when the directory of a root holds a different file.
// Terraform reads each file in the directory, so a different file could change the plan of the root.
// The error text contains that path.
// Write returns ErrConvert when a value does not convert.
// Write does not write a file when it returns one of these errors.
// Write returns ErrNoMapping when inv has an unmanaged Google Cloud resource whose type has no catalog entry.
// In that case Write also writes the roots of the other resources and returns the report.
func Write(dir string, inv inventory.Inventory, mapping catalog.Mapping) (Report, error) {
	if strings.TrimSpace(dir) == "" {
		return Report{}, fmt.Errorf("generate roots: %w", ErrEmptyDir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	switch {
	case err == nil && !info.IsDir():
		return Report{}, fmt.Errorf("generate roots: %w: %s", ErrNotDirectory, dir)
	case err != nil && !os.IsNotExist(err):
		return Report{}, fmt.Errorf("generate roots: %w", err)
	}
	if err := catalog.Validate(mapping); err != nil {
		return Report{}, fmt.Errorf("generate roots: %w", err)
	}

	selected, skipped, err := selectResources(inv, mapping)
	if err != nil {
		return Report{}, err
	}
	files, report, err := plan(selected, mapping)
	if err != nil {
		return Report{}, err
	}
	report.Skipped = skipped
	sortReport(&report)
	if err := checkEmpty(dir, report.Roots); err != nil {
		return Report{}, err
	}
	if err := writeFiles(dir, files); err != nil {
		return Report{}, err
	}
	return report, unmappedTypes(report.Skipped)
}

// unmappedTypes returns ErrNoMapping with each Google Cloud type that has no catalog entry.
// An AWS type without a catalog entry is only in the report.
func unmappedTypes(skipped []Item) error {
	var types []string
	for _, item := range skipped {
		if item.Reason == reasonNoEntry && strings.HasPrefix(item.Type, "google_") {
			types = append(types, item.Type)
		}
	}
	if len(types) == 0 {
		return nil
	}
	// The items are in type order.
	return fmt.Errorf("generate roots: %w: %s: Swale wrote only the roots of the other resources", ErrNoMapping, strings.Join(slices.Compact(types), ", "))
}

func selectResources(inv inventory.Inventory, mapping catalog.Mapping) ([]inventory.Resource, []Item, error) {
	var selected []inventory.Resource
	var skipped []Item
	for _, res := range inv.Resources {
		if res.Type == "" || res.ID == "" {
			return nil, nil, fmt.Errorf("generate roots: %w", ErrResource)
		}
		switch res.Managed {
		case inventory.StatusManaged:
			skipped = append(skipped, Item{Type: res.Type, ID: res.ID, Reason: "resource is managed"})
			continue
		case inventory.StatusUnknown:
			skipped = append(skipped, Item{Type: res.Type, ID: res.ID, Reason: "resource is unknown"})
			continue
		case inventory.StatusUnmanaged:
		default:
			return nil, nil, fmt.Errorf("generate roots: %s %s: %w", res.Type, res.ID, ErrResource)
		}
		entry, ok := mapping.Lookup(res.Type)
		if !ok {
			skipped = append(skipped, Item{Type: res.Type, ID: res.ID, Reason: reasonNoEntry})
			continue
		}
		if entry.Address == "" {
			skipped = append(skipped, Item{Type: res.Type, ID: res.ID, Reason: "entry has no resource address"})
			continue
		}
		selected = append(selected, res)
	}
	return selected, skipped, nil
}

func plan(selected []inventory.Resource, mapping catalog.Mapping) ([]planned, Report, error) {
	names := assignNames(selected)
	var files []planned
	var report Report
	for _, group := range components(selected) {
		root := names[keyOf(group[0])]
		if len(group) > 1 {
			root = "stack-" + names[keyOf(stackRoot(group))]
			report.Stacks = append(report.Stacks, root)
		}
		report.Roots = append(report.Roots, root)
		for _, res := range group {
			entry, _ := mapping.Lookup(res.Type)
			body, consumed, err := unitFile(res, entry, names[keyOf(res)])
			if err != nil {
				return nil, Report{}, err
			}
			report.Unmapped = append(report.Unmapped, numberedItems(res, consumed)...)
			name := "main"
			if len(group) > 1 {
				name = names[keyOf(res)]
			}
			files = append(files, planned{rel: root + "/" + name + ".tf", body: body})
		}
		// Each resource of the group has the same account and Region.
		account, region, err := scopeOf(group[0])
		if err != nil {
			return nil, Report{}, err
		}
		files = append(files, planned{rel: root + "/providers.tf", body: providersFile(account, region)})
	}
	slices.SortFunc(files, func(a, b planned) int {
		return strings.Compare(a.rel, b.rel)
	})
	report.Files = make([]string, len(files))
	for i, file := range files {
		report.Files[i] = file.rel
	}
	return files, report, nil
}

// accountID matches an AWS account ID.
var accountID = regexp.MustCompile(`^[0-9]{12}$`)

// iamRegions holds the Region of the IAM control plane for each AWS partition.
var iamRegions = map[string]string{
	"aws":        "us-east-1",
	"aws-cn":     "cn-north-1",
	"aws-us-gov": "us-gov-west-1",
}

// scopeOf returns the account and the Region for the provider block of res.
// An IAM resource is global, so the inventory has no Region for it.
// The provider needs a Region, and it reads IAM through the same endpoint from each Region of a partition.
// scopeOf thus uses the Region of the IAM control plane, which it finds from the partition in the ARN.
// A different resource with no Region is an error, because a guess could read a different resource.
func scopeOf(res inventory.Resource) (account, region string, err error) {
	if !accountID.MatchString(res.Account) {
		return "", "", fmt.Errorf("generate roots: %s %s: %w", res.Type, res.ID, ErrNoAccount)
	}
	region = res.Region
	if region == "" && strings.HasPrefix(res.Type, "aws_iam_") {
		partition, _, _ := strings.Cut(strings.TrimPrefix(res.ARN, "arn:"), ":")
		region = iamRegions[partition]
	}
	if region == "" {
		return "", "", fmt.Errorf("generate roots: %s %s: %w", res.Type, res.ID, ErrNoRegion)
	}
	return res.Account, region, nil
}

func sortReport(report *Report) {
	slices.Sort(report.Stacks)
	slices.Sort(report.Roots)
	sortItems(report.Unmapped)
	sortItems(report.Skipped)
}

func sortItems(items []Item) {
	slices.SortFunc(items, func(a, b Item) int {
		if a.Type != b.Type {
			return strings.Compare(a.Type, b.Type)
		}
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.Reason, b.Reason)
	})
}

// exclusiveFile is one new file opened with O_EXCL.
type exclusiveFile interface {
	WriteString(string) (int, error)
	Sync() error
	Close() error
}

// openExclusive creates a new file.
// It fails when the file already exists.
var openExclusive = func(path string) (exclusiveFile, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
}

// importID returns the Terraform import id.
// aws_lb, aws_lb_target_group, and aws_ecs_task_definition import by ARN.
// aws_lb_listener stores that ARN in the resource ID.
func importID(res inventory.Resource) (string, error) {
	switch res.Type {
	case alb.TypeLoadBalancer, alb.TypeTargetGroup, ecs.TypeTaskDefinition:
		arn := strings.TrimSpace(res.ARN)
		if arn == "" {
			return "", fmt.Errorf("generate roots: %s %s: %w", res.Type, res.ID, ErrNoARN)
		}
		return arn, nil
	default:
		return res.ID, nil
	}
}

// checkEmpty returns ErrExists when the directory of a root holds a file.
func checkEmpty(dir string, roots []string) error {
	for _, root := range roots {
		path := filepath.Join(dir, root)
		entries, err := os.ReadDir(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("generate roots: %w", err)
		}
		if len(entries) > 0 {
			return fmt.Errorf("generate roots: %w: %s", ErrExists, filepath.Join(path, entries[0].Name()))
		}
	}
	return nil
}

func writeFiles(dir string, files []planned) error {
	if len(files) == 0 {
		return nil
	}
	var created []string
	for _, file := range files {
		path := filepath.Join(dir, filepath.FromSlash(file.rel))
		if err := writeOne(path, file.body); err != nil {
			for _, newPath := range created {
				err = errors.Join(err, os.Remove(newPath))
			}
			return err
		}
		created = append(created, path)
	}
	return nil
}

func writeOne(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("generate roots: %w", err)
	}
	f, err := openExclusive(path)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("generate roots: %w: %s", ErrExists, path)
		}
		return fmt.Errorf("generate roots: %w", err)
	}
	_, err = f.WriteString(body)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		removeErr := os.Remove(path)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		return fmt.Errorf("generate roots: %w", errors.Join(err, removeErr))
	}
	return nil
}
