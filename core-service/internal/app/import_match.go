package app

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Matching of an existing media collection against a chat's Telegram media
// (#129). Pure functions, so they are tested without Telegram.

// importFile is one local file found in the folder being imported.
type importFile struct {
	Rel  string `json:"rel"` // slash path relative to the import folder
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// importMedia is one message with media, read from the chat's history.
type importMedia struct {
	MessageID int64  `json:"messageId"`
	Date      int    `json:"date"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Kind      string `json:"-"`
	MediaID   string `json:"-"`
	Mime      string `json:"-"`
	Size      int64  `json:"size"`
	TopicID   int    `json:"topicId,omitempty"`
	Owned     bool   `json:"-"` // already in the library
	post      *importPost
}

// importPost is what an export says about the post of a file.
type importPost struct {
	date, width, height int
	caption             string
	durationMs          int64
	old                 bool // from before the group became a supergroup: not to be asked for
}

// Matching methods, strongest first.
const (
	importByMessageID = "message_id"
	importByName      = "name_size"
	importByNormName  = "normalized_name"
	importBySize      = "size_only"
)

type importPair struct {
	File      int    `json:"-"`
	MessageID int64  `json:"messageId"`
	Method    string `json:"method"`
}

type importReview struct {
	File       int     `json:"-"`
	Candidates []int64 `json:"candidates"`
	Method     string  `json:"method"`
}

type importResult struct {
	Matched   []importPair
	Review    []importReview
	Unmatched []int // file indexes
	Missing   []int // media indexes not found locally and not in the library
	Already   []int // file indexes whose message is already in the library
}

// At most this many same-size messages are offered for review; more than
// that is noise, not a match.
const importMaxSizeCandidates = 5

var (
	importDigits  = regexp.MustCompile(`\d+`)
	importOwnName = regexp.MustCompile(`_\d+_[0-9a-f]{32}$`)
	importCopyTag = regexp.MustCompile(`\s*\(\d+\)$`)
	importEdgeNum = regexp.MustCompile(`^(\d+[\s_\-.]+)+|([\s_\-.]+\d+)+$`)
	importSpace   = regexp.MustCompile(`[\s_\-.]+`)
)

func importExt(name string) string {
	return strings.ToLower(path.Ext(name))
}

// importNormName strips what downloaders commonly add around the original
// name: this app's `_<message>_<random>` tail, a ` (1)` copy tag, leading or
// trailing number groups (IDs, dates) and separators. Case and separators
// are ignored; the extension is compared separately.
func importNormName(name string) string {
	base := strings.TrimSuffix(name, path.Ext(name))
	base = importOwnName.ReplaceAllString(base, "")
	base = importCopyTag.ReplaceAllString(base, "")
	base = strings.ToLower(base)
	if stripped := importEdgeNum.ReplaceAllString(base, ""); strings.IndexFunc(stripped, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
		base = stripped
	}
	return strings.TrimSpace(importSpace.ReplaceAllString(base, " "))
}

func importFileKind(ext string) string {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".heif", ".bmp", ".tif", ".tiff":
		return "photo"
	case ".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v", ".3gp", ".ts", ".gif":
		return "video"
	case ".mp3", ".m4a", ".ogg", ".oga", ".opus", ".flac", ".wav", ".aac":
		return "audio"
	}
	return "document"
}

func importMediaKind(mediaType string) string {
	switch mediaType {
	case "photo", "sticker":
		return "photo"
	case "video", "gif":
		return "video"
	case "audio", "voice":
		return "audio"
	}
	return "document"
}

func matchImport(files []importFile, media []importMedia) importResult {
	bySize := map[int64][]int{}
	byID := map[int64]int{}
	for i, m := range media {
		if m.Size > 0 {
			bySize[m.Size] = append(bySize[m.Size], i)
		}
		byID[m.MessageID] = i
	}
	type verdict struct {
		media  []int
		method string
	}
	verdicts := make([]verdict, len(files))
	for fi, f := range files {
		same := bySize[f.Size]
		if f.Size <= 0 || len(same) == 0 {
			continue
		}
		// 1. A number in the file name that is a message of this chat with
		// exactly this size.
		var byNumber []int
		seen := map[int]bool{}
		for _, token := range importDigits.FindAllString(strings.TrimSuffix(f.Name, path.Ext(f.Name)), -1) {
			if len(token) > 10 {
				continue
			}
			id, err := strconv.ParseInt(token, 10, 64)
			if err != nil {
				continue
			}
			if mi, ok := byID[id]; ok && media[mi].Size == f.Size && !seen[mi] {
				seen[mi] = true
				byNumber = append(byNumber, mi)
			}
		}
		if len(byNumber) > 0 {
			verdicts[fi] = verdict{byNumber, importByMessageID}
			continue
		}
		// 2. The original file name and the exact size.
		ext := importExt(f.Name)
		var byName, byNorm []int
		norm := importNormName(f.Name)
		for _, mi := range same {
			m := media[mi]
			if strings.EqualFold(m.Name, f.Name) {
				byName = append(byName, mi)
			}
			if norm != "" && importExt(m.Name) == ext && importNormName(m.Name) == norm {
				byNorm = append(byNorm, mi)
			}
		}
		switch {
		case len(byName) > 0:
			verdicts[fi] = verdict{byName, importByName}
		case len(byNorm) > 0:
			// 3. The name without what other downloaders add, same size.
			verdicts[fi] = verdict{byNorm, importByNormName}
		default:
			// 4. Only the size, among media of the same kind (a photo for a
			// .jpg, a video for an .mp4): always reviewed by a person.
			var bySize []int
			kind := importFileKind(ext)
			for _, mi := range same {
				if importMediaKind(media[mi].Type) == kind {
					bySize = append(bySize, mi)
				}
			}
			if len(bySize) > 0 && len(bySize) <= importMaxSizeCandidates {
				verdicts[fi] = verdict{bySize, importBySize}
			}
		}
	}
	// A message claimed by two confident files is not confident for either.
	claims := map[int]int{}
	for _, v := range verdicts {
		if len(v.media) == 1 && v.method != importBySize {
			claims[v.media[0]]++
		}
	}
	var out importResult
	matched := map[int]bool{}
	for fi, v := range verdicts {
		switch {
		case len(v.media) == 0:
			out.Unmatched = append(out.Unmatched, fi)
		case len(v.media) == 1 && media[v.media[0]].Owned && v.method != importBySize:
			out.Already = append(out.Already, fi)
		case len(v.media) == 1 && v.method != importBySize && claims[v.media[0]] == 1:
			out.Matched = append(out.Matched, importPair{File: fi, MessageID: media[v.media[0]].MessageID, Method: v.method})
			matched[v.media[0]] = true
		default:
			r := importReview{File: fi, Method: v.method}
			for _, mi := range v.media {
				if !media[mi].Owned {
					r.Candidates = append(r.Candidates, media[mi].MessageID)
				}
			}
			if len(r.Candidates) == 0 {
				out.Already = append(out.Already, fi)
				continue
			}
			sort.Slice(r.Candidates, func(i, j int) bool { return r.Candidates[i] < r.Candidates[j] })
			out.Review = append(out.Review, r)
		}
	}
	for mi, m := range media {
		if !m.Owned && !matched[mi] {
			out.Missing = append(out.Missing, mi)
		}
	}
	return out
}

// importDropOwned moves files that are already in the library under the
// same name and size (a previous import of this folder) to Already, so a
// second scan does not offer them for review again.
func importDropOwned(r *importResult, files []importFile, owned map[string]bool) {
	if len(owned) == 0 {
		return
	}
	key := func(f importFile) string { return strings.ToLower(f.Name) + "|" + strconv.FormatInt(f.Size, 10) }
	review := r.Review[:0]
	for _, rv := range r.Review {
		if owned[key(files[rv.File])] {
			r.Already = append(r.Already, rv.File)
			continue
		}
		review = append(review, rv)
	}
	r.Review = review
	unmatched := r.Unmatched[:0]
	for _, fi := range r.Unmatched {
		if owned[key(files[fi])] {
			r.Already = append(r.Already, fi)
			continue
		}
		unmatched = append(unmatched, fi)
	}
	r.Unmatched = unmatched
	sort.Ints(r.Already)
}
