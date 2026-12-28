package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
)

// Small files beside the videos for Jellyfin, Kodi, Emby and players: an .nfo
// with title, caption, date and chat, and what is said as an .srt. A pass
// compares what should be there with what was written before
// (tgdl_info_files), so files that were renamed, archived, edited or deleted
// need no care elsewhere. Files somebody else put there or changed since are
// left alone.

const (
	infoFilesEvery = 10 * time.Minute
	infoFilesLook  = 20 * time.Second // at the switch
	infoTitleRunes = 120
)

func (a *App) runInfoFiles(ctx context.Context) {
	ticker := time.NewTicker(infoFilesLook)
	defer ticker.Stop()
	var was bool
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		on, err := a.infoFilesOn(ctx)
		if err != nil || a.purgePending() || on == was && time.Since(last) < infoFilesEvery {
			continue
		}
		if err := a.syncInfoFiles(ctx, on); err != nil {
			if ctx.Err() == nil {
				a.logf("info files: %v", err)
			}
		}
		was, last = on, time.Now()
	}
}

func (a *App) infoFilesOn(ctx context.Context) (bool, error) {
	config, err := a.config.Load(ctx)
	if err != nil {
		return false, err
	}
	dl, _ := config["download"].(map[string]any)
	return dl["infoFiles"] == true, nil
}

type infoKey struct{ location, path string }

type infoVideo struct {
	id, message, posted                       int64
	path, location, chat, chatName, topicName string
	caption                                   string
	spoken                                    int64 // when the transcript was made, 0 without one
	language                                  string
}

// syncInfoFiles writes what is missing or out of date, and removes what no
// longer belongs to a video; all of it when switched off.
func (a *App) syncInfoFiles(ctx context.Context, on bool) error {
	written := map[infoKey]string{}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT location,path,signature FROM tgdl_info_files`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key infoKey
		var signature string
		if err := rows.Scan(&key.location, &key.path, &signature); err != nil {
			rows.Close()
			return err
		}
		written[key] = signature
	}
	rows.Close()
	if err := rows.Err(); err != nil || !on && len(written) == 0 {
		return err
	}

	roots := map[string]*os.Root{}
	defer func() {
		for _, root := range roots {
			if root != nil {
				_ = root.Close()
			}
		}
	}()
	open := func(location string) *os.Root {
		root, known := roots[location]
		if known {
			return root
		}
		folder := a.downloadsDir
		if location != "" {
			l, err := a.archiveLocation(ctx, location)
			if err != nil || !archiveLocationOnline(l) {
				roots[location] = nil
				return nil
			}
			folder = l.Path
		}
		root, err := os.OpenRoot(folder)
		if err != nil {
			root = nil
		}
		roots[location] = root
		return root
	}

	wanted := map[infoKey]bool{}
	if on {
		videos, err := a.infoVideos(ctx)
		if err != nil {
			return err
		}
		for _, v := range videos {
			if err := ctx.Err(); err != nil {
				return err
			}
			stem := strings.TrimSuffix(v.path, path.Ext(v.path))
			put := func(name, signature string, content func() ([]byte, error)) error {
				key := infoKey{v.location, name}
				if wanted[key] {
					return nil // two videos with the same name: the first has it
				}
				wanted[key] = true
				before, ours := written[key]
				if made, _, _ := strings.Cut(before, "/"); ours && made == signature {
					return nil
				}
				root := open(v.location)
				if root == nil {
					return nil
				}
				if info, err := root.Stat(filepath.FromSlash(v.path)); err != nil || !info.Mode().IsRegular() {
					return nil // later, when the video is there
				}
				if ours && infoFileChanged(root, name, before) {
					return a.forgetInfoFile(ctx, key)
				}
				raw, err := content()
				if err != nil || raw == nil {
					return err
				}
				if err := writeInfoFile(root, name, raw, ours); err != nil {
					if errors.Is(err, fs.ErrExist) {
						return nil
					}
					return fmt.Errorf("%s: %w", name, err)
				}
				_, err = a.db.Writer.ExecContext(context.WithoutCancel(ctx), `INSERT INTO tgdl_info_files(location,path,signature) VALUES(?,?,?) ON CONFLICT(location,path) DO UPDATE SET signature=excluded.signature`, v.location, name, signature+"/"+infoSum(raw))
				return err
			}
			nfo := infoNFO(v)
			if err := put(stem+".nfo", infoSum(nfo), func() ([]byte, error) { return nfo, nil }); err != nil {
				a.logf("info files: %v", err)
				continue // a full or read-only disk is no reason to skip the rest
			}
			if v.spoken == 0 {
				continue
			}
			name := stem + ".srt"
			if infoLanguage.MatchString(v.language) {
				name = stem + "." + v.language + ".srt"
			}
			if err := put(name, fmt.Sprintf("%d-%d", v.id, v.spoken), func() ([]byte, error) { return a.infoSubtitles(ctx, v.id) }); err != nil {
				a.logf("info files: %v", err)
			}
		}
	}

	for key, signature := range written {
		if wanted[key] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if key.location != "" {
			if _, err := a.archiveLocation(ctx, key.location); errors.Is(err, errArchiveLocationUnknown) {
				if err := a.forgetInfoFile(ctx, key); err != nil {
					return err
				}
				continue
			}
		}
		root := open(key.location)
		if root == nil {
			continue // when it is back
		}
		if infoFileChanged(root, key.path, signature) {
			if err := a.forgetInfoFile(ctx, key); err != nil {
				return err
			}
			continue
		}
		if err := root.Remove(filepath.FromSlash(key.path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.logf("info files: %v", err)
			continue
		}
		// Perhaps the videos left and only this kept their folder.
		for dir := path.Dir(key.path); dir != "."; dir = path.Dir(dir) {
			if root.Remove(filepath.FromSlash(dir)) != nil {
				break
			}
		}
		if err := a.forgetInfoFile(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

func infoSum(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:12])
}

// infoFileChanged says whether somebody else wrote to a file of ours, whose
// signature ends with the sum of what we wrote.
func infoFileChanged(root *os.Root, name, signature string) bool {
	name = filepath.FromSlash(name)
	info, err := root.Lstat(name)
	if err != nil {
		return false // gone, or not to be read now
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return true
	}
	raw, err := root.ReadFile(name)
	return err == nil && !strings.HasSuffix(signature, "/"+infoSum(raw))
}

func (a *App) forgetInfoFile(ctx context.Context, key infoKey) error {
	_, err := a.db.Writer.ExecContext(ctx, `DELETE FROM tgdl_info_files WHERE location=? AND path=?`, key.location, key.path)
	return err
}

// withoutInfoFiles leaves out what was written here, when somebody imports from
// the folder of the downloads itself.
func (a *App) withoutInfoFiles(ctx context.Context, folder string, files []importFile) ([]importFile, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT path FROM tgdl_info_files WHERE location=''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ours := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		ours[filepath.Join(a.downloadsDir, filepath.FromSlash(name))] = true
	}
	if err := rows.Err(); err != nil || len(ours) == 0 {
		return files, err
	}
	return slices.DeleteFunc(files, func(f importFile) bool { return ours[filepath.Join(folder, filepath.FromSlash(f.Rel))] }), nil
}

func (a *App) infoVideos(ctx context.Context) ([]infoVideo, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT d.id, d.message_id, COALESCE(NULLIF(d.posted_at,0), CAST(strftime('%s', d.created_at) AS INTEGER), 0),
			COALESCE(NULLIF(d.file_path,''),d.archive_path,''), CASE WHEN COALESCE(d.file_path,'')='' THEN COALESCE(d.archive_location,'') ELSE '' END,
			d.group_id, COALESCE(d.group_name,''), COALESCE(d.topic_name,''), COALESCE(d.caption,''),
			COALESCE(t.updated_at,0), COALESCE(t.language,'')
		FROM downloads d LEFT JOIN tgdl_transcripts t ON t.download_id=d.id AND t.status=? AND t.text<>''
		WHERE d.file_type='video' AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL)
		AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\' ORDER BY d.id`, speechDone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []infoVideo
	for rows.Next() {
		var v infoVideo
		if err := rows.Scan(&v.id, &v.message, &v.posted, &v.path, &v.location, &v.chat, &v.chatName, &v.topicName, &v.caption, &v.spoken, &v.language); err != nil {
			return nil, err
		}
		v.path = strings.ReplaceAll(v.path, "\\", "/")
		for strings.HasPrefix(v.path, "data/downloads/") {
			v.path = strings.TrimPrefix(v.path, "data/downloads/")
		}
		if ext := strings.ToLower(path.Ext(v.path)); ext == ".nfo" || ext == ".srt" {
			continue // found on the disk and taken for videos
		}
		if name, err := mediaName(v.path); err == nil {
			v.path = filepath.ToSlash(name)
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

var infoLanguage = regexp.MustCompile(`^[a-z]{2,3}$`)

// infoNFO is the format Kodi made and the others read. lockdata keeps
// Jellyfin and Emby from taking the video for some film they know.
func infoNFO(v infoVideo) []byte {
	type unique struct {
		Type    string `xml:"type,attr"`
		Default bool   `xml:"default,attr"`
		ID      string `xml:",chardata"`
	}
	movie := struct {
		XMLName   xml.Name `xml:"movie"`
		Title     string   `xml:"title"`
		Plot      string   `xml:"plot,omitempty"`
		Premiered string   `xml:"premiered,omitempty"`
		Year      int      `xml:"year,omitempty"`
		DateAdded string   `xml:"dateadded,omitempty"`
		Studio    string   `xml:"studio,omitempty"`
		Genre     string   `xml:"genre,omitempty"`
		Tags      []string `xml:"tag"`
		ID        unique   `xml:"uniqueid"`
		Lock      bool     `xml:"lockdata"`
	}{
		Plot: strings.TrimSpace(v.caption), Studio: v.chatName, Genre: v.topicName, Tags: hashtags(v.caption),
		ID: unique{"telegram", true, fmt.Sprintf("%s/%d", v.chat, v.message)}, Lock: true,
	}
	for line := range strings.Lines(movie.Plot) {
		// A line of nothing but hashtags or a link is no title.
		words := strings.Fields(line)
		for _, word := range words {
			if !strings.HasPrefix(word, "#") && !strings.Contains(word, "://") {
				movie.Title = truncateRunes(strings.Join(words, " "), infoTitleRunes)
				break
			}
		}
		if movie.Title != "" {
			break
		}
	}
	if movie.Title == "" {
		movie.Title = strings.TrimSuffix(path.Base(v.path), path.Ext(v.path))
	}
	if v.posted > 0 {
		at := time.Unix(v.posted, 0)
		movie.Premiered, movie.Year, movie.DateAdded = at.Format(time.DateOnly), at.Year(), at.Format(time.DateTime)
	}
	raw, err := xml.MarshalIndent(movie, "", "  ")
	if err != nil { // no such value in it
		panic(err)
	}
	return []byte(xml.Header + string(raw) + "\n")
}

func (a *App) infoSubtitles(ctx context.Context, id int64) ([]byte, error) {
	var raw string
	err := a.db.Reader.QueryRowContext(ctx, `SELECT segments FROM tgdl_transcripts WHERE download_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var segments []asr.Segment
	if err := json.Unmarshal([]byte(raw), &segments); err != nil {
		return nil, err
	}
	stamp := func(ms int64) string {
		return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
	}
	var out strings.Builder
	n := 0
	for _, s := range segments {
		if s.End <= s.Start {
			continue // an engine that gives no times
		}
		n++
		fmt.Fprintf(&out, "%d\n%s --> %s\n%s\n\n", n, stamp(s.Start), stamp(s.End), strings.TrimSpace(s.Text))
	}
	if n == 0 {
		return nil, nil
	}
	return []byte(out.String()), nil
}

// writeInfoFile never replaces a file that is not ours.
func writeInfoFile(root *os.Root, name string, content []byte, ours bool) error {
	name = filepath.FromSlash(name)
	if !ours {
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, err = f.Write(content)
		if closed := f.Close(); err == nil {
			err = closed
		}
		if err != nil {
			_ = root.Remove(name)
		}
		return err
	}
	temp := name + ".part"
	if err := root.WriteFile(temp, content, 0o644); err != nil {
		_ = root.Remove(temp)
		return err
	}
	if err := root.Rename(temp, name); err != nil {
		_ = root.Remove(temp)
		return err
	}
	return nil
}
