package speech

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"strings"
	"sync"
	"unicode"
)

// Thai has no spaces between words. To end a line between two of them it
// takes a list of words: PyThaiNLP's words_th.txt (CC0), only the entries in
// Thai letters of up to longestWord.
//
//go:embed words_th.txt.gz
var thaiWordList []byte

const longestWord = 20

var thaiWords = sync.OnceValue(func() map[string]bool {
	words := map[string]bool{}
	list, err := gzip.NewReader(bytes.NewReader(thaiWordList))
	if err != nil {
		return words
	}
	text, _ := io.ReadAll(list) // #nosec G110 -- our own file
	for word := range strings.Lines(string(text)) {
		words[strings.TrimSuffix(word, "\n")] = true
	}
	return words
})

func thai(c rune) bool { return c >= 'ก' && c <= '๛' }

// betweenWords tells for each letter whether a word starts there: the
// reading with the fewest letters left over, and then the fewest words.
func betweenWords(text []rune) []bool {
	const leftOver = 100
	words, starts := thaiWords(), make([]bool, len(text)+1)
	cost, from := make([]int, len(text)+1), make([]int, len(text)+1)
	for end := 1; end <= len(text); end++ {
		cost[end], from[end] = cost[end-1]+leftOver, end-1
		if !thai(text[end-1]) {
			cost[end] = cost[end-1] + 1
			continue
		}
		for start := end - 2; start >= max(0, end-longestWord) && thai(text[start]); start-- {
			if c := cost[start] + 1; c < cost[end] && words[string(text[start:end])] {
				cost[end], from[end] = c, start
			}
		}
	}
	for end := len(text); end > 0; end = from[end] {
		known := end-from[end] > 1 || !thai(text[from[end]])
		if known {
			starts[from[end]], starts[end] = true, true
		}
	}
	// Inside a word of Latin letters nothing starts.
	for i := 1; i < len(text); i++ {
		if !thai(text[i]) && !thai(text[i-1]) && text[i] != ' ' && text[i-1] != ' ' {
			starts[i] = false
		}
	}
	return starts
}

// spaced puts a space where Thai and Latin letters meet.
func spaced(text string) string {
	var out strings.Builder
	before := ' '
	for _, c := range text {
		if before != ' ' && c != ' ' && thai(before) != thai(c) && (unicode.IsLetter(c) || unicode.IsLetter(before)) {
			out.WriteByte(' ')
		}
		out.WriteRune(c)
		before = c
	}
	return out.String()
}
