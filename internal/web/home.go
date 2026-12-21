package web

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html/template"
	"net/url"
	"sort"
	"time"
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
	// Released holds each film's first release date as YYYY-MM-DD, in the
	// order of Films, so the pin card can mark a film's anniversary.
	Released []string `json:"released"`
	// Place links the page of every film shot at the place.
	Place string `json:"place"`
	// Region groups the spot for the daily pick, so every part of the world
	// shows every day.
	Region string `json:"-"`
	// Country is the spot's ISO 3166 country code. The daily pick spreads a
	// region's share across its countries before repeating one.
	Country string `json:"-"`
}

// homeRegion is one part of the world and the pins it shows each day.
type homeRegion struct {
	// Name matches homeSpot.Region.
	Name string
	// Daily is how many of the region's spots the globe shows each day.
	Daily int
}

// homeRegions lists every region of the home globe with its daily share. The
// shares are fixed, so no region goes dark on any day, and they lean toward
// regions with the most well-documented filming places.
var homeRegions = []homeRegion{
	{Name: "europe", Daily: 6},
	{Name: "north-america", Daily: 5},
	{Name: "latin-america", Daily: 4},
	{Name: "africa", Daily: 4},
	{Name: "east-asia", Daily: 3},
	{Name: "oceania", Daily: 3},
	{Name: "southeast-asia", Daily: 2},
	{Name: "south-asia", Daily: 2},
	{Name: "middle-east", Daily: 2},
	{Name: "polar", Daily: 1},
}

// homePickDays is how many days of picks a home page carries, starting the
// day before the server's date. A viewer's local date is at most a day either
// side of it, and the edge may hold the page a few hours past midnight, so
// four days always include the viewer's own.
const homePickDays = 4

// homePool lists every place the home globe may pin. Every film named here
// appears on the first page of that place's own page, so a pin never promises
// a film the page then leaves out.
func homePool() []homeSpot {
	spots := []homeSpot{
		// Europe.
		{Name: "Almería", Lat: 36.84, Lon: -2.46, Region: "europe", Country: "ES",
			Films: []string{"The Good, the Bad and the Ugly", "Lawrence of Arabia", "Once Upon a Time in the West"}},
		{Name: "Iceland", Lat: 64.9, Lon: -18.6, Region: "europe", Country: "IS",
			Films: []string{"Interstellar", "Batman Begins", "Star Wars: The Force Awakens"}},
		{Name: "Malta", Lat: 35.94, Lon: 14.38, Region: "europe", Country: "MT",
			Films: []string{"Gladiator", "Midnight Express", "Troy"}},
		{Name: "Dubrovnik", Lat: 42.65, Lon: 18.09, Region: "europe", Country: "HR",
			Films: []string{"Game of Thrones", "Star Wars: The Last Jedi", "Robin Hood"}},
		{Name: "Prague", Lat: 50.08, Lon: 14.44, Region: "europe", Country: "CZ",
			Films: []string{"Amadeus", "Casino Royale"}},
		{Name: "Budapest", Lat: 47.5, Lon: 19.04, Region: "europe", Country: "HU",
			Films: []string{"Dune", "Munich", "Black Widow"}},
		{Name: "Paris", Lat: 48.86, Lon: 2.35, Region: "europe", Country: "FR",
			Films: []string{"Amélie", "Inception", "Inglourious Basterds"}},
		{Name: "Rome", Lat: 41.9, Lon: 12.5, Region: "europe", Country: "IT",
			Films: []string{"Roman Holiday", "La Dolce Vita", "Ben-Hur"}},
		{Name: "Venice", Lat: 45.44, Lon: 12.33, Region: "europe", Country: "IT",
			Films: []string{"Indiana Jones and the Last Crusade", "Casino Royale", "The Talented Mr. Ripley"}},
		{Name: "Istanbul", Lat: 41.01, Lon: 28.98, Region: "europe", Country: "TR",
			Films: []string{"From Russia with Love", "Skyfall", "Argo"}},
		{Name: "Edinburgh", Lat: 55.95, Lon: -3.19, Region: "europe", Country: "GB",
			Films: []string{"Trainspotting", "Chariots of Fire", "Avengers: Endgame"}},
		{Name: "Belfast", Lat: 54.6, Lon: -5.93, Region: "europe", Country: "GB",
			Films: []string{"Game of Thrones", "The Northman", "Line of Duty"}},
		{Name: "London", Lat: 51.51, Lon: -0.13, Region: "europe", Country: "GB",
			Films: []string{"The King's Speech", "Skyfall", "Harry Potter and the Order of the Phoenix"}},
		{Name: "Bath", Lat: 51.38, Lon: -2.36, Region: "europe", Country: "GB",
			Films: []string{"Bridgerton", "Queen Charlotte: A Bridgerton Story"}},
		{Name: "Oxford", Lat: 51.75, Lon: -1.26, Region: "europe", Country: "GB",
			Films: []string{"The Bourne Ultimatum", "His Dark Materials"}},
		{Name: "Isle of Skye", Lat: 57.27, Lon: -6.22, Region: "europe", Country: "GB",
			Films: []string{"Macbeth"}},
		{Name: "Dublin", Lat: 53.35, Lon: -6.26, Region: "europe", Country: "IE",
			Films: []string{"In the Name of the Father", "Barry Lyndon", "Paddington 2"}},
		{Name: "Barcelona", Lat: 41.39, Lon: 2.17, Region: "europe", Country: "ES",
			Films: []string{"Vicky Cristina Barcelona", "All About My Mother", "Biutiful"}},
		{Name: "Seville", Lat: 37.39, Lon: -5.98, Region: "europe", Country: "ES",
			Films: []string{"The Wind and the Lion", "Captain Alatriste: The Spanish Musketeer"}},
		{Name: "Madrid", Lat: 40.42, Lon: -3.7, Region: "europe", Country: "ES",
			Films: []string{"Doctor Zhivago", "Money Heist", "Quantum of Solace"}},
		{Name: "Lisbon", Lat: 38.72, Lon: -9.14, Region: "europe", Country: "PT",
			Films: []string{"On Her Majesty's Secret Service", "The Ninth Gate", "Tabu"}},
		{Name: "Berlin", Lat: 52.52, Lon: 13.4, Region: "europe", Country: "DE",
			Films: []string{"The Lives of Others", "Downfall", "Metropolis"}},
		{Name: "Vienna", Lat: 48.21, Lon: 16.37, Region: "europe", Country: "AT",
			Films: []string{"The Third Man", "Before Sunrise", "Amadeus"}},
		{Name: "Salzburg", Lat: 47.81, Lon: 13.04, Region: "europe", Country: "AT",
			Films: []string{"Sissi", "Spectre"}},
		{Name: "Amsterdam", Lat: 52.37, Lon: 4.9, Region: "europe", Country: "NL",
			Films: []string{"The Fault in Our Stars", "Ocean's Twelve", "Diamonds Are Forever"}},
		{Name: "Bruges", Lat: 51.21, Lon: 3.22, Region: "europe", Country: "BE",
			Films: []string{"In Bruges", "The Nun's Story"}},
		{Name: "Athens", Lat: 37.98, Lon: 23.73, Region: "europe", Country: "GR",
			Films: []string{"Crimes of the Future", "The Counterfeit Coin"}},
		{Name: "Matera", Lat: 40.67, Lon: 16.6, Region: "europe", Country: "IT",
			Films: []string{"No Time to Die"}},
		{Name: "Florence", Lat: 43.77, Lon: 11.26, Region: "europe", Country: "IT",
			Films: []string{"A Room with a View", "Hannibal", "Inferno"}},
		{Name: "Lake Como", Lat: 46.02, Lon: 9.26, Region: "europe", Country: "IT",
			Films: []string{"Casino Royale", "Ocean's Twelve", "Star Wars: Episode II - Attack of the Clones"}},
		{Name: "Monaco", Lat: 43.74, Lon: 7.42, Region: "europe", Country: "MC",
			Films: []string{"GoldenEye", "The Red Shoes", "Never Say Never Again"}},
		{Name: "Nice", Lat: 43.7, Lon: 7.27, Region: "europe", Country: "FR",
			Films: []string{"Ronin", "The Day of the Jackal", "The Transporter"}},
		{Name: "Stockholm", Lat: 59.33, Lon: 18.07, Region: "europe", Country: "SE",
			Films: []string{"Sami Blood", "Young Royals"}},
		{Name: "Oslo", Lat: 59.91, Lon: 10.75, Region: "europe", Country: "NO",
			Films: []string{"Sentimental Value", "Troll", "Tenet"}},
		{Name: "Kraków", Lat: 50.06, Lon: 19.94, Region: "europe", Country: "PL",
			Films: []string{"Schindler's List", "The Double Life of Véronique"}},
		{Name: "Tallinn", Lat: 59.44, Lon: 24.75, Region: "europe", Country: "EE",
			Films: []string{"Stalker", "Tenet", "The Fencer"}},

		// North America.
		{Name: "Monument Valley", Lat: 36.98, Lon: -110.11, Region: "north-america", Country: "US",
			Films: []string{"2001: A Space Odyssey", "Back to the Future Part III"}},
		{Name: "Albuquerque", Lat: 35.08, Lon: -106.65, Region: "north-america", Country: "US",
			Films: []string{"Breaking Bad", "Better Call Saul"}},
		{Name: "Vancouver", Lat: 49.28, Lon: -123.12, Region: "north-america", Country: "CA",
			Films: []string{"The X-Files", "First Blood", "Deadpool"}},
		{Name: "Toronto", Lat: 43.65, Lon: -79.38, Region: "north-america", Country: "CA",
			Films: []string{"Good Will Hunting", "Chicago", "Spotlight"}},
		{Name: "New York City", Lat: 40.71, Lon: -74.01, Region: "north-america", Country: "US",
			Films: []string{"The Godfather", "Taxi Driver", "Joker"}},
		{Name: "Los Angeles", Lat: 34.05, Lon: -118.24, Region: "north-america", Country: "US",
			Films: []string{"Pulp Fiction", "Forrest Gump", "Back to the Future"}},
		{Name: "Chicago", Lat: 41.88, Lon: -87.63, Region: "north-america", Country: "US",
			Films: []string{"The Dark Knight", "The Batman", "Spider-Man 2"}},
		{Name: "San Francisco", Lat: 37.77, Lon: -122.42, Region: "north-america", Country: "US",
			Films: []string{"Vertigo", "Milk", "The Matrix"}},
		{Name: "New Orleans", Lat: 29.95, Lon: -90.07, Region: "north-america", Country: "US",
			Films: []string{"12 Years a Slave", "The Curious Case of Benjamin Button", "Interview with the Vampire"}},
		{Name: "Atlanta", Lat: 33.75, Lon: -84.39, Region: "north-america", Country: "US",
			Films: []string{"Black Panther", "Stranger Things", "Catch Me If You Can"}},
		{Name: "Miami", Lat: 25.76, Lon: -80.19, Region: "north-america", Country: "US",
			Films: []string{"Scarface", "Dexter", "Goldfinger"}},
		{Name: "Boston", Lat: 42.36, Lon: -71.06, Region: "north-america", Country: "US",
			Films: []string{"The Departed", "Spotlight", "Mystic River"}},
		{Name: "Seattle", Lat: 47.61, Lon: -122.33, Region: "north-america", Country: "US",
			Films: []string{"10 Things I Hate About You"}},
		{Name: "Pittsburgh", Lat: 40.44, Lon: -80.0, Region: "north-america", Country: "US",
			Films: []string{"The Silence of the Lambs", "The Deer Hunter", "Night of the Living Dead"}},
		{Name: "Baltimore", Lat: 39.29, Lon: -76.61, Region: "north-america", Country: "US",
			Films: []string{"The Wire", "Twelve Monkeys", "The Social Network"}},
		{Name: "Quebec City", Lat: 46.81, Lon: -71.21, Region: "north-america", Country: "CA",
			Films: []string{"I Confess", "Taking Lives"}},
		{Name: "Calgary", Lat: 51.05, Lon: -114.07, Region: "north-america", Country: "CA",
			Films: []string{"The Revenant", "The Last of Us", "Fargo"}},

		// Latin America and the Caribbean.
		{Name: "Rio de Janeiro", Lat: -22.91, Lon: -43.17, Region: "latin-america", Country: "BR",
			Films: []string{"City of God", "Moonraker", "Fast Five"}},
		{Name: "São Paulo", Lat: -23.55, Lon: -46.63, Region: "latin-america", Country: "BR",
			Films: []string{"Blindness", "Carandiru", "Black Mirror"}},
		{Name: "Buenos Aires", Lat: -34.6, Lon: -58.38, Region: "latin-america", Country: "AR",
			Films: []string{"Evita", "The Secret in Their Eyes", "Nine Queens"}},
		{Name: "Iguazu Falls", Lat: -25.69, Lon: -54.44, Region: "latin-america", Country: "AR",
			Films: []string{"Happy Together"}},
		{Name: "Mexico City", Lat: 19.43, Lon: -99.13, Region: "latin-america", Country: "MX",
			Films: []string{"Roma", "Spectre"}},
		{Name: "Puerto Vallarta", Lat: 20.65, Lon: -105.23, Region: "latin-america", Country: "MX",
			Films: []string{"Predator", "The Night of the Iguana"}},
		{Name: "Havana", Lat: 23.11, Lon: -82.37, Region: "latin-america", Country: "CU",
			Films: []string{"7 Days in Havana", "Our Consul in Havana"}},
		{Name: "Cartagena", Lat: 10.39, Lon: -75.48, Region: "latin-america", Country: "CO",
			Films: []string{"Long Shot", "Venom: The Last Dance"}},
		{Name: "Bogotá", Lat: 4.71, Lon: -74.07, Region: "latin-america", Country: "CO",
			Films: []string{"Narcos"}},
		{Name: "Cusco", Lat: -13.53, Lon: -71.97, Region: "latin-america", Country: "PE",
			Films: []string{"Transformers: Rise of the Beasts"}},
		{Name: "Salar de Uyuni", Lat: -20.13, Lon: -67.49, Region: "latin-america", Country: "BO",
			Films: []string{"Star Wars: The Last Jedi"}},
		{Name: "Panama City", Lat: 8.98, Lon: -79.52, Region: "latin-america", Country: "PA",
			Films: []string{"The Suicide Squad"}},

		// Africa.
		{Name: "Cape Town", Lat: -33.92, Lon: 18.42, Region: "africa", Country: "ZA",
			Films: []string{"Invictus", "The Crown", "Homeland"}},
		{Name: "Johannesburg", Lat: -26.2, Lon: 28.05, Region: "africa", Country: "ZA",
			Films: []string{"District 9", "Avengers: Age of Ultron", "Chappie"}},
		{Name: "Marrakesh", Lat: 31.63, Lon: -8.0, Region: "africa", Country: "MA",
			Films: []string{"The Man Who Knew Too Much", "The Night Manager", "The Odyssey"}},
		{Name: "Casablanca", Lat: 33.57, Lon: -7.59, Region: "africa", Country: "MA",
			Films: []string{"Contagion", "Io Capitano", "Horses of God"}},
		{Name: "Tangier", Lat: 35.76, Lon: -5.83, Region: "africa", Country: "MA",
			Films: []string{"Inception", "The Bourne Ultimatum"}},
		{Name: "Ouarzazate", Lat: 30.92, Lon: -6.89, Region: "africa", Country: "MA",
			Films: []string{"The Odyssey", "Legionnaire"}},
		{Name: "Rabat", Lat: 34.02, Lon: -6.84, Region: "africa", Country: "MA",
			Films: []string{"Mission: Impossible - Rogue Nation", "Free Men"}},
		{Name: "Cairo", Lat: 30.04, Lon: 31.24, Region: "africa", Country: "EG",
			Films: []string{"The Spy Who Loved Me"}},
		{Name: "Alexandria", Lat: 31.2, Lon: 29.92, Region: "africa", Country: "EG",
			Films: []string{"Wonder Woman 1984"}},
		{Name: "Masai Mara", Lat: -1.49, Lon: 35.14, Region: "africa", Country: "KE",
			Films: []string{"African Cats"}},
		{Name: "Lagos", Lat: 6.52, Lon: 3.38, Region: "africa", Country: "NG",
			Films: []string{"Children of Blood and Bone", "30 Days in Atlanta"}},
		{Name: "Algiers", Lat: 36.75, Lon: 3.06, Region: "africa", Country: "DZ",
			Films: []string{"The Battle of Algiers", "Z"}},
		{Name: "Dakar", Lat: 14.72, Lon: -17.47, Region: "africa", Country: "SN",
			Films: []string{"Io Capitano", "Wara"}},
		{Name: "Accra", Lat: 5.6, Lon: -0.19, Region: "africa", Country: "GH",
			Films: []string{"The Endless Summer"}},
		{Name: "Tunis", Lat: 36.81, Lon: 10.18, Region: "africa", Country: "TN",
			Films: []string{"Star Wars", "Raiders of the Lost Ark", "The English Patient"}},

		// East Asia.
		{Name: "Tokyo", Lat: 35.68, Lon: 139.69, Region: "east-asia", Country: "JP",
			Films: []string{"Lost in Translation", "Perfect Days", "Inception"}},
		{Name: "Kyoto", Lat: 35.01, Lon: 135.77, Region: "east-asia", Country: "JP",
			Films: []string{"Lost in Translation"}},
		{Name: "Osaka", Lat: 34.69, Lon: 135.5, Region: "east-asia", Country: "JP",
			Films: []string{"Rurouni Kenshin: The Beginning"}},
		{Name: "Seoul", Lat: 37.57, Lon: 126.98, Region: "east-asia", Country: "KR",
			Films: []string{"Parasite", "Squid Game", "Oldboy"}},
		{Name: "Beijing", Lat: 39.9, Lon: 116.41, Region: "east-asia", Country: "CN",
			Films: []string{"The Last Emperor", "House of Flying Daggers", "Kill Bill: Vol. 1"}},
		{Name: "Shanghai", Lat: 31.23, Lon: 121.47, Region: "east-asia", Country: "CN",
			Films: []string{"Her", "Empire of the Sun", "Skyfall"}},
		{Name: "Hong Kong", Lat: 22.32, Lon: 114.17, Region: "east-asia", Country: "HK",
			Films: []string{"Enter the Dragon", "Chungking Express", "The Dark Knight"}},
		{Name: "Macau", Lat: 22.2, Lon: 113.54, Region: "east-asia", Country: "MO",
			Films: []string{"In the Mood for Love", "Shang-Chi and the Legend of the Ten Rings", "Now You See Me 2"}},
		{Name: "Taipei", Lat: 25.03, Lon: 121.57, Region: "east-asia", Country: "TW",
			Films: []string{"Life of Pi", "Lucy"}},

		// Southeast Asia.
		{Name: "Bangkok", Lat: 13.76, Lon: 100.5, Region: "southeast-asia", Country: "TH",
			Films: []string{"The Deer Hunter", "The Killing Fields", "The Hangover Part II"}},
		{Name: "Phuket", Lat: 7.88, Lon: 98.39, Region: "southeast-asia", Country: "TH",
			Films: []string{"American Assassin"}},
		{Name: "Ho Chi Minh City", Lat: 10.82, Lon: 106.63, Region: "southeast-asia", Country: "VN",
			Films: []string{"Da 5 Bloods"}},
		{Name: "Singapore", Lat: 1.29, Lon: 103.85, Region: "southeast-asia", Country: "SG",
			Films: []string{"Krrish"}},
		{Name: "Kuala Lumpur", Lat: 3.14, Lon: 101.69, Region: "southeast-asia", Country: "MY",
			Films: []string{"Entrapment"}},
		{Name: "Manila", Lat: 14.6, Lon: 120.98, Region: "southeast-asia", Country: "PH",
			Films: []string{"The Bourne Legacy"}},
		{Name: "Palawan", Lat: 9.83, Lon: 118.74, Region: "southeast-asia", Country: "PH",
			Films: []string{"The Bourne Legacy", "Money Heist"}},
		{Name: "Bali", Lat: -8.34, Lon: 115.09, Region: "southeast-asia", Country: "ID",
			Films: []string{"The Fall"}},

		// South Asia.
		{Name: "Mumbai", Lat: 19.08, Lon: 72.88, Region: "south-asia", Country: "IN",
			Films: []string{"Slumdog Millionaire", "My Name Is Khan", "Tenet"}},
		{Name: "Delhi", Lat: 28.61, Lon: 77.21, Region: "south-asia", Country: "IN",
			Films: []string{"PK", "Rang De Basanti", "Monsoon Wedding"}},
		{Name: "Jaipur", Lat: 26.91, Lon: 75.79, Region: "south-asia", Country: "IN",
			Films: []string{"The Fall"}},
		{Name: "Kathmandu", Lat: 27.72, Lon: 85.32, Region: "south-asia", Country: "NP",
			Films: []string{"Doctor Strange", "Everest"}},

		// Middle East.
		{Name: "Wadi Rum", Lat: 29.58, Lon: 35.42, Region: "middle-east", Country: "JO",
			Films: []string{"Dune", "The Martian", "Rogue One: A Star Wars Story"}},
		{Name: "Dubai", Lat: 25.2, Lon: 55.27, Region: "middle-east", Country: "AE",
			Films: []string{"Mission: Impossible - Ghost Protocol", "Star Trek Beyond", "Syriana"}},
		{Name: "Abu Dhabi", Lat: 24.45, Lon: 54.38, Region: "middle-east", Country: "AE",
			Films: []string{"Dune: Part Two", "Furious 7"}},
		{Name: "Tel Aviv", Lat: 32.09, Lon: 34.78, Region: "middle-east", Country: "IL",
			Films: []string{"Paradise Now", "Homeland", "Shtisel"}},
		{Name: "Tehran", Lat: 35.69, Lon: 51.39, Region: "middle-east", Country: "IR",
			Films: []string{"A Separation", "Taste of Cherry", "Children of Heaven"}},

		// Oceania, Hawaii included.
		{Name: "Sydney", Lat: -33.87, Lon: 151.21, Region: "oceania", Country: "AU",
			Films: []string{"The Matrix", "Moulin Rouge!", "The Great Gatsby"}},
		{Name: "Melbourne", Lat: -37.81, Lon: 144.96, Region: "oceania", Country: "AU",
			Films: []string{"Lion", "Predestination", "Knowing"}},
		{Name: "Gold Coast", Lat: -28.02, Lon: 153.4, Region: "oceania", Country: "AU",
			Films: []string{"Thor: Ragnarok", "Aquaman"}},
		{Name: "Broken Hill", Lat: -31.95, Lon: 141.47, Region: "oceania", Country: "AU",
			Films: []string{"The Adventures of Priscilla, Queen of the Desert", "Mission: Impossible II"}},
		{Name: "Coober Pedy", Lat: -29.01, Lon: 134.75, Region: "oceania", Country: "AU",
			Films: []string{"Mad Max Beyond Thunderdome", "Red Planet"}},
		{Name: "Queenstown", Lat: -45.03, Lon: 168.66, Region: "oceania", Country: "NZ",
			Films: []string{"Mission: Impossible - Fallout"}},
		{Name: "Wellington", Lat: -41.29, Lon: 174.78, Region: "oceania", Country: "NZ",
			Films: []string{"Ghost in the Shell", "Pete's Dragon"}},
		{Name: "Matamata", Lat: -37.81, Lon: 175.77, Region: "oceania", Country: "NZ",
			Films: []string{"The Lord of the Rings: The Fellowship of the Ring"}},
		{Name: "Fiji", Lat: -17.71, Lon: 178.07, Region: "oceania", Country: "FJ",
			Films: []string{"Cast Away", "The Blue Lagoon"}},
		{Name: "Honolulu", Lat: 21.31, Lon: -157.86, Region: "oceania", Country: "US",
			Films: []string{"From Here to Eternity", "Lost", "Jurassic World"}},
		{Name: "Kauai", Lat: 22.08, Lon: -159.5, Region: "oceania", Country: "US",
			Films: []string{"Jurassic Park", "Raiders of the Lost Ark"}},

		// The poles.
		{Name: "Svalbard", Lat: 78.22, Lon: 15.65, Region: "polar", Country: "NO",
			Films: []string{"The North Water"}},
		{Name: "Antarctica", Lat: -77.85, Lon: 166.67, Region: "polar", Country: "AQ",
			Films: []string{"March of the Penguins 2: The Next Step"}},
	}
	for i := range spots {
		spots[i].Place = "/place?q=" + url.QueryEscape(spots[i].Name)
		for _, film := range spots[i].Films {
			spots[i].Released = append(spots[i].Released, homeReleases[film])
		}
	}
	return spots
}

// homeDay formats a date as the key the browser matches against its own
// local date.
func homeDay(t time.Time) string {
	return t.Format("2006-01-02")
}

// homeAnniversary reports whether one of the spot's films first came out on
// the given day's month and day in an earlier year. A film less than a year
// old has no anniversary yet.
func homeAnniversary(spot homeSpot, day string) bool {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return false
	}
	for _, released := range spot.Released {
		r, err := time.Parse(time.DateOnly, released)
		if err != nil {
			continue
		}
		if r.Month() == d.Month() && r.Day() == d.Day() && r.Year() < d.Year() {
			return true
		}
	}
	return false
}

// pickHomeSpots chooses the given day's spots from the pool, returned as
// indexes into pool. Each region contributes its daily share. Within a region
// a spot with a film anniversary that day ranks first, and the rest are
// ranked by a hash of the day and the spot's name, which mixes them afresh
// each day but always the same way for the same day, so every viewer on one
// date sees one set. Past its anniversary spots, a region takes at most one
// spot per country until every country it holds is in, then fills from the
// rest.
func pickHomeSpots(pool []homeSpot, day string) []int {
	byRegion := make(map[string][]int)
	for i, spot := range pool {
		byRegion[spot.Region] = append(byRegion[spot.Region], i)
	}
	var picks []int
	for _, region := range homeRegions {
		ranked := append([]int(nil), byRegion[region.Name]...)
		rank := make(map[int]uint64, len(ranked))
		anniversary := make(map[int]bool, len(ranked))
		for _, i := range ranked {
			h := fnv.New64a()
			h.Write([]byte(day + "|" + pool[i].Name))
			rank[i] = h.Sum64()
			anniversary[i] = homeAnniversary(pool[i], day)
		}
		sort.Slice(ranked, func(a, b int) bool {
			x, y := ranked[a], ranked[b]
			if anniversary[x] != anniversary[y] {
				return anniversary[x]
			}
			return rank[x] < rank[y]
		})

		taken := make(map[int]bool)
		countries := make(map[string]bool)
		var chosen []int
		for _, i := range ranked {
			if len(chosen) == region.Daily {
				break
			}
			if anniversary[i] || !countries[pool[i].Country] {
				countries[pool[i].Country] = true
				taken[i] = true
				chosen = append(chosen, i)
			}
		}
		for _, i := range ranked {
			if len(chosen) == region.Daily {
				break
			}
			if !taken[i] {
				taken[i] = true
				chosen = append(chosen, i)
			}
		}
		picks = append(picks, chosen...)
	}
	return picks
}

// homePins is the home globe's inline data: the spots any carried day shows,
// and each day's picks as indexes into them. The browser shows the picks for
// its own local date, so the set turns over at the viewer's midnight whatever
// the server's time zone or the edge cache's age.
type homePins struct {
	// Today is the server's date, the browser's fallback when its own date is
	// not carried.
	Today string `json:"today"`
	// Spots holds every spot that some carried day picks.
	Spots []homeSpot `json:"spots"`
	// Days maps each carried date to its picks, as indexes into Spots.
	Days map[string][]int `json:"days"`
}

// releasedSpots keeps, in each spot, only the films released on or before
// day, and drops the spots left with none, so the globe never promises a film
// that is not out yet.
func releasedSpots(pool []homeSpot, day string) []homeSpot {
	out := make([]homeSpot, 0, len(pool))
	for _, spot := range pool {
		kept := spot
		kept.Films, kept.Released = nil, nil
		for i, film := range spot.Films {
			if i < len(spot.Released) && spot.Released[i] != "" && spot.Released[i] <= day {
				kept.Films = append(kept.Films, film)
				kept.Released = append(kept.Released, spot.Released[i])
			}
		}
		if len(kept.Films) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// buildHomePins picks the spots for the day before now through homePickDays
// days, keeping each spot once. Films not yet released on now's date, and
// films gaps says their place page no longer lists, are left off.
func buildHomePins(now time.Time, gaps *pinGaps) homePins {
	pool := withoutGaps(releasedSpots(homePool(), homeDay(now)), gaps)
	pins := homePins{Today: homeDay(now), Days: make(map[string][]int, homePickDays)}
	at := make(map[int]int)
	for d := -1; d < homePickDays-1; d++ {
		day := homeDay(now.AddDate(0, 0, d))
		var picks []int
		for _, i := range pickHomeSpots(pool, day) {
			j, ok := at[i]
			if !ok {
				j = len(pins.Spots)
				at[i] = j
				pins.Spots = append(pins.Spots, pool[i])
			}
			picks = append(picks, j)
		}
		pins.Days[day] = picks
	}
	return pins
}

// homePinsJS returns the home globe's pins as JSON for an inline script
// block.
func homePinsJS(now time.Time, gaps *pinGaps) (template.JS, error) {
	raw, err := json.Marshal(buildHomePins(now, gaps))
	if err != nil {
		return "", fmt.Errorf("home pins marshal failed: %w", err)
	}
	return template.JS(raw), nil
}
