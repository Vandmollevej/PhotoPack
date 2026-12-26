package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func send(h http.Handler, method, path, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func edit(t *testing.T, h http.Handler, user, body string) (geotagResultJSON, int) {
	t.Helper()
	rec := send(h, http.MethodPost, "/api/v1/geotags", user, body)
	var out geotagResultJSON
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", rec.Body, err)
		}
	}
	return out, rec.Code
}

func photoIDs(t *testing.T, h http.Handler, path, user string) string {
	t.Helper()
	got, code := list(t, h, path, user)
	if code != http.StatusOK {
		t.Fatalf("%s answered %d", path, code)
	}
	var ids []string
	for _, p := range got.Items {
		ids = append(ids, p.ID)
	}
	return strings.Join(ids, ",")
}

func TestAPlaceIsGivenToPhotosAndTheListsFollow(t *testing.T) {
	h := placesLibrary(t)
	res, code := edit(t, h, "parent", `{"photo_ids":["pub-none","pub-sea"],"action":"set","country":"no","place":"Oslo"}`)
	if code != http.StatusOK || res.Changed != 2 || len(res.Failed) != 0 || res.BatchID == "" {
		t.Fatalf("%d %+v", code, res)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=NO&place=Oslo", "parent"); got != "pub-sea,pub-none" {
		t.Fatalf("by place: %q", got)
	}
	if got := photoIDs(t, h, "/api/v1/photos?no_place=true", "parent"); got != "" {
		t.Fatalf("no photo is without a place now: %q", got)
	}
	places, _ := readPlaces(t, h, "/api/v1/places", "parent")
	if no := countryOf(places, "NO"); no == nil || no.Count != 2 || no.Places[0].Name != "Oslo" || places.NoPlace != nil {
		t.Fatalf("places: %+v", places)
	}
	// The photo says the place it was given, and no position: it was given the place, and the file says nothing about it.
	rec := get(h, "/api/v1/photos/pub-sea", "parent")
	var p photoJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Country != "NO" || p.Place != "Oslo" || p.Latitude != nil {
		t.Fatalf("the photo: %s", rec.Body)
	}
	// The guest sees the same of the public photos.
	if got := photoIDs(t, h, "/api/v1/photos?country=NO", "guest"); got != "pub-sea,pub-none" {
		t.Fatalf("the guest: %q", got)
	}
}

func TestAPlaceCanBeTakenAwayAndGivenBack(t *testing.T) {
	h := placesLibrary(t)
	if res, code := edit(t, h, "parent", `{"photo_ids":["pub-dk"],"action":"clear"}`); code != 200 || res.Changed != 1 {
		t.Fatalf("clear: %d %+v", code, res)
	}
	if got := photoIDs(t, h, "/api/v1/photos?no_place=true", "parent"); got != "pub-sea,pub-none,pub-dk" {
		t.Fatalf("no place: %q", got)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=DK&place=Copenhagen", "parent"); got != "fam-dk" {
		t.Fatalf("Copenhagen: %q", got)
	}
	if res, code := edit(t, h, "parent", `{"photo_ids":["pub-dk"],"action":"reset"}`); code != 200 || res.Changed != 1 {
		t.Fatalf("reset: %d %+v", code, res)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=DK&place=Copenhagen", "parent"); got != "pub-dk,fam-dk" {
		t.Fatalf("Copenhagen again: %q", got)
	}
}

func TestOnlyWhoMayWriteInAFolderCanChangeItsPhotos(t *testing.T) {
	h := placesLibrary(t)
	// The guest may read the public folder and not write in it; the private folder does not exist for the guest.
	res, code := edit(t, h, "guest", `{"photo_ids":["pub-dk","fam-dk","no-such-photo"],"action":"set","country":"SE"}`)
	if code != http.StatusOK || res.Changed != 0 || res.BatchID != "" || len(res.Failed) != 3 {
		t.Fatalf("%d %+v", code, res)
	}
	why := map[string]string{}
	for _, f := range res.Failed {
		why[f.PhotoID] = f.Error
	}
	if why["pub-dk"] != "not allowed" {
		t.Errorf("a photo that may be read and not changed: %q", why["pub-dk"])
	}
	// A photo of the private folder is answered exactly like a photo that is not there.
	if why["fam-dk"] != "not found" || why["no-such-photo"] != "not found" {
		t.Errorf("hidden and missing: %+v", why)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=SE", "parent"); got != "" {
		t.Fatalf("nothing was changed: %q", got)
	}
	// The administrator has been given no folder.
	if res, _ := edit(t, h, "admin", `{"photo_ids":["pub-dk"],"action":"clear"}`); res.Changed != 0 || len(res.Failed) != 1 || res.Failed[0].Error != "not found" {
		t.Fatalf("the administrator: %+v", res)
	}
	// Part of the photos can be changed, and the rest is said.
	res, _ = edit(t, h, "parent", `{"photo_ids":["pub-dk","pub-dk","nope"],"action":"set","country":"SE","place":"Malmo"}`)
	if res.Changed != 1 || len(res.Failed) != 1 || res.Failed[0].PhotoID != "nope" {
		t.Fatalf("part: %+v", res)
	}
	// Not logged in.
	if rec := send(h, http.MethodPost, "/api/v1/geotags", "", `{"photo_ids":["pub-dk"],"action":"clear"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("not logged in: %d", rec.Code)
	}
}

func TestARequestToChangePlacesIsCheckedBeforeAnythingIsChanged(t *testing.T) {
	h := placesLibrary(t)
	many := make([]string, 10001)
	for i := range many {
		many[i] = fmt.Sprintf("%q", fmt.Sprintf("p%d", i))
	}
	for name, body := range map[string]string{
		"no action":               `{"photo_ids":["pub-dk"]}`,
		"an unknown action":       `{"photo_ids":["pub-dk"],"action":"delete"}`,
		"no photos":               `{"photo_ids":[],"action":"clear"}`,
		"too many photos":         `{"photo_ids":[` + strings.Join(many, ",") + `],"action":"clear"}`,
		"set without a country":   `{"photo_ids":["pub-dk"],"action":"set"}`,
		"set in a country that is not": `{"photo_ids":["pub-dk"],"action":"set","country":"ZZ"}`,
		"a country that is a name":     `{"photo_ids":["pub-dk"],"action":"set","country":"Norway"}`,
		"a place with a control":       `{"photo_ids":["pub-dk"],"action":"set","country":"NO","place":"Os\u0001lo"}`,
		"a country with clear":         `{"photo_ids":["pub-dk"],"action":"clear","country":"NO"}`,
		"a field that is not known":    `{"photo_ids":["pub-dk"],"action":"clear","also":1}`,
		"something after the object":   `{"photo_ids":["pub-dk"],"action":"clear"} {}`,
		"not JSON":                     `photos please`,
		"empty":                        ``,
	} {
		if _, code := edit(t, h, "parent", body); code != http.StatusBadRequest {
			t.Errorf("%s answered %d", name, code)
		}
	}
	if got := photoIDs(t, h, "/api/v1/photos?no_place=true", "parent"); got != "pub-sea,pub-none" {
		t.Fatalf("a refused request changed something: %q", got)
	}
}

func TestAChangeOfPlacesCanBeUndoneOnceAndOnlyByWhoMadeIt(t *testing.T) {
	h := placesLibrary(t)
	res, _ := edit(t, h, "parent", `{"photo_ids":["pub-dk","pub-dk2"],"action":"set","country":"SE","place":"Malmo"}`)
	if res.Changed != 2 || res.BatchID == "" {
		t.Fatalf("%+v", res)
	}
	path := "/api/v1/geotags/" + res.BatchID + "/undo"

	if rec := send(h, http.MethodPost, path, "guest", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("somebody else: %d", rec.Code)
	}
	if rec := send(h, http.MethodPost, "/api/v1/geotags/nothing/undo", "parent", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a change that is not there: %d", rec.Code)
	}
	if rec := send(h, http.MethodPost, path, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("not logged in: %d", rec.Code)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=SE", "parent"); got != "pub-dk2,pub-dk" {
		t.Fatalf("before: %q", got)
	}

	rec := send(h, http.MethodPost, path, "parent", "")
	var undone undoResultJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &undone); err != nil || rec.Code != http.StatusOK || undone.Restored != 2 || undone.Skipped != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=SE", "parent"); got != "" {
		t.Fatalf("after: %q", got)
	}
	if got := photoIDs(t, h, "/api/v1/photos?country=DK&place=Aarhus", "parent"); got != "pub-dk2" {
		t.Fatalf("the files say again: %q", got)
	}
	if rec := send(h, http.MethodPost, path, "parent", ""); rec.Code != http.StatusConflict {
		t.Fatalf("a second time: %d", rec.Code)
	}
}

func TestTheCountriesAreListedByName(t *testing.T) {
	h := placesLibrary(t)
	rec := get(h, "/api/v1/countries", "guest")
	var list []countryNameJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list) < 230 {
		t.Fatalf("%d %d %v", rec.Code, len(list), err)
	}
	var found bool
	for i, c := range list {
		if i > 0 && strings.ToLower(list[i-1].Name) > strings.ToLower(c.Name) {
			t.Fatalf("not by name: %q before %q", list[i-1].Name, c.Name)
		}
		if c.Code == "DK" && c.Name == "Denmark" {
			found = true
		}
	}
	if !found {
		t.Fatal("Denmark is not in the list")
	}
	if rec := get(h, "/api/v1/countries", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("not logged in: %d", rec.Code)
	}
}
