package webassets

import (
	"encoding/json"
	"regexp"
	"slices"
	"testing"
)

func TestSimplifiedChineseLocale(t *testing.T) {
	load := func(name string) map[string]string {
		t.Helper()
		data, err := FS.ReadFile("public/locales/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var dict map[string]string
		if err := json.Unmarshal(data, &dict); err != nil {
			t.Fatal(err)
		}
		return dict
	}
	en, zh := load("en"), load("zh-CN")
	placeholders := regexp.MustCompile(`\{\w+\}`)
	for key, text := range en {
		translated, ok := zh[key]
		if !ok {
			t.Errorf("missing translation: %s", key)
			continue
		}
		if translated == "" && text != "" {
			t.Errorf("empty translation: %s", key)
		}
		want, got := placeholders.FindAllString(text, -1), placeholders.FindAllString(translated, -1)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(want, got) {
			t.Errorf("placeholder mismatch: %s", key)
		}
	}
	for key := range zh {
		if _, ok := en[key]; !ok {
			t.Errorf("unknown translation: %s", key)
		}
	}
}
