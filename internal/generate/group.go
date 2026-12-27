package generate

import (
	"slices"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

// resKey identifies one resource.
// The key holds the account and the Region, because one name can exist in each Region.
type resKey struct {
	account string
	region  string
	typ     string
	id      string
}

func keyOf(res inventory.Resource) resKey {
	return resKey{res.Account, res.Region, res.Type, res.ID}
}

// targetKey returns the key of the resource that link of res names.
// A link is to a resource in the same account and Region.
func targetKey(res inventory.Resource, link inventory.Link) resKey {
	return resKey{res.Account, res.Region, link.TargetType, link.TargetID}
}

// components returns the groups of linked resources.
// Each resource of a group has the same account and Region, because a root has one provider block.
func components(resources []inventory.Resource) [][]inventory.Resource {
	index := make(map[resKey]int, len(resources))
	for i, res := range resources {
		index[keyOf(res)] = i
	}
	adj := make([][]int, len(resources))
	for i, res := range resources {
		for _, link := range res.Links {
			if link.Relation != network.RelationMemberOf && link.Relation != network.RelationUses {
				continue
			}
			j, ok := index[targetKey(res, link)]
			if !ok || j == i {
				continue
			}
			adj[i] = append(adj[i], j)
			adj[j] = append(adj[j], i)
		}
	}
	seen := make([]bool, len(resources))
	var groups [][]inventory.Resource
	for i := range resources {
		if seen[i] {
			continue
		}
		stack := []int{i}
		seen[i] = true
		var group []inventory.Resource
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			group = append(group, resources[n])
			for _, j := range adj[n] {
				if seen[j] {
					continue
				}
				seen[j] = true
				stack = append(stack, j)
			}
		}
		slices.SortFunc(group, func(a, b inventory.Resource) int {
			return compareRes(a, b)
		})
		groups = append(groups, group)
	}
	slices.SortFunc(groups, func(a, b []inventory.Resource) int {
		return compareRes(a[0], b[0])
	})
	return groups
}

func stackRoot(members []inventory.Resource) inventory.Resource {
	memberSet := make(map[resKey]inventory.Resource, len(members))
	for _, res := range members {
		memberSet[keyOf(res)] = res
	}
	targets := map[resKey]struct{}{}
	for _, res := range members {
		for _, link := range res.Links {
			if link.Relation != network.RelationMemberOf {
				continue
			}
			key := targetKey(res, link)
			if _, ok := memberSet[key]; ok {
				targets[key] = struct{}{}
			}
		}
	}
	candidates := members
	if len(targets) > 0 {
		candidates = make([]inventory.Resource, 0, len(targets))
		for key := range targets {
			candidates = append(candidates, memberSet[key])
		}
	}
	slices.SortFunc(candidates, func(a, b inventory.Resource) int {
		return compareRes(a, b)
	})
	return candidates[0]
}

// assignNames gives each resource a different name.
// The name is a directory name, a file name, and a Terraform identifier.
func assignNames(resources []inventory.Resource) map[resKey]string {
	ordered := slices.Clone(resources)
	slices.SortFunc(ordered, func(a, b inventory.Resource) int {
		return compareRes(a, b)
	})
	used := map[string]bool{}
	out := make(map[resKey]string, len(ordered))
	for _, res := range ordered {
		base := unitName(res)
		name := base
		for n := 2; used[name]; n++ {
			name = base + "-" + strconv.Itoa(n)
		}
		used[name] = true
		out[keyOf(res)] = name
	}
	return out
}

// unitName returns the name of res from its type and ID.
// Terraform reads a file whose name ends with _override.tf as an override file and not as a normal file.
// A name thus does not end with _override.
func unitName(res inventory.Resource) string {
	name := sanitize(strings.TrimPrefix(res.Type, "aws_")) + "-" + sanitize(res.ID)
	if base, ok := strings.CutSuffix(name, "_override"); ok {
		return base + "-override"
	}
	return name
}

func sanitize(value string) string {
	value = strings.ToLower(value)
	var b strings.Builder
	dash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "resource"
	}
	return out
}

func compareRes(a, b inventory.Resource) int {
	if a.Type != b.Type {
		return strings.Compare(a.Type, b.Type)
	}
	if a.ID != b.ID {
		return strings.Compare(a.ID, b.ID)
	}
	if a.Region != b.Region {
		return strings.Compare(a.Region, b.Region)
	}
	return strings.Compare(a.Account, b.Account)
}
