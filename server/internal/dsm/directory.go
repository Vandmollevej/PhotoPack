package dsm

import "os/user"

// Directory looks up users and groups in the NAS's own lists (see OSGroups for its limit).
type Directory struct{}

// GroupsOf returns the groups of a user; it fails for a user that the NAS does not know.
func (Directory) GroupsOf(name string) ([]string, error) { return OSGroups(name) }

// GroupExists reports whether the NAS has a group of this name.
func (Directory) GroupExists(name string) bool {
	_, err := user.LookupGroup(name)
	return err == nil
}
