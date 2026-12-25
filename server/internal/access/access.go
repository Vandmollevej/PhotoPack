// Package access decides what a user may do with a folder.
//
// The rights come from DSM (see docs/NAS-TEST-PLAN.md), except Share, which DSM does not have and PhotoPack adds.
// Being an administrator gives no access to the content of a folder.
package access

import (
	"context"
	"errors"
)

// Right is one of the four rights.
type Right string

// The four rights of a folder.
const (
	Read   Right = "read"
	Upload Right = "upload"
	Delete Right = "delete"
	Share  Right = "share"
)

// Rights is what a user may do in one folder.
type Rights struct {
	Read, Upload, Delete, Share bool
}

// Has reports whether the right is given.
func (r Rights) Has(x Right) bool {
	switch x {
	case Read:
		return r.Read
	case Upload:
		return r.Upload
	case Delete:
		return r.Delete
	case Share:
		return r.Share
	}
	return false
}

// User is a logged-in DSM account.
type User struct {
	ID     string
	Name   string
	Admin  bool
	Groups []string
}

// FolderID identifies an attached folder.
type FolderID string

var (
	// ErrNotFound is returned when the user may not read the folder: for that user it does not exist.
	ErrNotFound = errors.New("not found")
	// ErrForbidden is returned when the user may read the folder but lacks the needed right.
	ErrForbidden = errors.New("forbidden")
)

// Provider tells what a user may do in a folder. The DSM implementation asks DSM; tests use Fake.
type Provider interface {
	Rights(ctx context.Context, u User, f FolderID) (Rights, error)
}

// Authorize checks that u has the right need in folder f.
// Without Read the folder is hidden (ErrNotFound), so its existence is never revealed.
func Authorize(ctx context.Context, p Provider, u User, f FolderID, need Right) error {
	r, err := p.Rights(ctx, u, f)
	if err != nil {
		return err
	}
	if !r.Read {
		return ErrNotFound
	}
	if !r.Has(need) {
		return ErrForbidden
	}
	return nil
}

// Visible returns the folders u may read, in the given order.
func Visible(ctx context.Context, p Provider, u User, folders []FolderID) ([]FolderID, error) {
	var out []FolderID
	for _, f := range folders {
		r, err := p.Rights(ctx, u, f)
		if err != nil {
			return nil, err
		}
		if r.Read {
			out = append(out, f)
		}
	}
	return out, nil
}

// Fake is a Provider for tests: the rights are listed per user ID and folder. Admin gives nothing.
type Fake struct {
	Grants map[string]map[FolderID]Rights
}

// Rights implements Provider.
func (f Fake) Rights(_ context.Context, u User, folder FolderID) (Rights, error) {
	return f.Grants[u.ID][folder], nil
}
