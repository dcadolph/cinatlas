package tmdb

import "sort"

// trailerLanguages asks TMDB for English videos and for videos tagged with no
// language, which is how many studios upload their trailers.
const trailerLanguages = "en,null"

// videosDTO holds the videos TMDB lists for a title.
type videosDTO struct {
	Results []videoDTO `json:"results"`
}

// videoDTO is one video TMDB lists for a title.
type videoDTO struct {
	Key       string `json:"key"`
	Site      string `json:"site"`
	Type      string `json:"type"`
	Official  bool   `json:"official"`
	Published string `json:"published_at"`
}

// rank orders a video as a trailer: an official trailer first, then any
// trailer, then a teaser. Anything else, or anything not on YouTube, ranks -1
// and is never picked.
func (v videoDTO) rank() int {
	if v.Site != "YouTube" || v.Key == "" {
		return -1
	}
	switch {
	case v.Type == "Trailer" && v.Official:
		return 0
	case v.Type == "Trailer":
		return 1
	case v.Type == "Teaser":
		return 2
	default:
		return -1
	}
}

// trailer returns the YouTube id of the best trailer, or empty when there is
// none. Among equal ranks the earliest published wins, since a studio's first
// trailer is the main one and later uploads are cuts and spots. A video with
// no publish date sorts after every dated one.
func (v videosDTO) trailer() string {
	picks := make([]videoDTO, 0, len(v.Results))
	for _, video := range v.Results {
		if video.rank() >= 0 {
			picks = append(picks, video)
		}
	}
	if len(picks) == 0 {
		return ""
	}
	sort.SliceStable(picks, func(i, j int) bool {
		if picks[i].rank() != picks[j].rank() {
			return picks[i].rank() < picks[j].rank()
		}
		a, b := picks[i].Published, picks[j].Published
		if a == "" || b == "" {
			return b == "" && a != ""
		}
		return a < b
	})
	return picks[0].Key
}
