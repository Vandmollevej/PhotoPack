package scan

import (
	"github.com/Vandmollevej/PhotoPack/server/internal/geo"
	"github.com/Vandmollevej/PhotoPack/server/internal/store"
)

// Places says which country and which city a position is in. Package geo does it, from data inside the program, so a
// position never leaves the NAS.
type Places interface {
	Find(lat, lon float64) geo.Place
}

// SetPlaces makes the scanner make the place of every position it saves, with the data of the given version (geo.Version).
// When the version changes, the places of all positions are made again, which reads no file. Call it before the scanner is
// started.
func (s *Scanner) SetPlaces(p Places, version int) { s.places, s.placesVersion = p, version }

// savePlaces makes and saves the places of the photos of a batch that have a position.
func (s *Scanner) savePlaces(batch []store.Photo) error {
	if s.places == nil {
		return nil
	}
	var found []store.Located
	for _, p := range batch {
		if !p.HasPosition {
			continue
		}
		place := s.places.Find(p.Latitude, p.Longitude)
		found = append(found, store.Located{PhotoID: p.ID, Country: place.Country, City: place.City})
	}
	return s.store.SavePlaces(s.ctx, s.placesVersion, found)
}

// placesBatch is how many positions are looked up and saved at a time.
const placesBatch = 2000

// lookUpPlaces makes the place of every position that has none from this version of the data: positions that were saved
// before places existed, or by another version of the data. It reads no file.
func (s *Scanner) lookUpPlaces(folderName string) {
	if s.places == nil {
		return
	}
	for s.ctx.Err() == nil {
		positions, err := s.store.PositionsToLookUp(s.ctx, s.placesVersion, placesBatch)
		if err != nil {
			s.logf("scan: %q: the positions to look up could not be read: %v", folderName, err)
			return
		}
		if len(positions) == 0 {
			return
		}
		found := make([]store.Located, 0, len(positions))
		for _, p := range positions {
			place := s.places.Find(p.Latitude, p.Longitude)
			found = append(found, store.Located{PhotoID: p.PhotoID, Country: place.Country, City: place.City})
		}
		if err := s.store.SavePlaces(s.ctx, s.placesVersion, found); err != nil {
			s.logf("scan: %q: the places could not be saved: %v", folderName, err)
			return
		}
	}
}
