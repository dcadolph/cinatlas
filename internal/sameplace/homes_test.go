package sameplace

import (
	"regexp"
	"slices"
	"testing"
)

// TestHomes checks every home goes once, to a whole town that is no home, and
// that an item leads to it.
func TestHomes(t *testing.T) {
	t.Parallel()
	item := regexp.MustCompile(`^Q[1-9][0-9]*$`)
	gone := map[string]bool{}
	for _, p := range Homes() {
		if !item.MatchString(p.Goes) || !item.MatchString(p.Stays) || p.Name == "" || p.Lat == 0 || p.Lon == 0 {
			t.Errorf("%s: the line lacks an item, a town, or a point: %+v", p.Goes, p)
		}
		if gone[p.Goes] || slices.Contains(publicAddresses, p.Goes) || slices.ContainsFunc(All(), func(o Pair) bool { return o.Goes == p.Goes }) {
			t.Errorf("%s is listed twice", p.Goes)
		}
		gone[p.Goes] = true
		if got := Of(p.Goes); got != p.Stays {
			t.Errorf("Of(%q) = %q, want %q", p.Goes, got, p.Stays)
		}
	}
	for _, p := range Homes() {
		if gone[p.Stays] {
			t.Errorf("%s is a town and a home", p.Stays)
		}
	}
}

// TestHomeAddress checks which names read as a home's street address.
func TestHomeAddress(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"12 Example Drive Northeast": true, "1 and 3, Example Street E1": true, "27-35 Example Place": true,
		"27553 CA-1, Malibu, CA 90265, USA": true, "Beispielstraße 13": true, "Landhaus Beispielstraße 13": true,
		"Esimerkkikatu 9": true, "Exempelvägen 1-3": true, "Example Street 23 k1, Saint Petersburg": true,
		"Example Street, 5": true, "Példa út 134. (Komárom)": true, "Usedlost čp. 27": true, "Via Esempio 5": true,
		"110th Street": false, "Fifth Avenue": false, "Area 51": false, "Stage 5": false, "Route 66": false,
		"16th arrondissement of Paris": false, "Tower 42": false, "24 Hours of Le Mans": false, "Albuquerque": false,
		"U.S. Route 101": false, "rue du 8-Mai-1945": false, "": false,
	} {
		if got := HomeAddress("Q1", name); got != want {
			t.Errorf("HomeAddress(%q) = %v, want %v", name, got, want)
		}
	}
	if HomeAddress("Q169101", "10 Downing Street") {
		t.Error("a checked public place counts as a home")
	}
	for in, want := range map[string]string{"1 Example Drive, Canyon, Los Angeles": "Los Angeles", "1 Example Drive": "", "Example Street, 5": ""} {
		if got := Around(in); got != want {
			t.Errorf("Around(%q) = %q, want %q", in, got, want)
		}
	}
}
