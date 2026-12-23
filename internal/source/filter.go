package source

import (
	"context"
	"path"
	"regexp"
	"strings"
)

var segment = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func ValidSegment(s string) bool { return segment.MatchString(s) && s != "." && s != ".." }

// InventorySource retains unfiltered identities to distinguish filters from upstream deletion.
type InventorySource interface {
	Inventory(context.Context) (Inventory, error)
}

type Inventory struct {
	All      []Repository
	Selected []Repository
}

type Filter struct {
	IncludeForks, IncludeArchived bool
	Include, Exclude, ExcludeOrgs []string
}

func (f Filter) Apply(repos []Repository) Inventory {
	inv := Inventory{All: repos}
	for _, repo := range repos {
		if (repo.Fork && !f.IncludeForks) || (repo.Archived && !f.IncludeArchived) || (len(f.Include) > 0 && !matches(f.Include, repo)) || matches(f.Exclude, repo) || f.ExcludesOwner(repo.Owner) {
			continue
		}
		inv.Selected = append(inv.Selected, repo)
	}
	return inv
}

func (f Filter) ExcludesOwner(owner string) bool {
	for _, excluded := range f.ExcludeOrgs {
		if strings.EqualFold(owner, excluded) {
			return true
		}
	}
	return false
}

func matches(patterns []string, repo Repository) bool {
	for _, pattern := range patterns {
		name, _ := path.Match(pattern, repo.Name)
		fullName, _ := path.Match(pattern, repo.FullName)
		if name || fullName {
			return true
		}
	}
	return false
}
