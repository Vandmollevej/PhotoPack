// Package media tells photos and videos apart and pairs Live Photos.
package media

import (
	"path"
	"sort"
	"strings"
)

// Kind is what a file is.
type Kind string

// The kinds of files PhotoPack shows.
const (
	Photo Kind = "photo"
	Video Kind = "video"
	Other Kind = "other"
)

var photoExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".heic": true, ".heif": true,
	".gif": true, ".webp": true, ".tif": true, ".tiff": true, ".dng": true,
}

var videoExt = map[string]bool{
	".mov": true, ".mp4": true, ".m4v": true, ".avi": true, ".mkv": true, ".3gp": true,
}

// Classify says whether a file name is a photo, a video or something else.
func Classify(name string) Kind {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case photoExt[ext]:
		return Photo
	case videoExt[ext]:
		return Video
	}
	return Other
}

// Item is one thing in the library: a photo, a video, or a Live Photo (a still image and its short video).
type Item struct {
	Kind  Kind
	Live  bool
	Still string // the photo (also set for a Live Photo)
	Video string // the video (also set for a Live Photo)
}

// Group turns slash-separated file paths into library items. A photo and a .mov with the same name in the same
// folder (IMG_1234.HEIC and IMG_1234.MOV) form one Live Photo. Other files are ignored. The result is sorted by path.
func Group(paths []string) []Item {
	type pair struct{ still, mov string }
	pairs := map[string]*pair{}
	var items []Item
	var keys []string
	for _, p := range paths {
		switch Classify(p) {
		case Photo:
			k := key(p)
			if pairs[k] == nil {
				pairs[k] = &pair{}
				keys = append(keys, k)
			}
			if pairs[k].still == "" {
				pairs[k].still = p
			}
		case Video:
			if strings.ToLower(path.Ext(p)) == ".mov" {
				k := key(p)
				if pairs[k] == nil {
					pairs[k] = &pair{}
					keys = append(keys, k)
				}
				if pairs[k].mov == "" {
					pairs[k].mov = p
					continue
				}
			}
			items = append(items, Item{Kind: Video, Video: p})
		}
	}
	for _, k := range keys {
		pr := pairs[k]
		switch {
		case pr.still != "" && pr.mov != "":
			items = append(items, Item{Kind: Photo, Live: true, Still: pr.still, Video: pr.mov})
		case pr.still != "":
			items = append(items, Item{Kind: Photo, Still: pr.still})
		case pr.mov != "":
			items = append(items, Item{Kind: Video, Video: pr.mov})
		}
	}
	sort.Slice(items, func(i, j int) bool { return first(items[i]) < first(items[j]) })
	return items
}

func first(it Item) string {
	if it.Still != "" {
		return it.Still
	}
	return it.Video
}

// key is the folder plus the lower-case name without extension.
func key(p string) string {
	return strings.ToLower(strings.TrimSuffix(p, path.Ext(p)))
}
