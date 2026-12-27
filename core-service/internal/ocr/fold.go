package ocr

import "strings"

// Fold is text as it is compared: small letters without spaces and without
// the Thai signs above and below the letters. The readers miss those or take
// them for one another, and that must not hide a word: of 3107 words in Thai
// pictures a search finds 78 in 100 this way, 73 as they are written.
func Fold(text string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c == 'ำ':
			return 'า'
		case c == ' ', c == 'ั', c >= 'ิ' && c <= 'ฺ', c >= '็' && c <= '๎':
			return -1
		}
		return c
	}, strings.ToLower(spelling.Replace(text)))
}
