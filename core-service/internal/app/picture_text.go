package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/frames"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ocr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Text in pictures: one worker has the built-in engine read photos and the
// frames of videos, and keeps what they say (tgdl_picture_texts).

const pictureMost = 200e6 // places; larger pictures are not opened

// pictureLine is a line as it is stored; see migrate.go.
type pictureLine struct {
	Text  string `json:"t"`
	Box   []int  `json:"b,omitempty"`
	Start *int64 `json:"s,omitempty"`
	End   *int64 `json:"e,omitempty"`

	also string
}

// pictureReader is *ocr.Engine.
type pictureReader interface {
	pictureEngine
	Read(ctx context.Context, pack string, img image.Image) (lines []ocr.Line, w, h int, err error)
	Video(ctx context.Context, pack, ffmpeg, path string, seconds float64, progress func(second float64)) ([]ocr.Shown, error)
}

// newPictureReader is replaced in tests.
var newPictureReader = func(dir string) pictureReader { return ocr.New(dir) }

type pictureTextService struct {
	*pictureWorker
	reader pictureReader
}

func newPictureTextService(a *App) *pictureTextService {
	reader := newPictureReader(filepath.Join(a.dataDir, "picture-text"))
	s := &pictureTextService{newPictureWorker(a, reader), reader}
	s.key, s.table, s.event, s.title = "picture_text", "tgdl_picture_texts", "picture_text", "Text in pictures"
	s.packs = []string{ocr.ThaiEnglish, ocr.Every}
	s.files, s.work, s.status, s.answer = ocr.Files, s.read, s.view, s.writeText
	s.again = func(pack string) string {
		if pack != ocr.Every {
			return "0"
		}
		return `t.status='done' AND t.model LIKE '` + pictureModel + `%' AND t.model<>'` + textReaders + `'`
	}
	s.fail = func(ctx context.Context, id int64, model, problem string) error {
		// Read again and failed: the text from before is better than none.
		res, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_picture_texts SET model=? WHERE download_id=? AND status=? AND text<>''`, model, id, speechDone)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		return s.store(ctx, id, speechFailed, model, nil, problem)
	}
	return s
}

func (s *pictureTextService) read(ctx context.Context, state pictureState, file *pictureJob) error {
	if lines := s.sameFile(ctx, state, file); lines != nil {
		return s.store(ctx, file.id, speechDone, state.model(), lines, "")
	}
	path, err := s.app.speech.source(ctx, &file.speechFile)
	if err != nil {
		return err
	}
	// Transcribing already takes its half of the processor.
	if s.app.speech.busy() {
		s.local.Use(1)
	} else {
		s.local.Use(0)
	}
	lines := []pictureLine{}
	if file.kind == "video" || file.kind == "gif" {
		ffmpeg := s.ffmpeg()
		if ffmpeg == "" {
			return errors.New("ffmpeg is not installed on the server")
		}
		length, err := seekbar.ProbeDuration(ctx, path)
		if err != nil {
			length = 0 // unknown; ffmpeg decides whether the file is readable
		}
		shown, err := s.reader.Video(ctx, state.Pack, ffmpeg, path, length, func(second float64) {
			if length > 0 {
				s.progress(file.id, min(99, int(second*100/length)))
			}
		})
		if err != nil && !errors.Is(err, frames.ErrNoPicture) {
			return err
		}
		for _, l := range shown {
			lines = append(lines, pictureLine{Text: l.Text, Start: &l.Start, End: &l.End, also: l.Also})
		}
		return s.store(ctx, file.id, speechDone, state.model(), lines, "")
	}
	img, err := openPicture(ctx, path, s.ffmpeg())
	if err != nil {
		return err
	}
	found, w, h, err := s.reader.Read(ctx, state.Pack, img)
	if err != nil {
		return err
	}
	for _, l := range found {
		line := pictureLine{Text: l.Text, also: l.Also}
		for _, p := range l.Box {
			line.Box = append(line.Box, thousandths(p.X, w), thousandths(p.Y, h))
		}
		lines = append(lines, line)
	}
	return s.store(ctx, file.id, speechDone, state.model(), lines, "")
}

func thousandths(at float64, of int) int {
	return min(1000, max(0, int(math.Round(at*1000/float64(of)))))
}

// sameFile finds the text of a file with the same content.
func (s *pictureTextService) sameFile(ctx context.Context, state pictureState, file *pictureJob) []pictureLine {
	if file.hash == "" || file.asked {
		return nil
	}
	var raw string
	var lines []pictureLine
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT t.lines FROM downloads d JOIN tgdl_picture_texts t ON t.download_id=d.id
		WHERE d.file_hash=? AND d.id<>? AND t.status=? AND t.model=? LIMIT 1`, file.hash, file.id, speechDone, state.model()).Scan(&raw)
	if err != nil || json.Unmarshal([]byte(raw), &lines) != nil {
		return nil
	}
	return lines
}

// openPicture decodes a picture the way it is looked at. What Go cannot read
// goes through ffmpeg.
func openPicture(ctx context.Context, path, ffmpeg string) (image.Image, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the library
	if err != nil {
		return nil, errSpeechMissing
	}
	defer f.Close()
	size, format, err := image.DecodeConfig(f)
	if err == nil {
		if float64(size.Width)*float64(size.Height) > pictureMost {
			return nil, errors.New("the picture is too large")
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		img, _, err := image.Decode(bufio.NewReader(f))
		if err != nil {
			return nil, err
		}
		if format == "jpeg" {
			head := make([]byte, 1<<17)
			n, _ := f.ReadAt(head, 0)
			img = upright(img, exifTurn(head[:n]))
		}
		return img, nil
	}
	if ffmpeg == "" {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-nostdin", "-i", path, "-frames:v", "1", "-vf", "scale=w='min(4000,iw)':h=-2", "-c:v", "bmp", "-pix_fmt", "bgr24", "-f", "image2pipe", "pipe:1") // #nosec G204 -- the operator's ffmpeg, a path as one argument
	img, err := decodeOutput(cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return img, err
}

// decodeOutput is the picture ffmpeg writes.
func decodeOutput(cmd *exec.Cmd) (image.Image, error) {
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := seekbar.RunLowPriority(cmd); err != nil {
		return nil, fmt.Errorf("ffmpeg: %s", truncateRunes(strings.TrimSpace(problem.String()), 300))
	}
	img, _, err := image.Decode(&out)
	return img, err
}

// exifTurn is the orientation a camera wrote into a JPEG, 1 when it did not.
func exifTurn(head []byte) int {
	at := bytes.Index(head, []byte("Exif\x00\x00"))
	if at < 0 || len(head) < at+14 {
		return 1
	}
	tiff := head[at+6:]
	var order binary.ByteOrder = binary.LittleEndian
	if tiff[0] == 'M' {
		order = binary.BigEndian
	}
	from := int(order.Uint32(tiff[4:]))
	if from < 8 || from+2 > len(tiff) {
		return 1
	}
	for i := range int(order.Uint16(tiff[from:])) {
		entry := from + 2 + 12*i
		if entry+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if v := int(order.Uint16(tiff[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

// upright turns and mirrors a picture as its orientation says.
func upright(img image.Image, turn int) image.Image {
	if turn == 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if turn >= 5 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			from := [9][2]int{{}, {}, {w - 1 - x, y}, {w - 1 - x, h - 1 - y}, {x, h - 1 - y}, {y, x}, {y, h - 1 - x}, {w - 1 - y, h - 1 - x}, {w - 1 - y, x}}[turn]
			out.Set(x, y, img.At(b.Min.X+from[0], b.Min.Y+from[1]))
		}
	}
	return out
}

func (s *pictureTextService) store(ctx context.Context, id int64, status, model string, lines []pictureLine, problem string) error {
	if lines == nil {
		lines = []pictureLine{}
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	var text, folded []string
	for _, line := range lines {
		for _, t := range []string{line.Text, line.also} {
			if t != "" {
				text, folded = append(text, t), append(folded, ocr.Fold(t))
			}
		}
	}
	// The date of the message where it is known, as for transcripts. No row
	// when the file was deleted meanwhile.
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_picture_texts(download_id,status,date,text,folded,lines,model,error,updated_at)
		SELECT d.id,?,COALESCE((SELECT m.date FROM tgdl_chat_messages m WHERE m.group_id=d.group_id AND m.message_id=d.message_id AND m.date>0),NULLIF(d.posted_at,0),CAST(strftime('%s',d.created_at) AS INTEGER),0),?,?,?,?,?,?
		FROM downloads d WHERE d.id=?
		ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,date=excluded.date,text=excluded.text,folded=excluded.folded,lines=excluded.lines,model=excluded.model,error=excluded.error,updated_at=excluded.updated_at`,
		status, strings.Join(text, "\n"), strings.Join(folded, "\n"), string(raw), model, truncateRunes(problem, 500), time.Now().UnixMilli(), id)
	if err == nil {
		s.app.hub.Broadcast(ws.Event{Type: "picture_text", Flat: true, Payload: map[string]any{"downloadId": id, "status": status}, Roles: []string{"admin"}})
		poke(s.app.automations.wake)
	}
	return err
}
