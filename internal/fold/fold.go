// Package fold reduces names to a plain form, so a typed or written name
// matches its spelling with accents or an okina.
package fold

import (
	"strings"
	"unicode"
)

// folder strips the accents a written name commonly drops, so "Penelope"
// matches "Penélope", and the okina and apostrophes, so "Kauai" matches
// "Kauaʻi".
var folder = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "ý", "y", "ÿ", "y", "ł", "l", "ß", "ss",
	"\u02bb", "", "\u02bc", "", "'", "", "\u2018", "", "\u2019", "",
)

// maxSlug caps a slug's length, cut at a word.
const maxSlug = 80

// Slug reduces a name to the form an address uses: the words of Name joined
// by hyphens, with letters outside ASCII left out. It is empty for a name
// with none inside.
func Slug(s string) string {
	words := strings.FieldsFunc(Name(s), func(r rune) bool { return r == ' ' || r > unicode.MaxASCII })
	slug := ""
	for _, w := range words {
		if slug != "" && len(slug)+1+len(w) > maxSlug {
			break
		}
		slug += "-" + w
	}
	return strings.TrimPrefix(slug, "-")
}

// Name reduces a name to lowercase, accent-free words separated by single
// spaces, with other punctuation and hyphens read as spaces.
func Name(s string) string {
	folded := folder.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(folded, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}
