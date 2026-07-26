package repohost

import (
	"context"
	"errors"
	"fmt"

	"tangled.org/core/repoident"
)

var ErrUnsupported = errors.New("repository host operation is unsupported")

type CreateRequest struct {
	RepoDid         string
	Path            string
	DefaultBookmark string
	Source          string
}

// Driver owns only hosted repository storage lifecycle. DID, RBAC, aliases,
// records, and compensating actions remain owned by Knot.
type Driver interface {
	Create(context.Context, CreateRequest) error
	Inspect(context.Context, string, string) error
	SetDefaultBookmark(context.Context, string, string, string) error
	Delete(context.Context, string, string) error
	Restore(context.Context, string, string) error
}

type Drivers struct {
	git Driver
	jj  Driver
}

func NewDrivers(git Driver, jj Driver) *Drivers {
	return &Drivers{git: git, jj: jj}
}

func (d *Drivers) For(vcs repoident.VCS) (Driver, error) {
	switch vcs {
	case repoident.VCSGit:
		return d.git, nil
	case repoident.VCSJujutsu:
		if d.jj == nil {
			return nil, fmt.Errorf("native Jujutsu hosting is not configured")
		}
		return d.jj, nil
	default:
		return nil, fmt.Errorf("no repository host driver for %q", vcs)
	}
}
