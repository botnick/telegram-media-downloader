package ocr

import "strings"

// Fold is text as it is compared: small letters without spaces and without
// the Thai signs above and below the letters. The readers miss those or take
// them for one another, and that must not hide a word: of 3107 words in Thai
// pictures a search finds 78 in 100 this way, 73 as they are written. Arabic
// letters and digits that differ between countries, or are taken for one
// another, become one as well, and so do the two Russian e.
func Fold(text string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c == 'ำ':
			return 'า'
		case c == ' ', c == 'ั', c >= 'ิ' && c <= 'ฺ', c >= '็' && c <= '๎':
			return -1
		case c >= 0x064b && c <= 0x0652, c == 0x0640, c == 0x200c: // vowel signs, a stroke, nothing
			return -1
		case c == 'ي', c == 'ى':
			return 'ی'
		case c == 'ك':
			return 'ک'
		case c == 'ة', c == 'ۀ':
			return 'ه'
		case c == 'أ', c == 'إ', c == 'آ':
			return 'ا'
		case c >= '٠' && c <= '٩':
			return c - '٠' + '0'
		case c >= '۰' && c <= '۹':
			return c - '۰' + '0'
		case c == 'ё':
			return 'е'
		}
		return c
	}, strings.ToLower(spelling.Replace(text)))
}
