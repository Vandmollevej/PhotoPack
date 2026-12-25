package media

import (
	"reflect"
	"testing"
)

func TestClassify(t *testing.T) {
	for name, want := range map[string]Kind{
		"a.jpg": Photo, "a.JPG": Photo, "a.jpeg": Photo, "a.HEIC": Photo, "a.png": Photo,
		"a.mov": Video, "a.MP4": Video,
		"a.txt": Other, "noext": Other, ".jpg": Photo,
	} {
		if got := Classify(name); got != want {
			t.Errorf("Classify(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestGroupPairsLivePhotos(t *testing.T) {
	got := Group([]string{
		"2025/IMG_0001.HEIC", "2025/IMG_0001.MOV", // a Live Photo
		"2025/IMG_0002.JPG", // a plain photo
		"2025/IMG_0003.MOV", // a video on its own
		"2026/IMG_0001.JPG", // same name in another folder: not paired with 2025
		"2025/notes.txt",    // ignored
		"2025/clip.mp4",     // a video
	})
	// Sorted by path: upper-case letters sort before lower-case ones.
	want := []Item{
		{Kind: Photo, Live: true, Still: "2025/IMG_0001.HEIC", Video: "2025/IMG_0001.MOV"},
		{Kind: Photo, Still: "2025/IMG_0002.JPG"},
		{Kind: Video, Video: "2025/IMG_0003.MOV"},
		{Kind: Video, Video: "2025/clip.mp4"},
		{Kind: Photo, Still: "2026/IMG_0001.JPG"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestGroupIsCaseInsensitiveOnTheName(t *testing.T) {
	got := Group([]string{"a/img_1.jpg", "a/IMG_1.mov"})
	if len(got) != 1 || !got[0].Live {
		t.Fatalf("want one Live Photo, got %+v", got)
	}
}
