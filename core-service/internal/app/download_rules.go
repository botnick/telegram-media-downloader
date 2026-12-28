package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"mime"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

// Download rules of one chat (groups[].rules). They narrow what the media
// type switches let through, for live messages, backfills and forwarding:
//
//	words          the message or file name has at least one of these
//	notWords       … and none of these
//	extensions     file types, with extensionMode "only" (default) or "skip"
//	minSize/maxSize          bytes
//	minSeconds/maxSeconds    length of videos and sound
//	minReactions             reactions, once a post is old enough to have them
//
// An entry written as /pattern/ is a regular expression. A fact Telegram
// does not give (a photo has no length) never rejects a file.
const (
	maxRuleWords    = 100
	maxRuleWordLen  = 200
	maxRuleTypes    = 50
	albumCacheLimit = 2000
	albumRetryAfter = time.Minute
	albumFetchLimit = 15 * time.Second
)

// Why a message is not downloaded; the rule test shows them.
const (
	rejectOff       = "off"
	rejectComments  = "comments"
	rejectType      = "type"
	rejectSizeLimit = "size_limit"
	rejectSender    = "sender"
	rejectTopic     = "topic"
	rejectWords     = "words"
	rejectNotWords  = "not_words"
	rejectExtension = "extension"
	rejectSize      = "size"
	rejectLength    = "length"
	rejectReactions = "reactions"
	rejectPeer      = "peer" // another server has it
)

var ruleExtension = regexp.MustCompile(`^[\p{L}\p{N}_+-]{1,16}$`)

// normalizedRules checks and tidies a rules object. No rules at all is nil.
func normalizedRules(value any) (map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	in, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("rules must be an object")
	}
	out := map[string]any{}
	for _, key := range []string{"words", "notWords"} {
		list, err := ruleList(in[key], key, maxRuleWords)
		if err != nil {
			return nil, err
		}
		for _, word := range list {
			if len([]rune(word)) > maxRuleWordLen {
				return nil, fmt.Errorf("rules.%s: an entry is longer than %d characters", key, maxRuleWordLen)
			}
			if _, err := newRulePattern(word); err != nil {
				return nil, fmt.Errorf("rules.%s: %s is not a valid pattern", key, word)
			}
		}
		if len(list) > 0 {
			out[key] = ruleValues(list)
		}
	}
	types, err := ruleList(in["extensions"], "extensions", maxRuleTypes)
	if err != nil {
		return nil, err
	}
	clean := make([]string, 0, len(types))
	for _, raw := range types {
		ext := strings.ToLower(raw[strings.LastIndex(raw, ".")+1:])
		if !ruleExtension.MatchString(ext) {
			return nil, fmt.Errorf("rules.extensions: %q is not a file type", raw)
		}
		if !slices.Contains(clean, ext) {
			clean = append(clean, ext)
		}
	}
	if mode := in["extensionMode"]; mode != nil && mode != "" && mode != "only" && mode != "skip" {
		return nil, errors.New("rules.extensionMode must be only or skip")
	}
	if len(clean) > 0 {
		out["extensions"] = ruleValues(clean)
		if in["extensionMode"] == "skip" {
			out["extensionMode"] = "skip"
		}
	}
	for _, pair := range [][2]string{{"minSize", "maxSize"}, {"minSeconds", "maxSeconds"}} {
		var limits [2]float64
		for n, key := range pair {
			if in[key] == nil {
				continue
			}
			v, ok := in[key].(float64)
			if !ok || math.IsNaN(v) || v < 0 || v > 1<<50 {
				return nil, fmt.Errorf("rules.%s must be a number of 0 or more", key)
			}
			if v = math.Round(v); v > 0 {
				limits[n], out[key] = v, v
			}
		}
		if limits[1] > 0 && limits[0] > limits[1] {
			return nil, fmt.Errorf("rules.%s is above rules.%s", pair[0], pair[1])
		}
	}
	if value := in["minReactions"]; value != nil {
		v, ok := value.(float64)
		if !ok || math.IsNaN(v) || v < 0 || v > 1e9 {
			return nil, errors.New("rules.minReactions must be a number of 0 or more")
		}
		if v = math.Ceil(v); v > 0 {
			out["minReactions"] = v
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func ruleList(value any, key string, limit int) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	raw, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("rules.%s must be a list", key)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		text, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("rules.%s must be a list of texts", key)
		}
		if text = strings.TrimSpace(text); text != "" && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if len(out) > limit {
		return nil, fmt.Errorf("rules.%s has more than %d entries", key, limit)
	}
	return out, nil
}

func ruleValues(list []string) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

type rulePattern struct {
	text string
	re   *regexp.Regexp
}

func newRulePattern(word string) (rulePattern, error) {
	if len(word) > 2 && word[0] == '/' && word[len(word)-1] == '/' {
		re, err := regexp.Compile("(?is)" + word[1:len(word)-1])
		return rulePattern{re: re}, err
	}
	return rulePattern{text: foldRuleText(word)}, nil
}

// foldRuleText ignores case and the two ways to write Thai sara am.
func foldRuleText(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ํา", "ำ")
}

func anyRuleMatch(list []any, text string) bool {
	folded := foldRuleText(text)
	for _, raw := range list {
		word, _ := raw.(string)
		p, err := newRulePattern(word)
		if err != nil || word == "" {
			continue
		}
		if p.re != nil && p.re.MatchString(text) || p.re == nil && strings.Contains(folded, p.text) {
			return true
		}
	}
	return false
}

// Types whose usual extension the system's MIME table may not know.
var mimeExtensions = map[string][]string{
	"video/mp4": {"mp4"}, "video/quicktime": {"mov"}, "video/x-matroska": {"mkv"}, "video/webm": {"webm"}, "video/x-msvideo": {"avi"},
	"audio/mpeg": {"mp3"}, "audio/mp4": {"m4a"}, "audio/x-m4a": {"m4a"}, "audio/ogg": {"ogg", "oga", "opus"}, "audio/flac": {"flac"}, "audio/x-flac": {"flac"}, "audio/wav": {"wav"}, "audio/x-wav": {"wav"},
	"image/jpeg": {"jpg", "jpeg"}, "image/png": {"png"}, "image/webp": {"webp"}, "image/gif": {"gif"}, "image/heic": {"heic"},
	"application/pdf": {"pdf"}, "application/zip": {"zip"}, "application/x-tgsticker": {"tgs"},
}

// generatedName: Telegram sent no file name (a video recorded in the app, a
// photo), so the name says nothing about the file.
func generatedName(media telegram.Attachment) bool {
	return strings.HasPrefix(media.Name, media.Identity.Kind+"_"+media.Identity.ID)
}

func hasExtension(list []any, media telegram.Attachment) bool {
	var types []string
	if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(media.Name), ".")); ext != "" && !generatedName(media) {
		types = []string{ext}
	} else {
		types = append(types, mimeExtensions[media.Facts.Mime]...)
		known, _ := mime.ExtensionsByType(media.Facts.Mime)
		for _, ext := range known {
			types = append(types, strings.TrimPrefix(ext, "."))
		}
	}
	if slices.Contains(types, "jpg") || slices.Contains(types, "jpeg") {
		types = append(types, "jpg", "jpeg")
	}
	for _, raw := range list {
		if ext, _ := raw.(string); slices.Contains(types, ext) {
			return true
		}
	}
	return false
}

// rulesReject returns why the chat's rules refuse this message, or "".
func (a *App) rulesReject(ctx context.Context, group map[string]any, accountID string, media telegram.Attachment, message *tg.Message) string {
	rules, _ := group["rules"].(map[string]any)
	if len(rules) == 0 {
		return ""
	}
	if list, _ := rules["extensions"].([]any); len(list) > 0 && hasExtension(list, media) == (rules["extensionMode"] == "skip") {
		return rejectExtension
	}
	outside := func(value int64, low, high string) bool {
		from, to := int64(number(rules[low], 0)), int64(number(rules[high], 0))
		return value > 0 && (from > 0 && value < from || to > 0 && value > to)
	}
	if outside(media.Identity.Size, "minSize", "maxSize") {
		return rejectSize
	}
	// Telegram gives the length to the millisecond: 60.4 s is still "60".
	if outside(media.Facts.DurationMs/1000, "minSeconds", "maxSeconds") {
		return rejectLength
	}
	words, _ := rules["words"].([]any)
	notWords, _ := rules["notWords"].([]any)
	least := int(number(rules["minReactions"], 0))
	if time.Since(time.Unix(int64(message.Date), 0)) < postSettles {
		least = 0 // people are still reacting
	}
	if len(words) == 0 && len(notWords) == 0 && least == 0 {
		return ""
	}
	text, likes, complete := a.albums.text(ctx, accountID, media.GroupID, message)
	if !generatedName(media) {
		text += "\n" + media.Name
	}
	if len(notWords) > 0 && anyRuleMatch(notWords, text) {
		return rejectNotWords
	}
	// A caption that could not be read must not cost the user a file.
	if len(words) > 0 && complete && !anyRuleMatch(words, text) {
		return rejectWords
	}
	if complete && likes < least {
		return rejectReactions
	}
	return ""
}

// albumCaptions remembers the texts and reactions of recent albums. Telegram sends an album
// as separate messages and puts the caption on one of them, so the words of
// an album are those of all its messages: it passes or fails as one. The
// reactions, too, are on one of them.
type albumCaptions struct {
	mu      sync.Mutex
	entries map[string]*albumEntry
	// fetch reads the messages of an album from Telegram.
	fetch func(context.Context, string, *tg.Message) ([]*tg.Message, error)
}

type albumEntry struct {
	texts    map[int]string
	likes    int // of the message that has most
	complete bool
	failed   time.Time
}

func (c *albumCaptions) entry(groupID string, album int64) *albumEntry {
	key := groupID + "/" + strconv.FormatInt(album, 10)
	e := c.entries[key]
	if e == nil {
		if c.entries == nil || len(c.entries) >= albumCacheLimit {
			c.entries = map[string]*albumEntry{}
		}
		e = &albumEntry{texts: map[int]string{}}
		c.entries[key] = e
	}
	return e
}

func (e *albumEntry) add(m *tg.Message) {
	e.texts[m.ID] = m.Message
	e.likes = max(e.likes, postReactions(m))
}

func (e *albumEntry) joined() string {
	ids := make([]int, 0, len(e.texts))
	for id, text := range e.texts {
		if text != "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = e.texts[id]
	}
	return strings.Join(parts, "\n")
}

// text returns the words and reactions of a message, or of its whole album,
// and whether all of them are known.
func (c *albumCaptions) text(ctx context.Context, accountID, groupID string, message *tg.Message) (string, int, bool) {
	album, ok := message.GetGroupedID()
	if !ok || album == 0 {
		return message.Message, postReactions(message), true
	}
	c.mu.Lock()
	e := c.entry(groupID, album)
	e.add(message)
	text, likes, complete := e.joined(), e.likes, e.complete
	fetch := c.fetch
	if complete || fetch == nil || time.Since(e.failed) < albumRetryAfter {
		c.mu.Unlock()
		return text, likes, complete
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, albumFetchLimit)
	defer cancel()
	list, err := fetch(ctx, accountID, message)
	c.mu.Lock()
	defer c.mu.Unlock()
	e = c.entry(groupID, album)
	e.add(message)
	if err != nil {
		e.failed = time.Now()
		return e.joined(), e.likes, false
	}
	for _, m := range list {
		if m.ID != message.ID {
			e.add(m)
		}
	}
	e.complete = true
	return e.joined(), e.likes, true
}

// page records the albums of one history page, so only an album cut by the
// page's edge needs a request of its own.
func (c *albumCaptions) page(messages []tg.MessageClass, done bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < len(messages); {
		first, ok := messages[i].(*tg.Message)
		var album int64
		if ok {
			album, _ = first.GetGroupedID()
		}
		if album == 0 {
			i++
			continue
		}
		groupID, _ := peerGroupID(first.PeerID)
		e := c.entry(groupID, album)
		start := i
		for ; i < len(messages); i++ {
			m, ok := messages[i].(*tg.Message)
			if !ok || m.GroupedID != album {
				break
			}
			e.add(m)
		}
		if start > 0 && (i < len(messages) || done) {
			e.complete = true
		}
	}
}

// note remembers the words of one live album message, for the files of the
// album that are still to come.
func (c *albumCaptions) note(raw tg.MessageClass) {
	message, ok := raw.(*tg.Message)
	if !ok || message.GroupedID == 0 {
		return
	}
	groupID, _ := peerGroupID(message.PeerID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entry(groupID, message.GroupedID).add(message)
}

// caption is a message's own words, or those of the first message of its
// album that has some, and which message they are from.
func (c *albumCaptions) caption(groupID string, message *tg.Message) (string, int) {
	if message.Message != "" {
		return message.Message, message.ID
	}
	if message.GroupedID == 0 {
		return "", 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	text, from := "", 0
	for id, t := range c.entry(groupID, message.GroupedID).texts {
		if t != "" && (from == 0 || id < from) {
			text, from = t, id
		}
	}
	return text, from
}

// likes is the reactions of a message, or the most its album is known to have.
func (c *albumCaptions) likes(groupID string, message *tg.Message) int {
	if message.GroupedID == 0 {
		return postReactions(message)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(postReactions(message), c.entry(groupID, message.GroupedID).likes)
}

// known returns the album's words read so far, without asking Telegram.
func (c *albumCaptions) known(groupID string, message *tg.Message) string {
	album, ok := message.GetGroupedID()
	if !ok || album == 0 {
		return message.Message
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entry(groupID, album).joined()
}
