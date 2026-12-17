package engine

import (
	"context"
	"testing"
)

func TestRequeueFailedTxOnlyTouchesFailedRowsWithABody(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, id := range []int{10, 11, 12, 13} {
		if _, _, err := enqueueWork(ctx, s.writer, "one", Target{}, testMessage(id, 0, int64(id)), id, "live"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.writer.Exec(`UPDATE tgdl_work SET status='failed',attempts=3,retry_at=99,error='boom' WHERE message_id=10;
		UPDATE tgdl_work SET status='completed',body=X'' WHERE message_id=11;
		UPDATE tgdl_work SET status='failed',body=X'' WHERE message_id=12;
		INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,source_pts,identity,media_type,file_name,file_size,body,created_at,updated_at,origin,status)
		SELECT account_id,'-100other',group_name,10,version,source_pts,identity,media_type,file_name,file_size,body,created_at,updated_at,origin,'failed' FROM tgdl_work WHERE message_id=13`); err != nil {
		t.Fatal(err)
	}
	var group string
	if err := s.reader.QueryRow(`SELECT group_id FROM tgdl_work WHERE message_id=10 AND group_id<>'-100other'`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for id, want := range map[int64]bool{10: true, 11: false, 12: true, 13: false, 99: false} {
		if got, err := FailedTx(ctx, tx, group, id); err != nil || got != want {
			t.Fatalf("FailedTx(%d)=%t %v want %t", id, got, err, want)
		}
	}
	n, err := RequeueFailedTx(ctx, tx, group)
	if err != nil || n != 1 {
		t.Fatalf("requeued=%d %v", n, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var status, origin string
	var attempts, retryAt int
	var detail any
	if err = s.reader.QueryRow(`SELECT status,origin,attempts,retry_at,error FROM tgdl_work WHERE group_id=? AND message_id=10`, group).Scan(&status, &origin, &attempts, &retryAt, &detail); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || origin != "history" || attempts != 0 || retryAt != 0 || detail != nil {
		t.Fatalf("requeued row status=%s origin=%s attempts=%d retry=%d error=%v", status, origin, attempts, retryAt, detail)
	}
	for _, check := range []struct {
		group string
		id    int
		want  string
	}{{group, 11, "completed"}, {group, 12, "failed"}, {"-100other", 10, "failed"}} {
		if err = s.reader.QueryRow(`SELECT status FROM tgdl_work WHERE group_id=? AND message_id=?`, check.group, check.id).Scan(&status); err != nil || status != check.want {
			t.Fatalf("%s/%d status=%s %v want %s", check.group, check.id, status, err, check.want)
		}
	}
}
