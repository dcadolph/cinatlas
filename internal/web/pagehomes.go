package web

import (
	"slices"
	"time"
)

// homesHidden is when the site stopped naming private homes. A page saved
// before it may still name one.
var homesHidden = time.Date(2026, 12, 26, 15, 25, 0, 0, time.UTC)

// homePages lists the pages that named a private home until then.
var homePages = []string{
	"/movie/11386-the-crying-game", "/movie/13446-withnail-i", "/movie/14833-house",
	"/movie/204345-the-tango-of-our-childhood", "/movie/27924-autumn-marathon", "/movie/27936-micmacs",
	"/movie/31102-pollyanna", "/movie/324552-john-wick-chapter-2", "/movie/412214-off-the-map",
	"/movie/42217-bobby-deerfield", "/movie/466272-once-upon-a-time-in-hollywood",
	"/movie/55398-inspector-palmus-error", "/movie/57930-like-two-crocodiles",
	"/movie/619730-dont-worry-darling", "/movie/620-ghostbusters", "/movie/64328-the-muppets",
	"/movie/771-home-alone", "/movie/9472-dodgeball-a-true-underdog-story", "/movie/96-beverly-hills-cop-ii",
	"/movie/12620-the-house-bunny", "/tv/1396-breaking-bad", "/tv/256270-life-on-seacrow-island",
	"/tv/46878-the-village", "/tv/67198-star-trek-discovery", "/tv/76331-succession",
	"/place/county-clare-ireland",
}

// dropHomePages removes the saved pages that may still name a private home, so
// crawlers get one drawn anew.
func (p *pageStore) dropHomePages() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, page := range p.byPath {
		if page.Built.Before(homesHidden) && slices.Contains(homePages, page.Path) {
			p.drop(page)
		}
	}
}
