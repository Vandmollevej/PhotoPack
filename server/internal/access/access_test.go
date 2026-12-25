package access

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

const (
	family  FolderID = "private-family"
	holiday FolderID = "holiday"
	public  FolderID = "public-photos"
)

var (
	parent = User{ID: "parent", Name: "parent"}
	child  = User{ID: "child", Name: "child"}
	guest  = User{ID: "guest", Name: "guest"}
	admin  = User{ID: "admin", Name: "admin", Admin: true}
)

func provider() Provider {
	all := Rights{Read: true, Upload: true, Delete: true, Share: true}
	readOnly := Rights{Read: true}
	return Fake{Grants: map[string]map[FolderID]Rights{
		"parent": {family: all, holiday: all, public: all},
		"child":  {family: readOnly, holiday: {Read: true, Upload: true}, public: readOnly},
		"guest":  {public: readOnly},
		// The administrator has been given nothing in the private folder.
		"admin": {holiday: readOnly},
	}}
}

func TestPrivateFolderMatrix(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		user   User
		folder FolderID
		need   Right
		want   error
	}{
		{"parent reads family", parent, family, Read, nil},
		{"parent shares family", parent, family, Share, nil},
		{"child reads family", child, family, Read, nil},
		{"child may not delete in family", child, family, Delete, ErrForbidden},
		{"child may not share family", child, family, Share, ErrForbidden},
		{"child uploads to holiday", child, holiday, Upload, nil},
		{"guest cannot see family", guest, family, Read, ErrNotFound},
		{"guest cannot delete in family", guest, family, Delete, ErrNotFound},
		{"guest reads public", guest, public, Read, nil},
		{"guest may not upload to public", guest, public, Upload, ErrForbidden},
		{"admin cannot see family", admin, family, Read, ErrNotFound},
		{"admin reads holiday only as granted", admin, holiday, Read, nil},
		{"admin may not delete in holiday", admin, holiday, Delete, ErrForbidden},
		{"unknown folder is hidden", parent, "nope", Read, ErrNotFound},
	}
	for _, tc := range tests {
		got := Authorize(ctx, provider(), tc.user, tc.folder, tc.need)
		if !errors.Is(got, tc.want) && !(got == nil && tc.want == nil) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVisibleHidesFoldersWithoutRead(t *testing.T) {
	ctx := context.Background()
	all := []FolderID{family, holiday, public}
	for _, tc := range []struct {
		user User
		want []FolderID
	}{
		{parent, []FolderID{family, holiday, public}},
		{child, []FolderID{family, holiday, public}},
		{guest, []FolderID{public}},
		{admin, []FolderID{holiday}},
	} {
		got, err := Visible(ctx, provider(), tc.user, all)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s sees %v, want %v", tc.user.Name, got, tc.want)
		}
	}
}
