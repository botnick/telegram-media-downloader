package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Ask the bot: a word sent to the alert bot is looked up in the library. The
// answer is one message with a sheet of small numbered pictures and a button
// per file, which sends the file itself. Nothing is remembered in between:
// the answer replies to the question, so a button finds it again.

const (
	askHits       = 9 // three rows of three, like the buttons
	askMaxRunes   = 200
	askSheetFor   = 20 * time.Second // for thumbnails that have to be made first
	askSendFor    = 15 * time.Minute
	askPhotoMax   = 10_000_000 // Telegram's limit for a photo
	askCaptionMax = 1000       // of 1024, counted like Telegram does
)

// askedFor is what to look for, or "" when it is no question.
func askedFor(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if _, ok := botQuestion(text); ok {
		return truncateRunes(text, askMostRunes)
	}
	if text == "/new" || text != "" && !strings.HasPrefix(text, "/") && len([]rune(text)) <= askMaxRunes {
		return text
	}
	return ""
}

func askQuery(text string) galleryQuery {
	if text == "/new" {
		return galleryQuery{today: true}
	}
	var q galleryQuery
	var words []string
	for _, word := range strings.Fields(text) {
		if tag, ok := strings.CutPrefix(word, "#"); ok && foldTag(tag) != "" {
			q.tags = append(q.tags, tag)
		} else {
			words = append(words, word)
		}
	}
	q.search, q.shown = strings.Join(words, " "), true
	return q
}

// findFiles asks the library like the dashboard does.
func (s *alertService) findFiles(ctx context.Context, q galleryQuery) ([]map[string]any, int64, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil, 0, err
	}
	return s.app.queryGalleryFiles(r, q)
}

// setMenu puts the commands behind the bot's menu button, once.
func (s *alertService) setMenu(ctx context.Context, client botapi.Client, token string, chat int64, lang string) {
	key := token + strconv.FormatInt(chat, 10) + lang
	if s.menuFor == key {
		return
	}
	s.menuFor = key // only for looks: not tried again
	attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.SetCommands(attempt, chat, []botapi.Command{
		{Command: "new", Description: alertText(lang, "menu_new")},
		{Command: "ask", Description: alertText(lang, "menu_ask")},
		{Command: "help", Description: alertText(lang, "menu_help")},
	}); err != nil && ctx.Err() == nil {
		s.logf("the bot's menu was not set: %v", err)
	}
}

// answer runs work beside the reading of messages, with time for an upload.
func (s *alertService) answer(ctx context.Context, token string, work func(context.Context, botapi.Client) error) {
	s.app.ambientWG.Add(1)
	s.answers.Add(1)
	go func() {
		defer s.answers.Done()
		defer s.app.ambientWG.Done()
		select {
		case s.asked <- struct{}{}:
			defer func() { <-s.asked }()
		case <-ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(ctx, askSendFor)
		defer cancel()
		client, err := s.clientFor(ctx, token, askSendFor)
		if err == nil {
			err = work(ctx, client)
		}
		if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			s.logf("answer not delivered: %v", err)
		}
	}()
}

// pressed handles a button under one of the bot's answers.
func (s *alertService) pressed(ctx context.Context, client botapi.Client, token string, chat int64, lang string, press botapi.Press) {
	kind, value, _ := strings.Cut(press.Data, ":")
	number, err := strconv.ParseInt(value, 10, 64)
	question := press.Message.ReplyTo
	note := ""
	switch {
	case kind == "quiet" && value != "":
		note = s.quiet(ctx, value, lang)
	case err != nil || number < 0:
	case kind == "file":
		s.answer(ctx, token, func(ctx context.Context, client botapi.Client) error {
			return s.sendFile(ctx, client, chat, lang, press.Message.ID, number)
		})
	case kind == "more" && question != nil && askedFor(question.Text) != "":
		s.answer(ctx, token, func(ctx context.Context, client botapi.Client) error {
			return s.sendHits(ctx, client, chat, lang, question.ID, askedFor(question.Text), int(number))
		})
	case kind == "ask" && question != nil && askedFor(question.Text) != "":
		s.answer(ctx, token, func(ctx context.Context, client botapi.Client) error {
			text := askedFor(question.Text)
			if words, ok := botQuestion(text); ok {
				text = words
			}
			return s.sendAnswer(ctx, client, chat, lang, question.ID, text)
		})
	case kind == "more" || kind == "ask":
		note = alertText(lang, "ask_again")
	}
	if err := client.Answer(ctx, press.ID, note); err != nil && ctx.Err() == nil {
		s.logf("button not answered: %v", err)
	}
}

func (s *alertService) sendHits(ctx context.Context, client botapi.Client, chat int64, lang string, to int64, text string, offset int) error {
	assistant := s.app.assistant.copyState().on()
	if question, ok := botQuestion(text); ok && (assistant || strings.HasPrefix(text, "/")) {
		return s.sendAnswer(ctx, client, chat, lang, to, question)
	}
	_ = client.Busy(ctx, chat, "typing")
	q := askQuery(text)
	q.limit, q.offset = askHits, offset
	files, total, err := s.findFiles(ctx, q)
	if err != nil {
		s.logf("search failed: %v", err)
		_, err = client.Reply(ctx, chat, to, alertText(lang, "save_later"))
		return err
	}
	if len(files) == 0 && assistant && !q.today && len(q.tags) == 0 && len([]rune(text)) >= 8 {
		return s.sendAnswer(ctx, client, chat, lang, to, text) // a sentence, not a name
	}
	if len(files) == 0 {
		key := "ask_none"
		if q.today {
			key = "ask_nothing_new"
		}
		_, err = client.Reply(ctx, chat, to, alertText(lang, key, "query", truncateRunes(text, 60)))
		return err
	}
	s.mu.Lock()
	zone, err := time.LoadLocation(s.state.Timezone)
	s.mu.Unlock()
	if err != nil {
		zone = time.UTC
	}
	n := strconv.Itoa
	key := "ask_found"
	if q.today {
		key = "ask_today"
	}
	lines := []string{alertText(lang, key, "query", truncateRunes(text, 60), "count", strconv.FormatInt(total, 10)), ""}
	var buttons [][]botapi.Button
	for i, file := range files {
		if i%3 == 0 {
			buttons = append(buttons, nil)
		}
		number := n(offset + i + 1)
		row := &buttons[len(buttons)-1]
		*row = append(*row, botapi.Button{Text: number, Data: "file:" + strconv.FormatInt(file["id"].(int64), 10)})
		lines = append(lines, number+". "+askLine(file, zone))
	}
	if next := offset + len(files); int64(next) < total {
		more := alertText(lang, "ask_more", "from", n(next+1), "to", n(int(min(total, int64(next+askHits)))))
		buttons = append(buttons, []botapi.Button{{Text: more, Data: "more:" + n(next)}})
	}
	if assistant && !q.today && offset == 0 {
		buttons = append(buttons, []botapi.Button{{Text: alertText(lang, "ai_button"), Data: "ask:0"}})
	}
	post := botapi.Post{ReplyTo: to, Text: truncateUnits(strings.Join(lines, "\n"), askCaptionMax), Buttons: buttons}
	if sheet := s.sheet(ctx, files, offset); sheet != nil {
		post.Kind, post.Name, post.File = "photo", "found.jpg", bytes.NewReader(sheet)
		err := client.SendPost(ctx, chat, post)
		var refused *botapi.Error
		if err == nil || !errors.As(err, &refused) || refused.Code != http.StatusBadRequest {
			return err
		}
		post.File = nil // better without pictures than not at all
	}
	return client.SendPost(ctx, chat, post)
}

// askLine describes a file: what was written with it, else its name.
func askLine(file map[string]any, zone *time.Location) string {
	name := strings.Join(strings.Fields(toString(file["caption"])), " ")
	if name == "" {
		name = toString(file["name"])
	}
	parts := []string{truncateRunes(name, 32)}
	if chat := toString(file["groupName"]); chat != "" {
		parts = append(parts, truncateRunes(chat, 18))
	}
	if posted, ok := file["postedAt"].(int64); ok {
		parts = append(parts, time.UnixMilli(posted).In(zone).Format(time.DateOnly))
	}
	return strings.Join(parts, " · ")
}

// truncateUnits cuts at Telegram's way of counting: UTF-16 units.
func truncateUnits(text string, limit int) string {
	used := 0
	for i, r := range text {
		if used += utf16.RuneLen(r); used > limit {
			return text[:i] + "…"
		}
	}
	return text
}

func (s *alertService) sendFile(ctx context.Context, client botapi.Client, chat int64, lang string, to, id int64) error {
	reply := func(key string, args ...string) error {
		_, err := client.Reply(ctx, chat, to, alertText(lang, key, args...))
		return err
	}
	files, _, err := s.findFiles(ctx, galleryQuery{file: id, limit: 1})
	if err != nil {
		s.logf("file not read: %v", err)
		return reply("save_later")
	}
	if len(files) == 0 {
		return reply("ask_gone")
	}
	file := files[0]
	name := toString(file["name"])
	s.mu.Lock()
	address := s.state.Address
	inside, page := s.state.appOn(), s.state.appPage(id)
	s.mu.Unlock()
	post := botapi.Post{ReplyTo: to}
	var links []botapi.Button
	if link := toString(file["telegramLink"]); link != "" {
		links = append(links, botapi.Button{Text: alertText(lang, "ask_post"), URL: link})
	}
	if address != "" {
		open := botapi.Button{Text: alertText(lang, "ask_dashboard"), URL: address + "/#/file/" + strconv.FormatInt(id, 10)}
		if inside {
			open.URL, open.App = "", &botapi.WebApp{URL: page}
		}
		links = append(links, open)
	}
	if links != nil {
		post.Buttons = [][]botapi.Button{links}
	}
	send := func() error {
		err := client.SendPost(ctx, chat, post)
		var refused *botapi.Error
		if address != "" && errors.As(err, &refused) && refused.Code == http.StatusBadRequest && strings.Contains(strings.ToUpper(refused.Description), "URL") {
			// An address only this network knows is no link for Telegram.
			address = ""
			if links = links[:len(links)-1]; len(links) == 0 {
				post.Buttons = nil
			} else {
				post.Buttons = [][]botapi.Button{links}
			}
			if seek, ok := post.File.(io.Seeker); ok {
				if _, err := seek.Seek(0, io.SeekStart); err != nil {
					return err
				}
			}
			err = client.SendPost(ctx, chat, post)
		}
		return err
	}
	source, size, err := s.openAsked(file)
	if err != nil {
		post.Text = alertText(lang, "ask_unreadable", "name", truncateRunes(name, 80))
		return send()
	}
	defer source.Close()
	if size > botapi.MaxUpload {
		post.Text = alertText(lang, "ask_large", "name", truncateRunes(name, 80), "size", formatBytes(size))
		return send()
	}
	post.File, post.Name = source, name
	post.Text = truncateUnits(toString(file["caption"]), askCaptionMax)
	post.Kind = askKind(toString(file["type"]), filepath.Ext(name), size)
	// Telegram shows this for five seconds.
	action := "upload_document"
	if post.Kind == "photo" || post.Kind == "video" {
		action = "upload_" + post.Kind
	}
	busy, done := context.WithCancel(ctx)
	defer done()
	go func() {
		for busy.Err() == nil {
			_ = client.Busy(busy, chat, action)
			select {
			case <-busy.Done():
			case <-time.After(4500 * time.Millisecond):
			}
		}
	}()
	err = send()
	var refused *botapi.Error
	if errors.As(err, &refused) && refused.Code == http.StatusBadRequest && post.Kind != "document" {
		// Too long and narrow for a photo, or a codec it does not know.
		if _, err := source.Seek(0, io.SeekStart); err != nil {
			return err
		}
		post.Kind = "document"
		err = send()
	}
	if errors.As(err, &refused) {
		return reply("ask_refused", "error", refused.Description)
	}
	return err
}

// askKind is how Telegram shows the file best.
func askKind(folder, extension string, size int64) string {
	extension = strings.ToLower(extension)
	switch {
	case folder == "images" && size <= askPhotoMax && strings.Contains(".jpg.jpeg.png.webp.", extension+"."):
		return "photo"
	case folder == "videos" && (extension == ".mp4" || extension == ".m4v"):
		return "video"
	case folder == "audio" && (extension == ".mp3" || extension == ".m4a"):
		return "audio"
	}
	return "document"
}

func (s *alertService) openAsked(file map[string]any) (*os.File, int64, error) {
	if file["path"] == nil {
		return nil, 0, os.ErrNotExist // moved to an archive location
	}
	s.app.mediaMu.RLock()
	defer s.app.mediaMu.RUnlock()
	source, err := openMedia(s.app.downloadsDir, toString(file["fullPath"]))
	if err != nil {
		return nil, 0, err
	}
	info, err := source.Stat()
	if err != nil {
		source.Close()
		return nil, 0, err
	}
	return source, info.Size(), nil
}

// ---- the sheet -----------------------------------------------------------

const (
	sheetCell = 320
	sheetGap  = 6
)

var sheetFont = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobold.TTF) })

// sheet draws the thumbnails with their numbers, three in a row; nil when
// none of the files has a picture.
func (s *alertService) sheet(ctx context.Context, files []map[string]any, offset int) []byte {
	ctx, cancel := context.WithTimeout(ctx, askSheetFor)
	defer cancel()
	parsed, err := sheetFont()
	if err != nil {
		return nil
	}
	large, err1 := opentype.NewFace(parsed, &opentype.FaceOptions{Size: 40, DPI: 72, Hinting: font.HintingFull})
	small, err2 := opentype.NewFace(parsed, &opentype.FaceOptions{Size: 30, DPI: 72, Hinting: font.HintingFull})
	if err1 != nil || err2 != nil {
		return nil
	}
	defer large.Close()
	defer small.Close()
	columns := min(3, len(files))
	if len(files) == 4 {
		columns = 2
	}
	rows := (len(files) + columns - 1) / columns
	side := func(n int) int { return n*sheetCell + (n-1)*sheetGap }
	sheet := image.NewRGBA(image.Rect(0, 0, side(columns), side(rows)))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{0x17, 0x1b, 0x21, 255}), image.Point{}, draw.Src)
	pictures := 0
	for i, file := range files {
		corner := image.Pt(i%columns*(sheetCell+sheetGap), i/columns*(sheetCell+sheetGap))
		cell := image.Rectangle{Min: corner, Max: corner.Add(image.Pt(sheetCell, sheetCell))}
		if picture := s.smallPicture(ctx, file); picture != nil {
			pictures++
			draw.ApproxBiLinear.Scale(sheet, cell, picture, middleSquare(picture.Bounds()), draw.Src, nil)
		} else {
			draw.Draw(sheet, cell, image.NewUniform(color.RGBA{0x2a, 0x31, 0x3b, 255}), image.Point{}, draw.Src)
			kind := truncateRunes(strings.ToUpper(strings.TrimPrefix(filepath.Ext(toString(file["name"])), ".")), 6)
			drawText(sheet, small, kind, cell.Min.X+sheetCell/2, cell.Min.Y+sheetCell/2+10, color.RGBA{0x9a, 0xa7, 0xb8, 255})
		}
		number := strconv.Itoa(offset + i + 1)
		wide := max(56, font.MeasureString(large, number).Ceil()+24)
		badge := image.Rect(0, 0, wide, 56).Add(cell.Min)
		draw.Draw(sheet, badge, image.NewUniform(color.RGBA{0, 0, 0, 190}), image.Point{}, draw.Over)
		drawText(sheet, large, number, badge.Min.X+wide/2, badge.Min.Y+42, color.White)
	}
	if pictures == 0 {
		return nil
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, sheet, &jpeg.Options{Quality: 82}) != nil {
		return nil
	}
	return out.Bytes()
}

func middleSquare(b image.Rectangle) image.Rectangle {
	side := min(b.Dx(), b.Dy())
	corner := b.Min.Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	return image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}
}

func drawText(on draw.Image, face font.Face, text string, centre, baseline int, ink color.Color) {
	d := font.Drawer{Dst: on, Src: image.NewUniform(ink), Face: face}
	d.Dot = fixed.P(centre-d.MeasureString(text).Round()/2, baseline)
	d.DrawString(text)
}

// smallPicture is the thumbnail the library shows, made now if need be.
func (s *alertService) smallPicture(ctx context.Context, file map[string]any) image.Image {
	kind := map[string]string{"images": "photo", "videos": "video", "audio": "audio", "stickers": "sticker"}[toString(file["type"])]
	if kind == "" {
		return nil
	}
	a, id := s.app, file["id"].(int64)
	path := thumbCachePath(filepath.Join(a.dataDir, "thumbs"), id)
	if !thumbFileNonEmpty(path) && file["path"] != nil && ctx.Err() == nil {
		a.mediaMu.RLock()
		a.buildOneThumb(ctx, thumbRow{id: id, path: toString(file["fullPath"]), type_: kind})
		a.mediaMu.RUnlock()
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	picture, _, err := image.Decode(f)
	if err != nil || picture.Bounds().Empty() {
		return nil
	}
	return picture
}
