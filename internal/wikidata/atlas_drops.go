package wikidata

import (
	"context"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// pairKey names one title item and one filming spot item.
func pairKey(film, spot string) string {
	return film + "|" + spot
}

// decideDrops returns the reason each left-out pair of title item and spot
// item is left out, keyed by pairKey. Every place of an animated title is
// left out. A place that is the title's story setting, or contains it, is
// left out unless the title's article says it was shot there. A doubtful
// place whose article could not be read stays in, since nothing was learned
// about it.
func (a *Atlas) decideDrops(ctx context.Context, p *atlasPulls) map[string]string {
	log := logutil.FromContext(ctx)
	animated := map[string]bool{}
	for _, row := range p.animated.Results.Bindings {
		animated[itemID(row["film"].Value)] = true
	}
	settings := map[string][]string{}
	for _, row := range p.settings.Results.Bindings {
		film := itemID(row["film"].Value)
		settings[film] = append(settings[film], itemID(row["set"].Value))
	}
	within := map[string][]string{}
	for _, row := range p.settingAncestry.Results.Bindings {
		set := itemID(row["set"].Value)
		within[set] = append(within[set], itemID(row["anc"].Value))
	}
	articles := map[string]string{}
	for _, row := range p.articles.Results.Bindings {
		articles[itemID(row["film"].Value)] = pageTitle(row["article"].Value)
	}
	spotArticles := map[string]string{}
	for _, row := range p.spotArticles.Results.Bindings {
		spotArticles[itemID(row["spot"].Value)] = pageTitle(row["article"].Value)
	}
	spotLabels := labelsOf(p.spotLabels, "spot", "spotLabel")

	drops := map[string]string{}
	var claims []SetClaim
	var claimed []string
	asked := map[string]bool{}
	doubtful := 0
	for _, row := range p.films.Results.Bindings {
		film, spot := itemID(row["film"].Value), itemID(row["spot"].Value)
		key := pairKey(film, spot)
		if _, done := drops[key]; done || asked[key] {
			continue
		}
		if animated[film] {
			drops[key] = DropAnimated
			continue
		}
		if !setOnly(spot, settings[film], within) {
			continue
		}
		doubtful++
		article := articles[film]
		if article == "" {
			drops[key] = DropSet
			continue
		}
		claims = append(claims, SetClaim{
			Article: article, Place: spotArticles[spot], Label: readableLabel(spotLabels[spot]),
		})
		claimed = append(claimed, key)
		asked[key] = true
	}

	unknown := 0
	if a.backer == nil {
		unknown = len(claims)
	} else if len(claims) > 0 {
		verdicts, err := a.backer.Backed(ctx, claims)
		if err != nil {
			log.Warn("atlas article check incomplete", "err", err)
		}
		for i, key := range claimed {
			switch {
			case i >= len(verdicts) || !verdicts[i].Known:
				unknown++
			case !verdicts[i].Backed:
				drops[key] = DropSet
			}
		}
	}
	log.Info("atlas places checked", "doubtful", doubtful, "articles_read", len(claims),
		"unread", unknown, "dropped", len(drops))
	return drops
}

// pageTitle returns the article title a Wikipedia link names, with spaces
// as the article's own links write it.
func pageTitle(link string) string {
	return strings.ReplaceAll(articleTitle(link), "_", " ")
}

// setOnly reports whether a filming spot is one of the story settings or
// contains one.
func setOnly(spot string, settings []string, within map[string][]string) bool {
	for _, set := range settings {
		if set == spot || slices.Contains(within[set], spot) {
			return true
		}
	}
	return false
}
