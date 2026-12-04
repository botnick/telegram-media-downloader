package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// An entry moved to an archive location must never be fetched again just
// because its file is absent from the downloads folder (#127).
func TestLibraryNeverRedownloadsArchivedEntry(t *testing.T) {
	library, db := openTestLibrary(t, t.TempDir())
	if _, err := db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_name,file_path,file_size,file_type,archive_location,archive_path,archived_at)
		VALUES(7,'1',5,'a.jpg',NULL,11,'images','loc1','One/images/a.jpg',1)`); err != nil {
		t.Fatal(err)
	}
	client := clientFunc(func(context.Context, telegram.MediaIdentity, io.Writer) error {
		return errors.New("downloaded an archived file")
	})
	item := Item{GroupID: "1", GroupName: "One", MessageID: 5, Name: "a.jpg", Type: "photo", Identity: telegram.MediaIdentity{Kind: "photo", ID: "77", Size: 11}}
	record, err := library.Ingest(context.Background(), item, client)
	if err != nil || !record.Skipped || record.SkipReason != "archived" || record.ID != 7 {
		t.Fatalf("record=%+v err=%v", record, err)
	}
	var path any
	if err := db.Reader.QueryRow(`SELECT file_path FROM downloads WHERE id=7`).Scan(&path); err != nil || path != nil {
		t.Fatalf("archived entry changed: %v %v", path, err)
	}
}

// A file registered by an import (#129) carries the message's media
// identity and its hash, so a backfill reuses it instead of downloading.
func TestLibraryReusesImportedFile(t *testing.T) {
	dir := t.TempDir()
	library, db := openTestLibrary(t, dir)
	root := filepath.Join(dir, "downloads")
	content := []byte("imported-bytes")
	rel := ImportPath("One", "1", "video", "clip.mp4")
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(filepath.FromSlash(rel))), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	if _, err := db.Writer.Exec(`INSERT INTO downloads(id,group_id,group_name,message_id,file_name,file_size,file_type,file_path,status,file_hash,telegram_media_kind,telegram_media_id,telegram_media_size)
		VALUES(9,'1','One',5,'clip.mp4',?,'video',?,'completed',?,'document','88',?)`, len(content), rel, hex.EncodeToString(sum[:]), len(content)); err != nil {
		t.Fatal(err)
	}
	client := clientFunc(func(context.Context, telegram.MediaIdentity, io.Writer) error {
		return errors.New("downloaded an imported file")
	})
	item := Item{GroupID: "1", GroupName: "One", MessageID: 5, Name: "clip.mp4", Type: "video", Identity: telegram.MediaIdentity{Kind: "document", ID: "88", Size: int64(len(content))}}
	record, err := library.Ingest(context.Background(), item, client)
	if err != nil || record.Path != rel {
		t.Fatalf("record=%+v err=%v", record, err)
	}
}
