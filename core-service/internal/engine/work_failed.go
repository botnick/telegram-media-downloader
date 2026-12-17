package engine

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Backfills recover failed downloads (#147). A normal backfill only adds
// messages it has not seen; these two helpers let it put a chat's failed
// downloads back in the queue without re-checking the completed ones.

// RequeueFailedTx returns every failed download of one chat that still has
// its message body to the pending queue, with fresh attempts. Live rows
// become history rows so a jobs-only pool (no live monitor) claims them and
// backfill backpressure counts them. It returns how many rows were requeued.
func RequeueFailedTx(ctx context.Context, tx *sql.Tx, groupID string) (int, error) {
	result, err := tx.ExecContext(ctx, `UPDATE tgdl_work SET status='pending',paused=0,claim_generation=NULL,attempts=0,retry_at=0,error=NULL,
		origin=CASE WHEN origin='live' THEN 'history' ELSE origin END,updated_at=?
		WHERE group_id=? AND status='failed' AND length(body)>0`, time.Now().UnixMilli(), groupID)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

// FailedTx reports whether the last download of one message failed.
func FailedTx(ctx context.Context, tx *sql.Tx, groupID string, messageID int64) (bool, error) {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM tgdl_work WHERE group_id=? AND message_id=?`, groupID, messageID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return status == "failed", err
}

// RetryFailed requeues one failed download that still has its message while
// the engine is stopped. Like RequeueFailedTx a live row becomes a history
// row, so the jobs-only pool started for manual work claims it.
func RetryFailed(ctx context.Context, db *sql.DB, groupID string, messageID int64) (bool, error) {
	result, err := db.ExecContext(ctx, `UPDATE tgdl_work SET status='pending',paused=0,claim_generation=NULL,attempts=0,retry_at=0,error=NULL,
		origin=CASE WHEN origin='live' THEN 'history' ELSE origin END,updated_at=?
		WHERE group_id=? AND message_id=? AND status='failed' AND length(body)>0`, time.Now().UnixMilli(), groupID, messageID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}
