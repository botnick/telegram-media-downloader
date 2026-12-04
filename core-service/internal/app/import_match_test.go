package app

import (
	"testing"
)

func TestImportNormName(t *testing.T) {
	for in, want := range map[string]string{
		"Holiday Video.mp4":       "holiday video",
		"holiday_video (1).mp4":   "holiday video",
		"12345_Holiday-Video.mp4": "holiday video",
		"Holiday Video_12345_0123456789abcdef0123456789abcdef.mp4": "holiday video",
		"2024-05-01 Holiday Video.mp4":                             "holiday video",
		"12345.mp4":                                                "12345",
		"Track 01.mp3":                                             "track",
	} {
		if got := importNormName(in); got != want {
			t.Errorf("importNormName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchImport(t *testing.T) {
	media := []importMedia{
		{MessageID: 100, Name: "Holiday Video.mp4", Type: "video", Size: 5000},
		{MessageID: 101, Name: "report.pdf", Type: "document", Size: 700},
		{MessageID: 102, Name: "photo_1.jpg", Type: "photo", Size: 300},
		{MessageID: 103, Name: "photo_2.jpg", Type: "photo", Size: 300},
		{MessageID: 104, Name: "song.mp3", Type: "audio", Size: 900},
		{MessageID: 105, Name: "owned.zip", Type: "document", Size: 111, Owned: true},
		{MessageID: 106, Name: "never downloaded.mkv", Type: "video", Size: 123456},
		{MessageID: 107, Name: "a.txt", Type: "document", Size: 42},
		{MessageID: 108, Name: "b.txt", Type: "document", Size: 42},
		{MessageID: 109, Name: "photo_3.jpg", Type: "photo", Size: 777},
	}
	files := []importFile{
		{Rel: "x/holiday_video (1).mp4", Name: "holiday_video (1).mp4", Size: 5000}, // 0 normalized
		{Rel: "report.pdf", Name: "report.pdf", Size: 700},                          // 1 exact name
		{Rel: "IMG_300.jpg", Name: "IMG_300.jpg", Size: 300},                        // 2 two same-size photos → review
		{Rel: "chat_104_song.mp3", Name: "chat_104_song.mp3", Size: 900},            // 3 message ID in name
		{Rel: "owned.zip", Name: "owned.zip", Size: 111},                            // 4 already in library
		{Rel: "random.bin", Name: "random.bin", Size: 1},                            // 5 unmatched
		{Rel: "dup1/a.txt", Name: "a.txt", Size: 42},                                // 6 exact name
		{Rel: "dup2/a.txt", Name: "a.txt", Size: 42},                                // 7 same message twice → both review
		{Rel: "img.jpg", Name: "img.jpg", Size: 777},                                // 8 size only, one candidate → review
		{Rel: "song.mp3", Name: "song.mp3", Size: 901},                              // 9 wrong size → unmatched
	}
	r := matchImport(files, media)
	got := map[int]string{}
	for _, p := range r.Matched {
		got[p.File] = p.Method
		if files[p.File].Size != media[indexOfMedia(media, p.MessageID)].Size {
			t.Fatalf("matched with different size: %+v", p)
		}
	}
	want := map[int]string{0: importByNormName, 1: importByName, 3: importByMessageID}
	if len(got) != len(want) {
		t.Fatalf("matched %v, want %v", got, want)
	}
	for f, m := range want {
		if got[f] != m {
			t.Fatalf("file %d matched by %q, want %q (all %v)", f, got[f], m, got)
		}
	}
	review := map[int][]int64{}
	for _, rv := range r.Review {
		review[rv.File] = rv.Candidates
	}
	if c := review[2]; len(c) != 2 || c[0] != 102 || c[1] != 103 {
		t.Fatalf("same-size photos review %v", review)
	}
	if len(review[6]) != 1 || len(review[7]) != 1 || review[6][0] != 107 {
		t.Fatalf("two files for one message must both be reviewed: %v", review)
	}
	if c := review[8]; len(c) != 1 || c[0] != 109 {
		t.Fatalf("size-only must be reviewed: %v", review)
	}
	if len(r.Already) != 1 || r.Already[0] != 4 {
		t.Fatalf("already %v", r.Already)
	}
	if len(r.Unmatched) != 2 || r.Unmatched[0] != 5 || r.Unmatched[1] != 9 {
		t.Fatalf("unmatched %v", r.Unmatched)
	}
	// Missing: everything not owned and not confidently matched.
	missing := map[int64]bool{}
	for _, mi := range r.Missing {
		missing[media[mi].MessageID] = true
	}
	for _, id := range []int64{102, 103, 106, 107, 108, 109} {
		if !missing[id] {
			t.Fatalf("message %d should be missing: %v", id, missing)
		}
	}
	if missing[100] || missing[105] {
		t.Fatalf("matched or owned listed as missing: %v", missing)
	}
}

func indexOfMedia(media []importMedia, id int64) int {
	for i, m := range media {
		if m.MessageID == id {
			return i
		}
	}
	return -1
}
