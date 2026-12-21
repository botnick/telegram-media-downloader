package engine

import (
	"context"
	"testing"
)

func TestWorkStoreCancelGroupAndRetryAllSkip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.writer.Exec(`INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,identity,media_type,file_name,file_size,body,created_at,updated_at,status) VALUES
		('a','-100','Done',1,1,'d:1','document','a',1,X'01',1,1,'pending'),
		('a','-100','Done',2,1,'d:2','document','b',1,X'01',1,1,'processing'),
		('a','-100','Done',3,1,'d:3','document','c',1,X'01',1,1,'failed'),
		('a','-200','Other',4,1,'d:4','document','d',1,X'01',1,1,'pending'),
		('a','-200','Other',5,1,'d:5','document','e',1,X'01',1,1,'failed')`); err != nil {
		t.Fatal(err)
	}
	n, running, err := s.CancelGroup(ctx, "-100", "done")
	if err != nil || n != 2 || len(running) != 1 {
		t.Fatalf("cancel n=%d running=%v err=%v", n, running, err)
	}
	retried, err := s.RetryAll(ctx, "-100")
	if err != nil || retried != 1 {
		t.Fatalf("retry-all skip: %d %v", retried, err)
	}
	status := func(id int) (st string) {
		if err := s.reader.QueryRow(`SELECT status FROM tgdl_work WHERE message_id=?`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return
	}
	if status(1) != "skipped" || status(2) != "skipped" || status(3) != "failed" || status(4) != "pending" || status(5) != "pending" {
		t.Fatalf("statuses %s %s %s %s %s", status(1), status(2), status(3), status(4), status(5))
	}
	// Without skips every failed row is retried, as before.
	if retried, err = s.RetryAll(ctx); err != nil || retried != 1 {
		t.Fatalf("retry-all: %d %v", retried, err)
	}
}
