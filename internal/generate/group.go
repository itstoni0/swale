package generate

import (
	"slices"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

type resKey struct {
	typ string
	id  string
}

func components(resources []inventory.Resource) [][]inventory.Resource {
	index := make(map[resKey]int, len(resources))
	for i, res := range resources {
		index[resKey{res.Type, res.ID}] = i
	}
	adj := make([][]int, len(resources))
	for i, res := range resources {
		for _, link := range res.Links {
			if link.Relation != network.RelationMemberOf && link.Relation != network.RelationUses {
				continue
			}
			j, ok := index[resKey{link.TargetType, link.TargetID}]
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
		memberSet[resKey{res.Type, res.ID}] = res
	}
	targets := map[resKey]struct{}{}
	for _, res := range members {
		for _, link := range res.Links {
			if link.Relation != network.RelationMemberOf {
				continue
			}
			key := resKey{link.TargetType, link.TargetID}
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

func assignNames(resources []inventory.Resource) map[resKey]string {
	ordered := slices.Clone(resources)
	slices.SortFunc(ordered, func(a, b inventory.Resource) int {
		return compareRes(a, b)
	})
	used := map[string]int{}
	out := make(map[resKey]string, len(ordered))
	for _, res := range ordered {
		base := unitName(res)
		used[base]++
		name := base
		if used[base] > 1 {
			name = base + "-" + strconv.Itoa(used[base])
		}
		out[resKey{res.Type, res.ID}] = name
	}
	return out
}

func unitName(res inventory.Resource) string {
	kind := sanitize(strings.TrimPrefix(res.Type, "aws_"))
	id := sanitize(res.ID)
	return kind + "-" + id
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
	return strings.Compare(a.ID, b.ID)
}
