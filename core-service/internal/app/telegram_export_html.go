package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Reading an export made of web pages, the format Telegram Desktop suggests
// (export_output_html.cpp). Its messages become those of result.json, as far
// as the pages go: they name people without their IDs, do not say which chat
// they are from, and give the messages about the chat itself no time.

// A page has a thousand messages.
const exportMaxPage = 256 << 20

var (
	exportPageName = regexp.MustCompile(`^messages(\d*)\.html$`)
	exportZone     = regexp.MustCompile(`\d\d:\d\d:\d\d UTC([+-]\d\d:?\d\d)?"`)
	exportVia      = regexp.MustCompile(` via @\w+$`)
	exportGoTo     = regexp.MustCompile(`#go_to_message(-?\d+)$`)
	exportIndent   = regexp.MustCompile(`\n *`)
	exportQuoted   = regexp.MustCompile(`«((?s:.*))»`)
	errCutPage     = errors.New("the page ends early")
)

// readHTMLExport calls chat for every chat of an export made of web pages, as
// readExport does.
func readHTMLExport(ctx context.Context, root *os.Root, chat func(exportHead) (func(*exportMessage) error, error)) error {
	files := root.FS()
	type entry struct{ name, kind string }
	entries, self := map[string]entry{}, ""
	if doc, err := readExportPage(ctx, files, "lists/chats.html"); err == nil {
		for a := range exportNodes(doc.Node, atom.A, "entry") {
			var one entry
			for name := range exportNodes(a, atom.Div, "name") {
				one.name = exportWords(name)
			}
			for kind := range exportNodes(a, atom.Div, "info") {
				one.kind = exportWords(kind)
			}
			entries[path.Dir(path.Join("lists", exportAttr(a, "href")))] = one
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if doc, err := readExportPage(ctx, files, "export_results.html"); err == nil {
		for names := range exportNodes(doc.Node, atom.Div, "names") {
			for value := range exportNodes(names, atom.Div, "value") {
				self = strings.TrimSpace(self + " " + exportWords(value))
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	first, err := fs.Glob(files, "chats/*/messages.html")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(files, "messages.html"); err == nil {
		first = append([]string{"messages.html"}, first...)
	}
	slices.SortFunc(first, func(a, b string) int { // chat_2 before chat_10
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	chats := 0
	for _, page := range first {
		dir := path.Dir(page)
		pages, err := exportPages(files, dir)
		if err != nil {
			return err
		}
		x := htmlExport{dir: dir}
		for i, name := range pages {
			doc, err := readExportPage(ctx, files, path.Join(dir, name))
			if err != nil {
				return err
			}
			if i == 0 {
				title := ""
				for header := range exportNodes(doc.Node, atom.Div, "page_header") {
					title = exportWords(header)
				}
				history := false
				for range exportNodes(doc.Node, atom.Div, "history") {
					history = true
				}
				if !history {
					break // some other page of that name
				}
				chats++
				head := exportHead{page: dir, Name: firstNonEmpty(entries[dir].name, title), selfName: self}
				switch entries[dir].kind {
				case "private":
					head.Type = "personal_chat"
				case "bot":
					head.Type = "bot_chat"
				case "group":
					head.Type = "private_group"
				case "channel":
					head.Type = "private_channel"
				}
				x.title = head.Name
				if x.each, err = chat(head); err != nil {
					return err
				}
				if x.each == nil {
					break
				}
			}
			if err := x.page(doc); err != nil {
				return err
			}
		}
	}
	if chats == 0 {
		return errNotExport
	}
	return nil
}

// exportPages are the pages of a chat in their order: messages.html,
// messages2.html and so on.
func exportPages(files fs.FS, dir string) ([]string, error) {
	list, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, err
	}
	number := func(name string) int {
		n, _ := strconv.Atoi(exportPageName.FindStringSubmatch(name)[1])
		return n
	}
	var out []string
	for _, f := range list {
		if f.Type().IsRegular() && exportPageName.MatchString(f.Name()) {
			out = append(out, f.Name())
		}
	}
	slices.SortFunc(out, func(a, b string) int { return number(a) - number(b) })
	return out, nil
}

type exportPage struct {
	*html.Node
	zone *time.Location // where it was made
}

func readExportPage(ctx context.Context, files fs.FS, name string) (exportPage, error) {
	f, err := files.Open(name)
	if err != nil {
		return exportPage{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(contextReader{ctx, f}, exportMaxPage+1))
	if err != nil {
		return exportPage{}, err
	}
	if len(b) > exportMaxPage {
		return exportPage{}, errNotExport
	}
	if !bytes.HasSuffix(bytes.TrimSpace(b), []byte("</html>")) {
		return exportPage{}, errCutPage
	}
	zone := time.Local // older exports do not say
	if m := exportZone.FindSubmatch(b); m != nil {
		zone = time.UTC
		if at, err := time.Parse("-0700", strings.ReplaceAll(string(m[1]), ":", "")); err == nil {
			zone = at.Location()
		}
	}
	doc, err := html.Parse(bytes.NewReader(b))
	return exportPage{doc, zone}, err
}

func exportAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func exportHas(n *html.Node, class string) bool {
	return slices.Contains(strings.Fields(exportAttr(n, "class")), class)
}

// exportNodes are the elements below n with this tag and class.
func exportNodes(n *html.Node, tag atom.Atom, class string) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		for one := range n.Descendants() {
			if one.DataAtom == tag && exportHas(one, class) && !yield(one) {
				return
			}
		}
	}
}

// exportChild is the first element right below n with one of the classes.
func exportChild(n *html.Node, classes ...string) *html.Node {
	if n == nil {
		return nil
	}
	for one := range n.ChildNodes() {
		if one.Type == html.ElementNode && slices.ContainsFunc(classes, func(c string) bool { return exportHas(one, c) }) {
			return one
		}
	}
	return nil
}

// exportWords is the plain text of n.
func exportWords(n *html.Node) string {
	if n == nil {
		return ""
	}
	parts := exportParts(n)
	var out strings.Builder
	for _, p := range parts {
		out.WriteString(p.Text)
	}
	return strings.TrimSpace(out.String())
}

// exportParts reads a formatted text into the parts result.json has. Line
// breaks of the source belong to the page, those of the text are <br>.
func exportParts(n *html.Node) []exportPart {
	var out []exportPart
	add := func(p exportPart) {
		if last := len(out) - 1; last >= 0 && out[last].Type == p.Type && out[last].Href == p.Href {
			out[last].Text += p.Text
		} else if p.Text != "" {
			out = append(out, p)
		}
	}
	var walk func(n *html.Node, as exportPart)
	walk = func(n *html.Node, as exportPart) {
		for one := range n.ChildNodes() {
			if one.Type == html.TextNode {
				as.Text = one.Data
				if one.PrevSibling == nil {
					as.Text = strings.TrimPrefix(as.Text, "\n")
				}
				as.Text = exportIndent.ReplaceAllString(as.Text, "")
				add(as)
				continue
			}
			inner := as
			switch one.DataAtom {
			case atom.Br:
				inner.Text = "\n"
				add(inner)
				continue
			case atom.Strong:
				inner.Type = "bold"
			case atom.Em:
				inner.Type = "italic"
			case atom.U:
				inner.Type = "underline"
			case atom.S:
				inner.Type = "strikethrough"
			case atom.Code, atom.Pre, atom.Blockquote:
				inner.Type = one.Data
			case atom.Span:
				if exportHas(one, "spoiler") {
					inner.Type = "spoiler"
				}
			case atom.A:
				href, words := exportAttr(one, "href"), exportWords(one)
				switch {
				case strings.HasPrefix(exportAttr(one, "onclick"), "return ShowHashtag("):
					inner.Type = "hashtag"
				case strings.HasPrefix(href, "mailto:"):
					inner.Type = "email"
				case strings.HasPrefix(words, "@") && strings.HasSuffix(href, "/"+words[1:]):
					inner.Type = "mention"
				case strings.HasPrefix(href, "http://"), strings.HasPrefix(href, "https://"), strings.HasPrefix(href, "tg://"):
					if inner.Type = "link"; strings.TrimSuffix(href, "/") != strings.TrimSuffix(words, "/") && !strings.HasSuffix(href, "://"+words) && !strings.HasSuffix(href, "://"+words+"/") {
						inner.Type, inner.Href = "text_link", href
					}
				}
			}
			walk(one, inner)
		}
	}
	walk(n, exportPart{Type: "plain"})
	return out
}

func exportRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// htmlExport reads the pages of one chat.
type htmlExport struct {
	dir     string
	title   string
	each    func(*exportMessage) error
	at      time.Time // of the message before, or its day
	from    string    // a message says who wrote it unless the one before does
	forward string
}

func (x *htmlExport) page(doc exportPage) error {
	for n := range exportNodes(doc.Node, atom.Div, "message") {
		id, err := strconv.ParseInt(strings.TrimPrefix(exportAttr(n, "id"), "message"), 10, 64)
		if err != nil {
			continue
		}
		body := exportChild(n, "body")
		m := &exportMessage{ID: id}
		if exportHas(n, "service") {
			words := exportWords(body)
			if id < 0 && id > -exportOldGroup/2 { // the page's own line for a new day
				if day, err := time.ParseInLocation("2 January 2006", words, doc.zone); err == nil {
					x.at = day
				}
				continue
			}
			x.service(m, words, body)
		} else if !x.message(m, body, doc.zone) {
			continue
		}
		if x.at.IsZero() {
			continue
		}
		m.Unix = strconv.FormatInt(x.at.Unix(), 10)
		if err := x.each(m); err != nil {
			return err
		}
	}
	return nil
}

func (x *htmlExport) message(m *exportMessage, body *html.Node, zone *time.Location) bool {
	words, offset, _ := strings.Cut(exportAttr(exportOr(exportChild(body, "date")), "title"), " UTC")
	if own, err := time.Parse("-0700", strings.ReplaceAll(offset, ":", "")); err == nil {
		zone = own.Location() // summer and winter differ on one page
	}
	at, err := time.ParseInLocation("02.01.2006 15:04:05", words, zone)
	if err != nil {
		return false
	}
	x.at, m.Type = at, "message"
	if name := exportChild(body, "from_name"); name != nil {
		x.from = exportVia.ReplaceAllString(exportWords(name), "")
	}
	m.From = x.from
	inner := body
	if forwarded := exportChild(body, "forwarded"); forwarded != nil {
		for n := range body.ChildNodes() { // the picture beside it has the class too
			if exportHas(n, "forwarded") && exportHas(n, "body") {
				inner = n
			}
		}
		if name := exportChild(inner, "from_name"); name != nil {
			x.forward = ""
			for n := range name.ChildNodes() {
				if n.Type == html.TextNode {
					x.forward += n.Data
				}
			}
			x.forward = exportVia.ReplaceAllString(strings.TrimSpace(x.forward), "")
		}
		from := x.forward
		m.ForwardedFrom = &from
	}
	m.ReplyTo = exportReply(exportChild(inner, "reply_to"))
	m.Author = exportWords(exportChild(inner, "signature"))
	if text := exportChild(inner, "text"); text != nil {
		if exportHas(text, "rich_message") {
			m.Text = exportRaw(exportLines(text))
		} else {
			m.Entities = exportRaw(exportParts(text))
		}
	}
	if media := exportChild(inner, "media_wrap"); media != nil {
		x.media(m, media)
	}
	return true
}

func exportOr(n *html.Node) *html.Node {
	if n == nil {
		return &html.Node{}
	}
	return n
}

// exportLines is the text of an article-like message, a line for each block.
func exportLines(n *html.Node) string {
	var out strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			out.WriteString(n.Data)
			return
		}
		block := true
		switch n.DataAtom {
		case atom.A, atom.Span, atom.Strong, atom.Em, atom.U, atom.S, atom.Code, atom.Mark, atom.Sub, atom.Sup, atom.Time, atom.Img:
			block = false
		}
		if block {
			out.WriteByte('\n')
		}
		for one := range n.ChildNodes() {
			walk(one)
		}
		if block {
			out.WriteByte('\n')
		}
	}
	walk(n)
	var lines []string
	for line := range strings.SplitSeq(out.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func exportReply(n *html.Node) int64 {
	if n == nil {
		return 0
	}
	for a := range n.Descendants() {
		if m := exportGoTo.FindStringSubmatch(exportAttr(a, "href")); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			return id
		}
	}
	return 0
}

func (x *htmlExport) media(m *exportMessage, wrap *html.Node) {
	if poll := exportChild(wrap, "media_poll"); poll != nil {
		var texts []json.RawMessage
		for n := range exportNodes(poll, atom.Div, "answer") {
			line := ""
			for one := range n.ChildNodes() {
				if !exportHas(one, "details") { // the votes
					line += exportTextOf(one)
				}
			}
			texts = append(texts, exportRaw(strings.TrimPrefix(strings.TrimSpace(line), "- ")))
		}
		question := exportRaw(exportWords(exportChild(poll, "question")))
		b, _ := json.Marshal(map[string]any{"poll": map[string]any{"question": question, "answers": exportAnswers(texts)}})
		_ = json.Unmarshal(b, m)
		return
	}
	media := exportOr(nil)
	for n := range wrap.ChildNodes() {
		if n.Type == html.ElementNode {
			media = n
			break
		}
	}
	info := exportChild(media, "body")
	title, status := exportWords(exportChild(info, "title")), exportWords(exportChild(info, "status"))
	file := "(File not included)"
	if href := exportAttr(media, "href"); href != "" && !strings.Contains(href, "://") {
		file = path.Join(x.dir, href)
	}
	photo := func() {
		if m.Photo = file; file == "(File not included)" {
			m.Photo = "(Photo not included)"
		}
	}
	m.Seconds = exportSeconds(firstNonEmpty(exportWords(exportChild(media, "video_duration")), status))
	is := func(class string) bool { return exportHas(media, class) }
	switch {
	case is("photo_wrap"):
		photo()
	case is("sticker_wrap"):
		m.File, m.MediaType = file, "sticker"
	case is("animated_wrap"):
		m.File, m.MediaType = file, "animation"
	case is("video_file_wrap"):
		m.File, m.MediaType = file, "video_file"
	case is("media_photo") && title == "Sticker":
		m.File, m.MediaType = file, "sticker"
	case is("media_photo"):
		photo()
	case is("media_video"):
		switch m.File = file; title {
		case "Animation":
			m.MediaType = "animation"
		case "Video message":
			m.MediaType = "video_message"
		default:
			m.MediaType = "video_file"
		}
	case is("media_voice_message"):
		m.File, m.MediaType = file, "voice_message"
	case is("media_audio_file"):
		m.File, m.MediaType = file, "audio_file"
		if !exportLeftOut.MatchString(file) {
			title = path.Base(file)
		}
		m.FileName = title
	case is("media_file"):
		m.File, m.FileName, m.Seconds = file, title, 0
		switch ext := strings.ToLower(path.Ext(title)); importFileKind(ext) {
		case "photo":
			m.Mime = "image/" + ext[1:]
		case "video":
			if m.Mime = "video/" + ext[1:]; ext == ".gif" {
				m.Mime = "image/gif"
			}
		case "audio":
			m.Mime = "audio/" + ext[1:]
		}
	case is("media_location"), is("media_live_location"):
		m.Location = exportRaw(status)
	case is("media_venue"):
		m.Place = title
	case is("media_contact"):
		_ = json.Unmarshal(exportRaw(map[string]any{"contact_information": map[string]string{"first_name": title}}), m)
	case is("media_game"), is("media_invoice"):
		m.Game = title
	case is("media_call"):
		m.Type, m.Action, m.Actor = "service", "phone_call", m.From
	}
}

func exportTextOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	return exportWords(n)
}

func exportAnswers(texts []json.RawMessage) []map[string]json.RawMessage {
	out := []map[string]json.RawMessage{}
	for _, t := range texts {
		out = append(out, map[string]json.RawMessage{"text": t})
	}
	return out
}

// exportSeconds reads "0:15" or "1:02:03", with whatever follows a comma.
func exportSeconds(status string) int64 {
	status, _, _ = strings.Cut(status, ",")
	parts := strings.Split(status, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var out int64
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil || n < 0 {
			return 0
		}
		out = out*60 + n
	}
	return out
}

// exportSentences are the lines Telegram Desktop writes about a chat, always
// in English, and what they are called in result.json. What stands before one
// is who did it.
var exportSentences = []struct{ words, action string }{
	// No one joined with these.
	{" to the voice chat", ""},
	{" was invited by ", ""},
	{" invited you to this bot", ""},
	{" created group «", "create_group"},
	{" created topic «", "topic_created"},
	{" changed group title to «", "edit_group_title"},
	{"Channel title changed to «", "edit_group_title"},
	{" changed group photo", "edit_group_photo"},
	{"Channel photo changed", "edit_group_photo"},
	{" removed group photo", "delete_group_photo"},
	{"Channel photo removed", "delete_group_photo"},
	{" joined group by link from ", "join_group_by_link"},
	{" joined group by request", "join_group_by_request"},
	{" joined group via a community", "join_group_via_community"},
	{" converted this group to a supergroup", "migrate_to_supergroup"},
	{" converted a basic group to this supergroup", "migrate_from_group"},
	{" pinned this message", "pin_message"},
	{" started voice chat", "group_call"},
	{"Voice chat", "group_call"},
	{"History cleared", "clear_history"},
	{" invited ", "invite_members"},
	{" removed ", "remove_members"},
}

func (x *htmlExport) service(m *exportMessage, words string, body *html.Node) {
	m.Type, m.Action, m.Actor, m.words = "service", "other", x.title, words
	m.ReplyTo = exportReply(body)
	if strings.HasPrefix(words, "Channel «") && strings.HasSuffix(words, "» created") {
		m.Action, m.Title = "create_channel", strings.TrimSuffix(strings.TrimPrefix(words, "Channel «"), "» created")
		return
	}
	for _, s := range exportSentences {
		who, rest, found := strings.Cut(words, s.words)
		if !found || !strings.HasPrefix(s.words, " ") && who != "" {
			continue
		}
		if s.action == "" || strings.HasSuffix(words, `" from the poll.`) {
			return
		}
		m.Action, m.Actor = s.action, firstNonEmpty(who, x.title)
		switch s.action {
		case "invite_members", "remove_members":
			if rest != who { // else they came or left by themselves
				m.Members = []string{rest}
			}
		case "create_group", "topic_created", "edit_group_title", "migrate_from_group":
			if t := exportQuoted.FindStringSubmatch(words); t != nil {
				m.Title, _, _ = strings.Cut(t[1], "» with members ")
			}
		}
		return
	}
}
