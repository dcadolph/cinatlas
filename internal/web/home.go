package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
)

// homeSpot is one famous filming place pinned on the home page globe.
type homeSpot struct {
	// Name is the place, spelled the way its place page is searched.
	Name string `json:"name"`
	// Lat is the decimal latitude.
	Lat float64 `json:"lat"`
	// Lon is the decimal longitude.
	Lon float64 `json:"lon"`
	// Films are well-known titles that the place page lists as shot there.
	Films []string `json:"films"`
	// Place links the page of every film shot at the place.
	Place string `json:"place"`
}

// homeSpots lists the places pinned on the home page globe. Every film named
// here appears on that place's own page, so a pin never promises a film the
// page then leaves out. The spread covers every inhabited continent.
func homeSpots() []homeSpot {
	spots := []homeSpot{
		{Name: "Wadi Rum", Lat: 29.58, Lon: 35.42,
			Films: []string{"Dune", "The Martian", "Rogue One: A Star Wars Story"}},
		{Name: "Almería", Lat: 36.84, Lon: -2.46,
			Films: []string{"The Good, the Bad and the Ugly", "Lawrence of Arabia", "Once Upon a Time in the West"}},
		{Name: "Monument Valley", Lat: 36.98, Lon: -110.11,
			Films: []string{"2001: A Space Odyssey", "Back to the Future Part III"}},
		{Name: "Albuquerque", Lat: 35.08, Lon: -106.65,
			Films: []string{"Breaking Bad", "Better Call Saul", "High School Musical"}},
		{Name: "Iceland", Lat: 64.9, Lon: -18.6,
			Films: []string{"Interstellar", "Batman Begins", "Star Wars: The Force Awakens"}},
		{Name: "Malta", Lat: 35.94, Lon: 14.38, Films: []string{"Gladiator", "Midnight Express", "Popeye"}},
		{Name: "Dubrovnik", Lat: 42.65, Lon: 18.09,
			Films: []string{"Game of Thrones", "Star Wars: The Last Jedi", "Robin Hood"}},
		{Name: "Vancouver", Lat: 49.28, Lon: -123.12, Films: []string{"The X-Files", "First Blood", "Deadpool"}},
		{Name: "Prague", Lat: 50.08, Lon: 14.44, Films: []string{"Amadeus", "Casino Royale"}},
		{Name: "Budapest", Lat: 47.5, Lon: 19.04, Films: []string{"Dune", "Munich", "Evita"}},
		{Name: "Toronto", Lat: 43.65, Lon: -79.38, Films: []string{"Good Will Hunting", "Chicago", "Mean Girls"}},
		{Name: "New York City", Lat: 40.71, Lon: -74.01, Films: []string{"The Godfather", "Taxi Driver", "GoodFellas"}},
		{Name: "Paris", Lat: 48.86, Lon: 2.35, Films: []string{"Amélie", "Inception", "Inglourious Basterds"}},
		{Name: "Rome", Lat: 41.9, Lon: 12.5, Films: []string{"Roman Holiday", "La Dolce Vita", "Ben-Hur"}},
		{Name: "Venice", Lat: 45.44, Lon: 12.33,
			Films: []string{"Indiana Jones and the Last Crusade", "Don't Look Now", "The Talented Mr. Ripley"}},
		{Name: "Istanbul", Lat: 41.01, Lon: 28.98, Films: []string{"From Russia with Love", "Skyfall", "Argo"}},
		{Name: "Edinburgh", Lat: 55.95, Lon: -3.19,
			Films: []string{"Trainspotting", "Chariots of Fire", "Avengers: Endgame"}},
		{Name: "Belfast", Lat: 54.6, Lon: -5.93, Films: []string{"Game of Thrones", "The Northman", "Line of Duty"}},
		{Name: "Hong Kong", Lat: 22.32, Lon: 114.17,
			Films: []string{"Enter the Dragon", "Chungking Express", "The Dark Knight"}},
		{Name: "Rio de Janeiro", Lat: -22.91, Lon: -43.17, Films: []string{"City of God", "Moonraker", "Fast Five"}},
		{Name: "Cape Town", Lat: -33.92, Lon: 18.42, Films: []string{"Invictus", "The Crown", "Homeland"}},
		{Name: "Queenstown", Lat: -45.03, Lon: 168.66, Films: []string{"Mission: Impossible - Fallout"}},
	}
	for i := range spots {
		spots[i].Place = "/place?q=" + url.QueryEscape(spots[i].Name)
	}
	return spots
}

// homePinsJS returns the home globe's spots as a JSON array for an inline
// script block.
func homePinsJS() (template.JS, error) {
	raw, err := json.Marshal(homeSpots())
	if err != nil {
		return "", fmt.Errorf("home pins marshal failed: %w", err)
	}
	return template.JS(raw), nil
}
