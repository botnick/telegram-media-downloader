package app

import "testing"

func TestRouteCaptionReplacesOnlyTheChosenText(t *testing.T) {
	job := forwardJob{text: "Episode 5 [HD] by Studio (1080p) $5"}
	custom := func(find, replacement string, literal bool) map[string]any {
		return map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": find, "regexReplacement": replacement, "regexLiteral": literal}
	}
	cases := []struct {
		name     string
		settings map[string]any
		want     string
	}{
		{"plain text keeps everything else", custom("[HD]", "[4K]", true), "Episode 5 [4K] by Studio (1080p) $5"},
		{"the same text as a regular expression is a character class", custom("[HD]", "[4K]", false), "Episode 5 [[4K][4K]] by Studio (1080p) $5"},
		{"brackets and parentheses are not pattern syntax", custom("(1080p)", "(2160p)", true), "Episode 5 [HD] by Studio (2160p) $5"},
		{"dollar signs in the replacement stay as typed", custom("Studio", "US$1 Studio", true), "Episode 5 [HD] by US$1 Studio (1080p) $5"},
		{"a regular expression still works", custom(`\d+p`, "2160p", false), "Episode 5 [HD] by Studio (2160p) $5"},
		{"text that is not in the caption changes nothing", custom("missing", "x", true), job.text},
		{"empty find text changes nothing", custom("", "x", true), job.text},
		{"regex caption mode with plain text", map[string]any{"captionMode": "regex", "regexPattern": "Episode", "regexReplacement": "Ep", "regexLiteral": true}, "Ep 5 [HD] by Studio (1080p) $5"},
	}
	for _, tc := range cases {
		got, _, err := routeCaption(tc.settings, job)
		if err != nil || got != tc.want {
			t.Errorf("%s: caption = %q (err %v), want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestReplaceCaptionTextReplacesEveryOccurrence(t *testing.T) {
	got, err := replaceCaptionText("a.b a.b axb", "a.b", "X", true)
	if err != nil || got != "X X axb" {
		t.Fatalf("plain text: %q %v", got, err)
	}
	got, err = replaceCaptionText("a.b a.b axb", "a.b", "X", false)
	if err != nil || got != "X X X" {
		t.Fatalf("regular expression: %q %v", got, err)
	}
	if _, err = replaceCaptionText("text", "[unclosed", "x", false); err == nil {
		t.Fatal("an invalid regular expression was accepted")
	}
	if got, err = replaceCaptionText("text", "[unclosed", "x", true); err != nil || got != "text" {
		t.Fatalf("plain text with pattern characters: %q %v", got, err)
	}
}

func TestValidateCaptionFindAcceptsPlainTextThatIsNotARegularExpression(t *testing.T) {
	invalid := map[string]any{"regexPattern": "[unclosed"}
	if err := validateCaptionFind(invalid, "custom"); err == nil {
		t.Fatal("an invalid regular expression was accepted")
	}
	invalid["regexLiteral"] = true
	if err := validateCaptionFind(invalid, "custom"); err != nil {
		t.Fatalf("plain text was rejected: %v", err)
	}
	if err := validateCaptionFind(map[string]any{"regexLiteral": "yes"}, "custom"); err == nil {
		t.Fatal("a non-boolean regexLiteral was accepted")
	}
	if err := validateCaptionFind(map[string]any{"regexPattern": "[unclosed"}, "source"); err != nil {
		t.Fatalf("the pattern is not used in source mode: %v", err)
	}
}
