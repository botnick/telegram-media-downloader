package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Posts that were deleted on Telegram while their files are here. The mark
// (downloads.gone_at) is for every chat, with or without rescue mode or the
// message archive; it never deletes or keeps anything by itself.

const (
	goneQuiet = 30 * time.Second // deletions often come in several updates
	goneMost  = 5 * time.Minute
)

// markGone notes when the posts of downloaded files were deleted. Channel IDs
// are global. Other message IDs are numbered per account and the update does
// not name the chat, so only a file known to come from that account counts.
func (a *App) markGone(ctx context.Context, account string, channel int64, ids []int) error {
	raw, err := json.Marshal(ids)
	if err != nil || len(ids) == 0 {
		return err
	}
	where := `gone_at IS NULL AND message_id>0 AND message_id IN (SELECT value FROM json_each(?))`
	args := []any{string(raw)}
	if channel > 0 {
		where += ` AND group_id IN (?,?)`
		args = append(args, strconv.FormatInt(channel, 10), strconv.FormatInt(-1000000000000-channel, 10))
	} else {
		where += ` AND group_id NOT LIKE '-100%' AND (
			EXISTS(SELECT 1 FROM tgdl_chat_messages m WHERE m.group_id=downloads.group_id AND m.message_id=downloads.message_id AND m.channel_id=0 AND m.account_id=?)
			OR EXISTS(SELECT 1 FROM tgdl_rescue_messages r WHERE r.group_id=downloads.group_id AND r.message_id=downloads.message_id AND r.channel_id=0 AND r.account_id=?)
			OR (EXISTS(SELECT 1 FROM tgdl_work w WHERE w.group_id=downloads.group_id AND w.message_id=downloads.message_id AND w.account_id=?)
				AND (group_id LIKE '-%' OR EXISTS(SELECT 1 FROM tgdl_user_peers p WHERE p.account_id=? AND p.user_id=CAST(downloads.group_id AS INTEGER)))))`
		args = append(args, account, account, account, account)
	}
	// Every chat of the account reports its deletions; most are not ours.
	var ours bool
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM downloads WHERE `+where+`)`, args...).Scan(&ours); err != nil || !ours {
		return err
	}
	_, err = a.db.Writer.ExecContext(ctx, `UPDATE downloads SET gone_at=? WHERE `+where, append([]any{time.Now().UnixMilli()}, args...)...)
	return err
}

// describeGone adds when the post was deleted to the files of a page.
func describeGone(ctx context.Context, tx *sql.Tx, files []map[string]any) error {
	byID := map[int64]map[string]any{}
	ids := []int64{}
	for _, f := range files {
		if id, ok := f["id"].(int64); ok && f["peer_id"] == "self" {
			byID[id] = f
			ids = append(ids, id)
		}
	}
	list, _ := json.Marshal(ids)
	rows, err := tx.QueryContext(ctx, `SELECT id,gone_at FROM downloads WHERE gone_at IS NOT NULL AND id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return err
		}
		byID[id]["goneAt"] = at
	}
	return rows.Err()
}

// goneAlbum is the card of these files on the Albums page, nil without any.
func (a *App) goneAlbum(ctx context.Context) (map[string]any, error) {
	var count int64
	var cover sql.NullInt64
	err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*),(SELECT id FROM downloads WHERE gone_at IS NOT NULL ORDER BY file_type IN ('photo','video') DESC, gone_at DESC, id DESC LIMIT 1)
		FROM downloads WHERE gone_at IS NOT NULL`).Scan(&count, &cover)
	if err != nil || count == 0 {
		return nil, err
	}
	return map[string]any{"count": count, "cover": nullableInt(cover)}, nil
}

// checkGone tells about deleted posts once a wave of deletions is over.
func (s *alertService) checkGone(ctx context.Context) error {
	s.mu.Lock()
	wants, since := s.wantsLocked("gone"), s.state.GoneSeen
	s.mu.Unlock()
	now := s.now()
	if !wants || since == 0 {
		// From the moment it is switched on; until then stay up to date.
		s.mu.Lock()
		defer s.mu.Unlock()
		if !wants && since == 0 {
			return nil
		}
		s.state.GoneSeen = 0
		if wants {
			s.state.GoneSeen = now.UnixMilli()
		}
		return s.saveLocked(ctx)
	}
	db := s.app.db.Reader
	var count int64
	var first, last sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),MIN(gone_at),MAX(gone_at) FROM downloads WHERE gone_at>?`, since).Scan(&count, &first, &last); err != nil || count == 0 {
		return err
	}
	if now.Sub(time.UnixMilli(last.Int64)) < goneQuiet && now.Sub(time.UnixMilli(first.Int64)) < goneMost {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(NULLIF(MAX(group_name),''),group_id),COUNT(*) AS n FROM downloads WHERE gone_at>? AND gone_at<=? GROUP BY group_id ORDER BY n DESC,group_id LIMIT 6`, since, last.Int64)
	if err != nil {
		return err
	}
	defer rows.Close()
	var chats []hookChat
	for rows.Next() {
		var c hookChat
		if err := rows.Scan(&c.name, &c.count); err != nil {
			return err
		}
		chats = append(chats, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.GoneSeen = last.Int64
	s.tellLocked(ctx, "gone", "gone", false, func(lang string) string {
		lines := []string{alertText(lang, "gone", "count", strconv.FormatInt(count, 10))}
		for i, c := range chats {
			if i == 5 {
				lines = append(lines, "…")
				break
			}
			lines = append(lines, alertText(lang, "daily_chat", "name", truncateRunes(c.name, 60), "count", strconv.FormatInt(c.count, 10)))
		}
		return strings.Join(lines, "\n")
	})
	return s.saveLocked(ctx)
}
