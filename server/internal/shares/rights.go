package shares

import (
	"context"
	"slices"
	"strings"

	"github.com/Vandmollevej/PhotoPack/server/internal/access"
)

// Grant names who may share in a folder. An empty grant means the default: everyone who may add photos to it.
type Grant struct {
	Users, Groups []string
}

// Empty reports whether nobody has been named.
func (g Grant) Empty() bool { return len(g.Users) == 0 && len(g.Groups) == 0 }

// Grant returns who has been named for the folder.
func (s *Service) Grant(ctx context.Context, folderID string) (Grant, error) {
	var g Grant
	var err error
	if g.Users, err = s.strings(ctx, `SELECT name FROM share_grants WHERE folder_id = ? AND kind = 'user' ORDER BY name`, folderID); err != nil {
		return Grant{}, err
	}
	g.Groups, err = s.strings(ctx, `SELECT name FROM share_grants WHERE folder_id = ? AND kind = 'group' ORDER BY name`, folderID)
	return g, err
}

// SetGrant replaces who is named for the folder.
func (s *Service) SetGrant(ctx context.Context, folderID string, g Grant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM share_grants WHERE folder_id = ?`, folderID); err != nil {
		return err
	}
	for kind, names := range map[string][]string{"user": g.Users, "group": g.Groups} {
		for _, name := range names {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO share_grants(folder_id, kind, name) VALUES(?, ?, ?)`,
				folderID, kind, strings.ToLower(name)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// MayShare reports whether the user may share in the folder: when an administrator has named users or groups for the
// folder, only they may; otherwise everyone who may add photos to it (mayUpload) may. The caller checks the right to
// read, which DSM decides.
func (s *Service) MayShare(ctx context.Context, folderID, userID string, groups []string, mayUpload bool) (bool, error) {
	g, err := s.Grant(ctx, folderID)
	if err != nil {
		return false, err
	}
	if g.Empty() {
		return mayUpload, nil
	}
	if slices.Contains(g.Users, strings.ToLower(userID)) {
		return true, nil
	}
	return slices.ContainsFunc(groups, func(x string) bool { return slices.Contains(g.Groups, strings.ToLower(x)) }), nil
}

// OwnerMayStillShare is checked every time a link or a share is used. DSM cannot be asked about the folder then (there
// is no session of the owner), so it checks what PhotoPack knows itself: the owner is still a user of the NAS, and where
// an administrator has named who may share a folder, the owner is among them. DSM's own rights are checked again each
// time the owner lists the shares.
func (s *Service) OwnerMayStillShare(ctx context.Context, sh Share) (bool, error) {
	var groups []string
	if s.opt.GroupsOf != nil {
		g, err := s.opt.GroupsOf(sh.OwnerName)
		if err != nil && sh.OwnerLocal {
			return false, nil // the account is gone
		}
		groups = g
	}
	folders, err := s.Folders(ctx, sh)
	if err != nil {
		return false, err
	}
	for _, f := range folders {
		ok, err := s.MayShare(ctx, f, sh.OwnerID, groups, true)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

type rightsProvider struct {
	inner  access.Provider
	shares *Service
}

// WithShareRight adds PhotoPack's own right to share to what DSM says. DSM has no such right.
func WithShareRight(inner access.Provider, s *Service) access.Provider {
	return rightsProvider{inner: inner, shares: s}
}

// Rights implements access.Provider.
func (p rightsProvider) Rights(ctx context.Context, u access.User, f access.FolderID) (access.Rights, error) {
	r, err := p.inner.Rights(ctx, u, f)
	if err != nil {
		return access.Rights{}, err
	}
	r.Share = false
	if !r.Read {
		return r, nil
	}
	if r.Share, err = p.shares.MayShare(ctx, string(f), u.ID, u.Groups, r.Upload); err != nil {
		return access.Rights{}, err
	}
	return r, nil
}
