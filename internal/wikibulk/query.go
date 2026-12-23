package wikibulk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
)

// queryAnswer is one part of an action API answer.
type queryAnswer struct {
	// Error names what the API refused, with an empty code when it did not.
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
	// Continue holds the parameters that ask for the next part.
	Continue map[string]string `json:"continue"`
	// Query is the answer itself.
	Query json.RawMessage `json:"query"`
}

// Query sends an action API query and passes the "query" member of every part
// of the answer to add, asking on until there is no more.
func (s *Source) Query(ctx context.Context, params url.Values, add func(part json.RawMessage) error) error {
	base := url.Values{}
	maps.Copy(base, params)
	base.Set("action", "query")
	base.Set("format", "json")
	base.Set("formatversion", "2")
	base.Set("maxlag", "5")
	form := base
	for {
		var answer queryAnswer
		err := s.Post(ctx, s.Wikipedia, "application/json", form, func(r io.Reader) error {
			answer = queryAnswer{}
			if err := json.NewDecoder(r).Decode(&answer); err != nil {
				return fmt.Errorf("decode answer: %w", err)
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
			return err
		}
		if len(answer.Query) > 0 {
			if err := add(answer.Query); err != nil {
				return err
			}
		}
		if len(answer.Continue) == 0 {
			return nil
		}
		form = maps.Clone(base)
		for k, v := range answer.Continue {
			form.Set(k, v)
		}
		if err := s.Sleep(ctx, Gap); err != nil {
			return err
		}
	}
}
