package model

import (
	"strconv"
	"strings"
)

// FormatCount renders a whole number with thousands separators, such as
// 8,883.
func FormatCount(n int) string {
	if n < 0 {
		return "-" + groupDigits(strconv.Itoa(-n))
	}
	return groupDigits(strconv.Itoa(n))
}

// groupDigits puts a comma before every third digit from the right of a
// string of digits.
func groupDigits(digits string) string {
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
