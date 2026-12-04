package download

import (
	"context"
	"errors"
	"io"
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
