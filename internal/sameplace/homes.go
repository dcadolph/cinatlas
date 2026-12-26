package sameplace

import (
	"regexp"
	"slices"
	"strings"
)

// town is a town that stands in for the homes in it.
type town struct {
	// Item is the town's item id.
	Item string
	// Name is the town's name.
	Name string
	// Lat is the town's latitude in decimal degrees.
	Lat float64
	// Lon is the town's longitude in decimal degrees.
	Lon float64
	// Homes lists the item ids of the homes in the town.
	Homes []string
}

// towns is the hand list of private homes titles were shot at or set in, by
// town. The site never names or pins one: its titles go to the town. The list
// holds item ids only, so that it gives no address away either. A building
// nobody can tell from a home counts as one.
var towns = []town{
	{Item: "Q34804", Name: "Albuquerque", Lat: 35.084444, Lon: -106.650278, Homes: []string{"Q133255718", "Q133248754"}},
	{Item: "Q387047", Name: "Malibu", Lat: 34.035, Lon: -118.695, Homes: []string{"Q58217843"}},
	{Item: "Q65", Name: "Los Angeles", Lat: 34.05223, Lon: -118.24368,
		Homes: []string{"Q3596813", "Q22021577", "Q104536825", "Q1783719"}},
	{Item: "Q485176", Name: "Pasadena", Lat: 34.1475, Lon: -118.143889, Homes: []string{"Q965011"}},
	{Item: "Q433701", Name: "Altadena", Lat: 34.188611, Lon: -118.134722, Homes: []string{"Q8032462"}},
	{Item: "Q488004", Name: "Palm Springs", Lat: 33.823889, Lon: -116.530278, Homes: []string{"Q6378695"}},
	{Item: "Q212991", Name: "Santa Rosa", Lat: 38.448611, Lon: -122.704722, Homes: []string{"Q14683304"}},
	{Item: "Q1016595", Name: "Winnetka", Lat: 42.106111, Lon: -87.737778, Homes: []string{"Q104029550"}},
	{Item: "Q60", Name: "New York City", Lat: 40.712778, Lon: -74.006111, Homes: []string{"Q4640603", "Q284013"}},
	{Item: "Q172", Name: "Toronto", Lat: 43.670278, Lon: -79.386667, Homes: []string{"Q18683358"}},
	{Item: "Q84", Name: "London", Lat: 51.507222, Lon: -0.1275,
		Homes: []string{"Q26318307", "Q116215398", "Q68300873", "Q130721669", "Q120489549"}},
	{Item: "Q2446084", Name: "Heckfield", Lat: 51.342317, Lon: -0.974069, Homes: []string{"Q26672667"}},
	{Item: "Q796625", Name: "Edale", Lat: 53.366, Lon: -1.816, Homes: []string{"Q26622831"}},
	{Item: "Q181862", Name: "County Clare", Lat: 52.833333, Lon: -9, Homes: []string{"Q58412802"}},
	{Item: "Q189715", Name: "Courbevoie", Lat: 48.897222, Lon: 2.252222, Homes: []string{"Q3457728"}},
	{Item: "Q208313", Name: "Le Blanc-Mesnil", Lat: 48.938611, Lon: 2.461111, Homes: []string{"Q17309917"}},
	{Item: "Q64", Name: "Berlin", Lat: 52.516667, Lon: 13.383333, Homes: []string{"Q61769045", "Q32318698"}},
	{Item: "Q503160", Name: "Wolfratshausen", Lat: 47.913333, Lon: 11.427778, Homes: []string{"Q120667239"}},
	{Item: "Q9906", Name: "Blaricum", Lat: 52.2728, Lon: 5.2422, Homes: []string{"Q17459985"}},
	{Item: "Q14914180", Name: "Tremezzina", Lat: 45.98096, Lon: 9.20284, Homes: []string{"Q90472450"}},
	{Item: "Q42942", Name: "Lierna", Lat: 45.9581, Lon: 9.3051, Homes: []string{"Q98211889"}},
	{Item: "Q2081396", Name: "Dobrovíz", Lat: 50.113139, Lon: 14.217806, Homes: []string{"Q31208440"}},
	{Item: "Q625154", Name: "Komárom", Lat: 47.74, Lon: 18.121667, Homes: []string{"Q141646457"}},
	{Item: "Q580", Name: "Łódź", Lat: 51.75, Lon: 19.466667, Homes: []string{"Q9374754"}},
	{Item: "Q199500", Name: "Gyumri", Lat: 40.783333, Lon: 43.833333, Homes: []string{"Q43064183"}},
	{Item: "Q656", Name: "Saint Petersburg", Lat: 59.95, Lon: 30.316667, Homes: []string{"Q124402034", "Q124432555"}},
	{Item: "Q1757", Name: "Helsinki", Lat: 60.170833, Lon: 24.9375,
		Homes: []string{"Q98410481", "Q98432793", "Q98407236", "Q98433298"}},
	{Item: "Q1754", Name: "Stockholm", Lat: 59.329444, Lon: 18.068611, Homes: []string{"Q101950365", "Q10602933"}},
	{Item: "Q113692", Name: "Haninge Municipality", Lat: 59.166667, Lon: 18.133333, Homes: []string{"Q136687327"}},
}

// publicAddresses lists the places named by a house number and a street that
// were checked and are no home, such as offices and studios.
var publicAddresses = []string{
	"Q1050074",  // 28 Liberty Street, offices.
	"Q680614",   // 30 Rockefeller Plaza, offices.
	"Q169101",   // 10 Downing Street, the seat of a government.
	"Q243921",   // 555 California Street, offices.
	"Q17550035", // 3 Savile Row, once a record company's offices.
	"Q2943880",  // 1211 Avenue of the Americas, offices.
	"Q55293141", // Via Ulrico Hoepli 5, offices.
	"Q4646398",  // 9 Channel Nine Court, television studios.
}

// homes holds one pair for each home, the town staying.
var homes = func() []Pair {
	var out []Pair
	for _, t := range towns {
		for _, home := range t.Homes {
			out = append(out, Pair{Goes: home, Stays: t.Item, Name: t.Name, Lat: t.Lat, Lon: t.Lon})
		}
	}
	return out
}()

// Homes returns a pair for each private home on the hand list, whose record
// that stays is its town.
func Homes() []Pair {
	return slices.Clone(homes)
}

var (
	// numberFirst matches a name that opens with a house number and has a street.
	numberFirst = regexp.MustCompile(`(?i)^\d+[a-z]?(\s*[-–/]\s*\d+[a-z]?|\s(and|&)\s\d+)?,?\s.*(\b(street|st|road|rd|avenue|ave|lane|ln|` +
		`drive|dr|boulevard|blvd|court|ct|terrace|crescent|gardens|mews|close|row|place|plaza|way|square|walk|grove|parkway|` +
		`highway|rue|quai)\b|\b[a-z]{2}-\d)`)
	// numberLast matches a name that has a street and then a house number.
	numberLast = regexp.MustCompile(`(?i)(\b(street|lane|avenue|via|viale|corso|calle|rua|ulica|ulitsa)\b|(^|\s)(čp\.?|utca|út|útja|tér)|` +
		`\pL{2,}(straße|strasse|gasse|weg|allee|platz|damm|ufer|vägen|gatan|gränd|kroken|vej|gade|katu|tie|polku|aukio|kuja|ranta|` +
		`straat|laan|gracht|kade))[^\d]*\s\d+[a-z]?([-/]\d+[a-z]?)?\.?(\s[a-z]\d*)?(\s*[,(-].*)?$`)
)

// HomeAddress reports whether a place's name is a house number and a street
// and nobody has checked that the place is no home.
func HomeAddress(item, name string) bool {
	return (numberFirst.MatchString(name) || numberLast.MatchString(name)) && !slices.Contains(publicAddresses, item)
}

// Around returns the town a street address ends in, such as "Los Angeles", or
// "" when it names none.
func Around(address string) string {
	at := strings.LastIndex(address, ",")
	if at < 0 {
		return ""
	}
	last := strings.TrimSpace(address[at+1:])
	if strings.ContainsAny(last, "0123456789") {
		return ""
	}
	return last
}
