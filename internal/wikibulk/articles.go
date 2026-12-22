package wikibulk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// Gap is the pause between Wikipedia requests.
	Gap = time.Second
	// maxRedirects is how many redirects lead from a title to its article.
	maxRedirects = 3
)

// articlesAnswer is the action API's answer to a request for wikitext.
type articlesAnswer struct {
	// Error names what the API refused, with an empty code when it did not.
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
	// Continue holds the parameters that ask for the rest.
	Continue map[string]string `json:"continue"`
	// Query is the answer itself.
	Query struct {
		Normalized []renamed `json:"normalized"`
		Redirects  []renamed `json:"redirects"`
		Pages      []struct {
			Title     string `json:"title"`
			Revisions []struct {
				Slots struct {
					Main struct {
						Content string `json:"content"`
					} `json:"main"`
				} `json:"slots"`
			} `json:"revisions"`
		} `json:"pages"`
	} `json:"query"`
}

// renamed is a title the API answered under another name.
type renamed struct {
	// From is the title asked for.
	From string `json:"from"`
	// To is the title it leads to.
	To string `json:"to"`
}

// Articles returns the wikitext of every title in names, following redirects
// back to the title asked for. A title with no article maps to "".
func (s *Source) Articles(ctx context.Context, names []string) (map[string]string, error) {
	form := url.Values{
		"action": {"query"}, "prop": {"revisions"}, "rvprop": {"content"}, "rvslots": {"main"},
		"titles": {strings.Join(names, "|")}, "redirects": {"1"}, "format": {"json"},
		"formatversion": {"2"}, "maxlag": {"5"},
	}
	texts, to := map[string]string{}, map[string]string{}
	for {
		var answer articlesAnswer
		err := s.Post(ctx, s.Wikipedia, "application/json", form, func(r io.Reader) error {
			answer = articlesAnswer{}
			if err := json.NewDecoder(r).Decode(&answer); err != nil {
				return fmt.Errorf("decode articles: %w", err)
			}
			switch answer.Error.Code {
			case "":
				return nil
			case "maxlag", "ratelimited", "readonly":
				return fmt.Errorf("api error %s", answer.Error.Code)
			default:
				return fmt.Errorf("%w: api error %s", ErrStopped, answer.Error.Code)
			}
		})
		if err != nil {
			return nil, err
		}
		for _, m := range slices.Concat(answer.Query.Normalized, answer.Query.Redirects) {
			to[m.From] = m.To
		}
		for _, p := range answer.Query.Pages {
			if len(p.Revisions) > 0 {
				texts[p.Title] = p.Revisions[0].Slots.Main.Content
			}
		}
		if len(answer.Continue) == 0 {
			break
		}
		for k, v := range answer.Continue {
			form.Set(k, v)
		}
		if err := s.Sleep(ctx, Gap); err != nil {
			return nil, err
		}
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		final := name
		for range maxRedirects {
			if next, ok := to[final]; ok {
				final = next
			}
		}
		out[name] = texts[final]
	}
	return out, nil
}
