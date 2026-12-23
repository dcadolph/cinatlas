// Package fold reduces names to a plain form, so a typed or written name
// matches its spelling with accents or an okina.
package fold

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// letters spells in plain letters those that do not split into a letter and an
// accent, and drops the okina and apostrophes, so "Kauai" matches "Kauaʻi".
var letters = strings.NewReplacer(
	"ł", "l", "ø", "o", "đ", "d", "ð", "d", "þ", "th", "ß", "ss", "æ", "ae", "œ", "oe", "ı", "i",
	"\u02bb", "", "\u02bc", "", "'", "", "\u2018", "", "\u2019", "",
)

// accents holds the marks that stand on Latin, Greek, and Cyrillic letters.
var accents = &unicode.RangeTable{R16: []unicode.Range16{{Lo: 0x0300, Hi: 0x036f, Stride: 1}}}

// maxSlug caps a slug's length, cut at a word.
const maxSlug = 80

// Slug reduces a name to the form an address uses: the words of Name joined
// by hyphens, with letters outside ASCII left out. It is empty for a name
// with none inside.
func Slug(s string) string {
	return slugOf(Name(s))
}

// slugOf joins the plain words of a folded name by hyphens.
func slugOf(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r > unicode.MaxASCII })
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
	return words(letters.Replace(plain(strings.ToLower(s))))
}

// plain splits every letter from its accents and drops them.
func plain(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) {
		return s
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if !unicode.Is(accents, r) {
			b.WriteRune(r)
		}
	}
	return norm.NFC.String(b.String())
}

// words joins the runs of letters and digits in s by single spaces.
func words(folded string) string {
	return strings.Join(strings.FieldsFunc(folded, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}
