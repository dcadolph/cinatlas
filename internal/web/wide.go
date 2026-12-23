package web

import (
	"strings"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// widePlaces are a title's filming places when none is smaller than a state.
type widePlaces []model.Location

// wideOnly returns places when every one is a state, a country, or larger.
// It returns nil when any is smaller, and leaves out a country that only paid
// for the title.
func wideOnly(places []model.Location) widePlaces {
	var out widePlaces
	for _, l := range places {
		switch {
		case l.Source == "country":
		case !l.Wide:
			return nil
		default:
			out = append(out, l)
		}
	}
	return out
}

// onlyPaidFor reports whether places holds nothing but countries that paid
// for the title, which say nothing of where it was shot.
func onlyPaidFor(places []model.Location) bool {
	for _, l := range places {
		if l.Source != "country" {
			return false
		}
	}
	return true
}

// Lead is what the line says ahead of the names.
func (w widePlaces) Lead() string {
	countries := true
	for _, l := range w {
		countries = countries && wikidata.IsCountry(l.Item, l.Name)
	}
	switch {
	case countries && len(w) == 1:
		return "Only the country is recorded:"
	case countries:
		return "Only the countries are recorded:"
	case len(w) == 1:
		return "Only a wide area is recorded:"
	}
	return "Only wide areas are recorded:"
}

// sourceLabel names where a place's record comes from, by its source and the
// page that source links.
func sourceLabel(source, link string) string {
	switch source {
	case "wikidata":
		return "Wikidata"
	case "wikipedia":
		// A stand-in rests on its whole article, and any other place on the
		// section its link opens.
		if !strings.Contains(link, "#") {
			return "Wikipedia"
		}
		return "Wikipedia filming section"
	case locate.CategorySource:
		return "Wikipedia category"
	case "country":
		return "Country that made it"
	}
	return source
}
