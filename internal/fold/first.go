package fold

import "strings"

// firstLetters is the short list of accents the first addresses dropped. A
// letter outside it was cut out, so Gdańsk was at "gda-sk".
var firstLetters = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "ý", "y", "ÿ", "y", "ł", "l", "ß", "ss",
	"\u02bb", "", "\u02bc", "", "'", "", "\u2018", "", "\u2019", "",
)

// FirstSlug returns the address a name had before every accent was split from
// its letter, so that address can still lead to the page.
func FirstSlug(s string) string {
	return slugOf(words(firstLetters.Replace(strings.ToLower(s))))
}
