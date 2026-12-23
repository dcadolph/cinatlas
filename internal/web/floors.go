package web

import (
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

// The floors a page must meet before the site offers it unasked: in a home
// prompt, on a home shelf, as a globe pin, or as a link between pages. Each
// number lives here and only here. Counts are taken after the atlas drops
// set-only places and wrong pairs.
const (
	// floorPlaceFilms is how many films a place page must list.
	floorPlaceFilms = 8
	// floorPersonTitles is how many titles with located pins a person's
	// globe must show.
	floorPersonTitles = 8
	// floorPersonCountries is how many countries those pins must span.
	floorPersonCountries = 3
	// floorTitlePlaces is how many precise filming places a title page must
	// list: places smaller than a state.
	floorTitlePlaces = 3
	// floorStandIns is how many proven pairs a stand-ins page must show.
	floorStandIns = 3
	// floorStandInPool is how many places must meet floorStandIns before a
	// home prompt asks about stand-ins at all.
	floorStandInPool = 10
	// floorShelfCards is how many cards a home shelf must keep, after its
	// titles are held to the title floor, to show at all.
	floorShelfCards = 6
)

// placeMeetsFloor reports whether a place page listing films titles meets
// its floor.
func placeMeetsFloor(films int) bool {
	return films >= floorPlaceFilms
}

// personThin reports whether a person's globe shows too little to pass for
// their whole atlas: under the floor, with titles still missing a place.
func personThin(resolved, titles int) bool {
	return resolved < floorPersonTitles && resolved < titles
}

// personMeetsFloor reports whether a person's globe with titles located
// titles across countries countries meets its floor.
func personMeetsFloor(titles, countries int) bool {
	return titles >= floorPersonTitles && countries >= floorPersonCountries
}

// standInsMeetFloor reports whether a stand-ins page with pairs proven pairs
// meets its floor.
func standInsMeetFloor(pairs int) bool {
	return pairs >= floorStandIns
}

// titleMeetsFloor reports whether a title page with located's places meets
// its floor.
func titleMeetsFloor(located *locate.Located) bool {
	return located != nil && precisePlaces(located.Filming) >= floorTitlePlaces
}

// precisePlaces counts the filming places smaller than a state.
func precisePlaces(places []model.Location) int {
	n := 0
	for _, p := range places {
		if !p.Wide {
			n++
		}
	}
	return n
}
