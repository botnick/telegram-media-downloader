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

func TestRouteCaptionPlainTextKeepsSpaces(t *testing.T) {
	settings := map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": " - ", "regexReplacement": " | ", "regexLiteral": true}
	got, _, err := routeCaption(settings, forwardJob{text: "Show - Part-1 - HD"})
	if err != nil || got != "Show | Part-1 | HD" {
		t.Fatalf("caption = %q (err %v)", got, err)
	}
}

func TestInheritedRouteUsesTheChatPlainTextSetting(t *testing.T) {
	group := map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": "[HD]", "regexReplacement": "[4K]", "regexLiteral": true}
	route := map[string]any{"destinationGroupId": "me", "captionMode": "inherit"}
	got, _, err := routeCaption(inheritCaptionSettings(route, group), forwardJob{text: "Episode [HD]"})
	if err != nil || got != "Episode [4K]" {
		t.Fatalf("caption = %q (err %v)", got, err)
	}
}

func TestRouteCaptionPlainTextOfOnlySpaces(t *testing.T) {
	settings := map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": "  ", "regexReplacement": " ", "regexLiteral": true}
	if got, _, err := routeCaption(settings, forwardJob{text: "a  b"}); err != nil || got != "a b" {
		t.Fatalf("caption = %q (err %v)", got, err)
	}
	settings["regexLiteral"] = false
	if got, _, err := routeCaption(settings, forwardJob{text: "a  b"}); err != nil || got != "a  b" {
		t.Fatalf("a blank regular expression is skipped: %q (err %v)", got, err)
	}
}

// The dashboard sends routes as "inherit". Saving them, and saving again,
// must keep them following the chat's caption settings.
func TestSavedRoutesKeepTheChatCaption(t *testing.T) {
	chat := map[string]any{"enabled": true, "captionMode": "custom", "captionBase": "custom", "caption": "X {{source_caption}}",
		"regexPattern": "[HD]", "regexReplacement": "[4K]", "regexLiteral": true,
		"routes": []any{map[string]any{"destinationGroupId": "me", "captionMode": "inherit", "captionModeOverride": false}}}
	saved, err := normalizedAutoForward(nil, chat)
	if err != nil {
		t.Fatal(err)
	}
	for round := 1; round <= 3; round++ {
		route := saved["routes"].([]any)[0].(map[string]any)
		if route["captionMode"] != "inherit" || route["captionModeOverride"] != false {
			t.Fatalf("save %d: route = %v", round, route)
		}
		got, _, err := routeCaption(inheritCaptionSettings(route, saved), forwardJob{text: "Ep [HD]"})
		if err != nil || got != "X Ep [4K]" {
			t.Fatalf("save %d: caption = %q (err %v)", round, got, err)
		}
		// The dashboard sends back what it was given.
		resend := map[string]any{"routes": []any{map[string]any{"destinationGroupId": "me", "captionMode": route["captionMode"], "captionModeOverride": route["captionModeOverride"]}}}
		if saved, err = normalizedAutoForward(saved, resend); err != nil {
			t.Fatal(err)
		}
	}
}

// Versions before 3.24.0 saved dashboard routes with a fixed caption mode.
func TestRoutesSavedByOlderVersionsFollowTheChatAgain(t *testing.T) {
	chat := map[string]any{"enabled": true, "captionMode": "custom", "captionBase": "custom", "caption": "X {{source_caption}}"}
	cases := []struct {
		name   string
		route  map[string]any
		follow bool
	}{
		{"marked as not overriding", map[string]any{"captionMode": "custom", "captionModeOverride": false}, true},
		{"custom with no text of its own", map[string]any{"captionMode": "custom", "captionBase": "source", "captionModeOverride": true}, true},
		{"the chat's mode with no text of its own", map[string]any{"captionMode": "custom", "captionModeOverride": true}, true},
		{"its own caption text", map[string]any{"captionMode": "custom", "captionBase": "custom", "caption": "own", "captionModeOverride": true}, false},
		{"its own find text", map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": "a", "captionModeOverride": true}, false},
		{"another mode", map[string]any{"captionMode": "none", "captionModeOverride": true}, false},
	}
	for _, tc := range cases {
		route := map[string]any{"destinationGroupId": "me"}
		for k, v := range tc.route {
			route[k] = v
		}
		got, _, err := routeCaption(inheritCaptionSettings(route, chat), forwardJob{text: "Ep"})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if follows := got == "X Ep"; follows != tc.follow {
			t.Errorf("%s: caption = %q, want following the chat = %v", tc.name, got, tc.follow)
		}
		saved, err := normalizedAutoForward(chat, map[string]any{"routes": []any{route}})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		stored := saved["routes"].([]any)[0].(map[string]any)
		if (stored["captionMode"] == "inherit") != tc.follow {
			t.Errorf("%s: saved route = %v", tc.name, stored)
		}
	}
	// Same mode as the chat, no text of its own: follows the chat from now on.
	none := map[string]any{"enabled": true, "captionMode": "none"}
	saved, err := normalizedAutoForward(none, map[string]any{"routes": []any{map[string]any{"destinationGroupId": "me", "captionMode": "none", "captionModeOverride": true}}})
	if err != nil {
		t.Fatal(err)
	}
	if route := saved["routes"].([]any)[0].(map[string]any); route["captionMode"] != "inherit" {
		t.Fatalf("route = %v", route)
	}
}

func TestInheritedRouteDropsItsOwnLeftoverCaptionKeys(t *testing.T) {
	chat := map[string]any{"captionMode": "custom", "captionBase": "source", "regexPattern": "[HD]", "regexReplacement": "[4K]"}
	route := map[string]any{"destinationGroupId": "me", "captionMode": "inherit", "regexLiteral": true}
	got, _, err := routeCaption(inheritCaptionSettings(route, chat), forwardJob{text: "Ep H"})
	if err != nil || got != "Ep [4K]" {
		t.Fatalf("caption = %q (err %v)", got, err)
	}
}

func TestRouteRepairWhenTheChatHasAnotherMode(t *testing.T) {
	chat := map[string]any{"captionMode": "none"}
	for name, route := range map[string]map[string]any{
		"marked as not overriding":       {"destinationGroupId": "me", "captionMode": "source", "captionModeOverride": false},
		"custom with no text of its own": {"destinationGroupId": "me", "captionMode": "custom", "captionBase": "source", "captionModeOverride": true},
	} {
		if got, _, err := routeCaption(inheritCaptionSettings(route, chat), forwardJob{text: "Ep"}); err != nil || got != "" {
			t.Errorf("%s: caption = %q (err %v), want the chat's (none)", name, got, err)
		}
	}
}
