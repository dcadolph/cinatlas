package tmdb

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/model"
)

// storefronts are services that only rent or sell titles, which a viewer
// never subscribes to, named by their model.ServiceFamily.
var storefronts = map[string]bool{
	"amazon video":       true,
	"google play movies": true,
	"fandango at home":   true,
	"fandango":           true,
	"microsoft store":    true,
	"spectrum on demand": true,
	"vudu":               true,
	"redbox":             true,
}

// serviceProviderDTO is one entry in TMDB's list of the services a country
// has.
type serviceProviderDTO struct {
	// ID is TMDB's provider id.
	ID int `json:"provider_id"`
	// Name is the provider name, which may name a channel or a price tier.
	Name string `json:"provider_name"`
	// LogoPath is the logo image path on the TMDB image CDN.
	LogoPath string `json:"logo_path"`
	// Priorities maps a country code to how prominently TMDB lists the
	// provider there, lowest first.
	Priorities map[string]int `json:"display_priorities"`
	// Priority is the provider's prominence where no country says otherwise.
	Priority int `json:"display_priority"`
}

// rank returns how prominently the provider is listed in the region.
func (p serviceProviderDTO) rank(region string) int {
	if r, ok := p.Priorities[region]; ok {
		return r
	}
	return p.Priority
}

// WatchServices returns every streaming service TMDB knows in the region, or
// in the client's own region when region is empty, most prominent first. Each
// service folds in the channels and price tiers it is sold as, and stores that
// only rent or sell are left out. The list follows TMDB's, so a new service
// appears as soon as TMDB lists it.
func (c *HTTPClient) WatchServices(ctx context.Context, region string) ([]model.Service, error) {
	region = strings.ToUpper(strings.TrimSpace(region))
	if region == "" {
		region = c.region
	}
	q := url.Values{"watch_region": {region}, "language": {"en-US"}}
	var (
		lists [2][]serviceProviderDTO
		errs  [2]error
		wg    sync.WaitGroup
	)
	for i, media := range []string{"movie", "tv"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var dto struct {
				Results []serviceProviderDTO `json:"results"`
			}
			errs[i] = c.get(ctx, "/watch/providers/"+media, q, &dto)
			lists[i] = dto.Results
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return groupServices(region, append(lists[0], lists[1]...)), nil
}

// serviceGroup gathers the providers that sell one service.
type serviceGroup struct {
	// family is the service's model.ServiceFamily.
	family string
	// rank is the best prominence among its providers.
	rank int
	// members are its providers, most prominent first once sorted.
	members []serviceProviderDTO
}

// groupServices folds providers into services by family, drops storefronts,
// and orders the services most prominent first, then by name. Families that
// differ only in spacing, such as "Acorn TV" and "AcornTV", are one service.
func groupServices(region string, providers []serviceProviderDTO) []model.Service {
	seen := make(map[int]bool, len(providers))
	groups := make(map[string]*serviceGroup)
	for _, p := range providers {
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		family := model.ServiceFamily(p.Name)
		if storefront(family) {
			continue
		}
		key := strings.ReplaceAll(family, " ", "")
		g, ok := groups[key]
		if !ok {
			g = &serviceGroup{family: family, rank: p.rank(region)}
			groups[key] = g
		}
		g.rank = min(g.rank, p.rank(region))
		g.members = append(g.members, p)
	}
	type named struct {
		group   *serviceGroup
		service model.Service
	}
	ordered := make([]named, 0, len(groups))
	for _, g := range groups {
		sort.SliceStable(g.members, func(i, j int) bool {
			return g.members[i].rank(region) < g.members[j].rank(region)
		})
		ordered = append(ordered, named{group: g, service: g.service()})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ri, rj := ordered[i].group.rank, ordered[j].group.rank; ri != rj {
			return ri < rj
		}
		return strings.ToLower(ordered[i].service.Name) < strings.ToLower(ordered[j].service.Name)
	})
	services := make([]model.Service, 0, len(ordered))
	for _, n := range ordered {
		services = append(services, n.service)
	}
	return services
}

// storefront reports whether a family only rents or sells titles.
func storefront(family string) bool {
	if storefronts[family] || strings.HasPrefix(family, "justwatch") {
		return true
	}
	for _, w := range strings.Fields(family) {
		if w == "store" {
			return true
		}
	}
	return false
}

// service names the group and picks its logo. A provider named for the
// service alone, such as plain "Starz", gives both. Otherwise the most
// prominent provider gives them, its name cut to the words that make up the
// family, so "Peacock Premium" names Peacock.
func (g *serviceGroup) service() model.Service {
	for _, m := range g.members {
		if normalizedEqual(m.Name, g.family) {
			return model.Service{Name: m.Name, LogoURL: imageURL("w92", m.LogoPath)}
		}
	}
	best := g.members[0]
	return model.Service{Name: leadingWords(best.Name, g.family), LogoURL: imageURL("w92", best.LogoPath)}
}

// normalizedEqual reports whether a provider name reads exactly as the family.
func normalizedEqual(name, family string) bool {
	return model.NormalizeService(name) == family
}

// leadingWords returns the shortest run of a name's first words that reads as
// the family, or the whole name when none does.
func leadingWords(name, family string) string {
	words := strings.Fields(name)
	for n := 1; n <= len(words); n++ {
		head := strings.Join(words[:n], " ")
		if normalizedEqual(head, family) {
			return head
		}
	}
	return name
}
