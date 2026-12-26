package web

import (
	"encoding/json"
	"html/template"

	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// schemaContext names the vocabulary the page facts are written in.
	schemaContext = "https://schema.org"
	// personType is the schema.org type of a person.
	personType = "Person"
	// placeType is the schema.org type of a place.
	placeType = "Place"
)

// namedFact is a person or place named in a page's facts.
type namedFact struct {
	// Type is the schema.org type.
	Type string `json:"@type"`
	// Name is the person's or place's name.
	Name string `json:"name"`
}

// titleFact is a film or series as search engines read one.
type titleFact struct {
	// Context is schemaContext on the outermost fact, empty inside another.
	Context string `json:"@context,omitempty"`
	// Type is Movie or TVSeries, or CreativeWork when it is not known which.
	Type string `json:"@type"`
	// Name is the title.
	Name string `json:"name"`
	// URL is the title's page on the site, empty when it has none here.
	URL string `json:"url,omitempty"`
	// Image is the poster.
	Image string `json:"image,omitempty"`
	// Created is the release date.
	Created string `json:"dateCreated,omitempty"`
	// Directors are the credited directors.
	Directors []namedFact `json:"director,omitempty"`
	// Actors are the people shown on the page's cast shelf.
	Actors []namedFact `json:"actor,omitempty"`
	// Shot lists where it was filmed.
	Shot []namedFact `json:"locationCreated,omitempty"`
	// Set lists where the story takes place.
	Set []namedFact `json:"contentLocation,omitempty"`
	// SameAs is the title's IMDB page.
	SameAs string `json:"sameAs,omitempty"`
}

// listEntry is one numbered title in a place's list.
type listEntry struct {
	// Type is always ListItem.
	Type string `json:"@type"`
	// Position counts from 1.
	Position int `json:"position"`
	// Item is the title.
	Item titleFact `json:"item"`
}

// titleList is the list of titles a place page shows.
type titleList struct {
	// Type is always ItemList.
	Type string `json:"@type"`
	// Entries are the titles in the order shown.
	Entries []listEntry `json:"itemListElement"`
}

// placeFact is a place page as search engines read one.
type placeFact struct {
	// Context is schemaContext.
	Context string `json:"@context"`
	// Type is always CollectionPage.
	Type string `json:"@type"`
	// Name is the page's heading.
	Name string `json:"name"`
	// URL is the page's address.
	URL string `json:"url"`
	// Description is the page's one line.
	Description string `json:"description"`
	// About is the place.
	About namedFact `json:"about"`
	// List holds the titles shown.
	List titleList `json:"mainEntity"`
}

// titleFacts states a title's page: what it is, who made it, and where it was
// filmed and set. The rating stays out, since it is not this site's own.
func titleFacts(m *model.Movie) titleFact {
	fact := briefFact(*m)
	fact.Context = schemaContext
	for _, name := range m.DirectorNames() {
		fact.Directors = append(fact.Directors, namedFact{Type: personType, Name: name})
	}
	for _, p := range m.Cast {
		fact.Actors = append(fact.Actors, namedFact{Type: personType, Name: p.Name})
	}
	fact.Shot, fact.Set = placeNames(m.Locations), placeNames(m.SetIn)
	fact.SameAs = m.IMDBURL
	return fact
}

// briefFact states only what a list needs to say about a title.
func briefFact(m model.Movie) titleFact {
	kind := "Movie"
	if m.IsTV() {
		kind = "TVSeries"
	}
	if m.TMDBID == 0 {
		// Only its name and year are known.
		kind = "CreativeWork"
	}
	fact := titleFact{Type: kind, Name: m.Title, Image: m.PosterURL, Created: m.ReleaseDate}
	if link := m.Link(); link != "" {
		fact.URL = siteURL + link
	} else {
		fact.SameAs = m.IMDBURL
	}
	return fact
}

// placeNames names each place once, leaving out a country that only paid for
// the title and a place only a category or a bare country record gives.
func placeNames(places []model.Location) []namedFact {
	var out []namedFact
	seen := map[string]bool{}
	for _, l := range places {
		if l.Name == "" || seen[l.Name] || l.Source == "country" || l.CategoryOnly || l.CountryOnly {
			continue
		}
		seen[l.Name] = true
		out = append(out, namedFact{Type: placeType, Name: l.Name})
	}
	return out
}

// placeFacts states a place's page and the titles it shows.
func placeFacts(name, address, description string, titles []model.Movie) placeFact {
	list := titleList{Type: "ItemList", Entries: make([]listEntry, 0, len(titles))}
	for i, m := range titles {
		list.Entries = append(list.Entries, listEntry{Type: "ListItem", Position: i + 1, Item: briefFact(m)})
	}
	return placeFact{
		Context: schemaContext, Type: "CollectionPage", Name: "Movies filmed in " + withThe(name),
		URL: address, Description: description, About: namedFact{Type: placeType, Name: name}, List: list,
	}
}

// factsJS writes a page's facts for its script element. It is safe there
// because json.Marshal escapes the characters that could end the script.
func (s *Server) factsJS(facts any) template.JS {
	raw, err := json.Marshal(facts)
	if err != nil {
		s.log.Error("page facts marshal failed", "err", err)
		return ""
	}
	return template.JS(raw)
}
