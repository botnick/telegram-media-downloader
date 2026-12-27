package download

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Names of new files (download.nameTemplate). A template is what somebody
// wants to read: "{date} {caption}". A slash makes folders, below the
// <chat>/<type>/ every file has. Empty means the names from before there were
// templates: the name on Telegram, the message ID and 32 random letters.

const (
	mostTemplate = 200 // characters
	mostFolders  = 4
	mostName     = 150 // bytes; a system takes 255, of which ".part" and "(2)" need some
	mostCaption  = 80  // letters of a caption in a name
)

// namePieces are the parts of a template.
var namePieces = map[string]func(item Item, at time.Time) string{
	"name":    func(item Item, _ time.Time) string { return strings.TrimSuffix(item.Name, filepath.Ext(item.Name)) },
	"caption": func(item Item, _ time.Time) string { return captionLine(item.Post.Caption) },
	"date":    dated("2006-01-02"),
	"time":    dated("15-04-05"),
	"year":    dated("2006"),
	"month":   dated("01"),
	"day":     dated("02"),
	"id":      func(item Item, _ time.Time) string { return strconv.FormatInt(item.MessageID, 10) },
	"chat":    func(item Item, _ time.Time) string { return item.GroupName },
	"topic":   func(item Item, _ time.Time) string { return item.TopicName },
	"type":    func(item Item, _ time.Time) string { return item.Type },
}

func dated(layout string) func(Item, time.Time) string {
	return func(_ Item, at time.Time) string { return at.Format(layout) }
}

var namePiece = regexp.MustCompile(`\{([a-z]+)\}`)

// CheckTemplate says what is wrong with a template.
func CheckTemplate(template string) error {
	if template == "" {
		return nil
	}
	if utf8.RuneCountInString(template) > mostTemplate {
		return fmt.Errorf("the name is longer than %d characters", mostTemplate)
	}
	for _, m := range namePiece.FindAllStringSubmatch(template, -1) {
		if namePieces[m[1]] == nil {
			return fmt.Errorf("{%s} is not known", m[1])
		}
	}
	plain := namePiece.ReplaceAllString(template, "x")
	if strings.ContainsAny(plain, "{}") {
		return errors.New("a { or } is left over")
	}
	if strings.ContainsAny(plain, `\:*?"<>|`) || strings.ContainsFunc(plain, unicode.IsControl) {
		return errors.New(`a name cannot have \ : * ? " < > |`)
	}
	parts := strings.Split(plain, "/")
	if len(parts) > mostFolders+1 {
		return fmt.Errorf("more than %d folders", mostFolders)
	}
	for _, part := range parts {
		if strings.Trim(part, " .") == "" {
			return errors.New("a folder or the file has no name")
		}
	}
	return nil
}

// captionLine is the first line of a caption that says something, without
// links.
func captionLine(caption string) string {
	for _, line := range strings.Split(caption, "\n") {
		var words []string
		for _, word := range strings.Fields(line) {
			if !strings.Contains(word, "://") {
				words = append(words, word)
			}
		}
		line = strings.Join(words, " ")
		if !strings.ContainsFunc(line, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
			continue
		}
		return shorten(line, mostCaption)
	}
	return ""
}

// shorten cuts between two words if there is a place near, and never between
// a letter and its marks.
func shorten(text string, most int) string {
	runes := []rune(text)
	if len(runes) <= most {
		return text
	}
	end := most
	for end > 0 && unicode.Is(unicode.M, runes[end]) {
		end--
	}
	for i := end; i > most*2/3; i-- {
		if runes[i] == ' ' {
			end = i
			break
		}
	}
	return strings.TrimSpace(string(runes[:end]))
}

// RenderName gives the folders and the file a template makes for an item. The
// name has its extension.
func RenderName(template string, item Item) (folders []string, file string) {
	extension := filepath.Ext(item.Name)
	if len(extension) > 12 || strings.ContainsAny(extension, " ") {
		extension = ""
	}
	at := time.Now()
	if item.Post.Date > 0 {
		at = time.Unix(int64(item.Post.Date), 0)
	}
	parts := strings.Split(template, "/")
	for i, part := range parts {
		name := fill(part, item, at)
		if i < len(parts)-1 {
			if name != "" { // a folder of nothing is no folder
				folders = append(folders, tidyName(name))
			}
			continue
		}
		if name == "" {
			name = fill("{name}", item, at)
		}
		file = tidyName(name) + safeExtension(extension)
	}
	return folders, file
}

func safeExtension(extension string) string {
	if extension == "" || extension == "." {
		return ""
	}
	return "." + safeComponent(extension[1:])
}

// fill puts the pieces in. An empty one takes what separates it from its
// neighbour with it, so "{date} - {caption}" is no "2026-12-27 - ".
func fill(part string, item Item, at time.Time) string {
	for most := mostCaption; ; most -= 8 {
		var out strings.Builder
		rest, separator := part, ""
		for rest != "" {
			m := namePiece.FindStringSubmatchIndex(rest)
			if m == nil {
				if strings.Trim(rest, " _-.,") != "" {
					out.WriteString(separator + rest)
				}
				break
			}
			literal := rest[:m[0]]
			value := strings.TrimSpace(strings.Map(func(c rune) rune {
				if unicode.IsControl(c) {
					return ' '
				}
				return c
			}, namePieces[rest[m[2]:m[3]]](item, at)))
			if kind := rest[m[2]:m[3]]; kind == "caption" || kind == "name" {
				value = shorten(value, max(most, 8))
			}
			rest = rest[m[1]:]
			if strings.Trim(literal, " _-.,") != "" {
				out.WriteString(separator + literal)
				separator = ""
			} else if out.Len() > 0 {
				separator += literal
			}
			if value == "" {
				continue
			}
			out.WriteString(separator + value)
			separator = ""
		}
		name := strings.TrimSpace(empty.ReplaceAllString(out.String(), ""))
		if len(name) <= mostName || most <= 8 {
			return name
		}
	}
}

// empty is what stays of "({topic})" without a topic.
var empty = regexp.MustCompile(`[ _-]*(\(\s*\)|\[\s*\])`)

// reserved are names Windows keeps for devices, with any extension.
var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

func tidyName(name string) string {
	name = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || strings.ContainsRune(`/\:*?"<>|`, c) || c == '‮' {
			return '_'
		}
		return c
	}, name)
	for len(name) > mostName {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return "media"
	}
	if reserved.MatchString(name) {
		return "_" + name
	}
	return name
}

// Numbered is the name for the n-th file that wants it.
func Numbered(name string, n int) string {
	if n < 2 {
		return name
	}
	extension := filepath.Ext(name)
	return strings.TrimSuffix(name, extension) + " (" + strconv.Itoa(n) + ")" + extension
}
