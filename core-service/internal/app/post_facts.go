package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// What a file's Telegram post says: when it was posted and its words, for
// sorting and searching the library. New files get them as they download;
// every message that passes by (live, edited, read by a backfill) keeps them
// up to date; the post reader asks Telegram for those of older files.

const (
	postBatch      = 100  // messages in one request, Telegram's limit
	postChunk      = 5000 // rows in one write
	postRunBatches = 20   // requests before the session is given back

	// A post gets most of its reactions in its first days: they are read once
	// more when it is this old, and then left alone.
	postSettles = 48 * time.Hour
	postRecount = 6 * time.Hour // posts that settle in this time share a request
)

var (
	postPause     = 3 * time.Second
	postIdle      = time.Minute
	postRetryChat = 24 * time.Hour
)

// undatedWhere: files with a real message whose post was never read.
const undatedWhere = `posted_at IS NULL AND message_id>0 AND message_id<4294967296`

// dueWhere: files whose post was never read, or was too young then to say how
// it was received. The first part is the index's own condition.
const dueWhere = `(counted_at IS NULL OR counted_at<posted_at+172800) AND (counted_at IS NULL OR posted_at<?) AND message_id>0 AND message_id<4294967296`

func settledBefore() int64 {
	return time.Now().Truncate(postRecount).Add(-postSettles).Unix()
}

// postReactions counts the people who reacted. Stars are paid by the dozen
// and would drown them.
func postReactions(m *tg.Message) int {
	count := 0
	reactions, _ := m.GetReactions()
	for _, r := range reactions.Results {
		if _, paid := r.Reaction.(*tg.ReactionPaid); !paid {
			count += r.Count
		}
	}
	return count
}

func (a *App) postOf(groupID string, message *tg.Message) download.Post {
	text, from := a.albums.caption(groupID, message)
	return download.Post{Date: message.Date, AlbumID: message.GroupedID, Caption: text, CaptionID: int64(from), Reactions: a.albums.likes(groupID, message), Views: message.Views}
}

// recordPosts writes what these messages say to the files that came from
// them. Errors are logged, never returned: this must not stop downloads.
func (a *App) recordPosts(ctx context.Context, list []tg.MessageClass) {
	groups := map[string][]*tg.Message{}
	for _, raw := range list {
		// A message without media has no file.
		if m, ok := raw.(*tg.Message); ok && m.Media != nil && m.ID > 0 {
			if groupID, _ := peerGroupID(m.PeerID); groupID != "" {
				groups[groupID] = append(groups[groupID], m)
			}
		}
	}
	for groupID, messages := range groups {
		if err := a.recordGroupPosts(ctx, groupID, messages); err != nil && ctx.Err() == nil {
			a.logf("post dates: %v", err)
		}
	}
}

func (a *App) recordGroupPosts(ctx context.Context, groupID string, messages []*tg.Message) error {
	ids, albums := []any{groupID}, []any{groupID}
	for _, m := range messages {
		ids = append(ids, m.ID)
		if m.GroupedID != 0 {
			albums = append(albums, m.GroupedID)
		}
	}
	marks := func(args []any) string { return strings.TrimSuffix(strings.Repeat("?,", len(args)-1), ",") }
	query, args := `SELECT EXISTS(SELECT 1 FROM downloads WHERE group_id=? AND message_id IN (`+marks(ids)+`))`, ids
	if len(albums) > 1 {
		query += ` OR EXISTS(SELECT 1 FROM downloads WHERE group_id=? AND album_id IN (` + marks(albums) + `))`
		args = append(args, albums...)
	}
	var known bool
	if err := a.db.Reader.QueryRowContext(ctx, query, args...).Scan(&known); err != nil || !known {
		return err
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range messages {
		if _, err := tx.ExecContext(ctx, `UPDATE downloads SET posted_at=?, album_id=? WHERE group_id=? AND message_id=? AND (posted_at IS NOT ? OR album_id IS NOT ?)`,
			m.Date, nullNum(m.GroupedID), groupID, m.ID, m.Date, nullNum(m.GroupedID)); err != nil {
			return err
		}
	}
	now := time.Now().Unix()
	liked := map[int64]int{}
	for _, m := range messages {
		if _, err := tx.ExecContext(ctx, `UPDATE downloads SET reactions=CASE WHEN album_id IS NULL THEN ?1 ELSE MAX(COALESCE(reactions,0),?1) END, views=?2, counted_at=?3
			WHERE group_id=?4 AND message_id=?5 AND (reactions IS NOT ?1 OR views IS NOT ?2 OR counted_at IS NULL OR counted_at<posted_at+172800)`,
			postReactions(m), m.Views, now, groupID, m.ID); err != nil {
			return err
		}
		if m.GroupedID != 0 {
			liked[m.GroupedID] = max(liked[m.GroupedID], postReactions(m))
		}
	}
	for album, most := range liked {
		if _, err := tx.ExecContext(ctx, `UPDATE downloads SET reactions=?1 WHERE group_id=?2 AND album_id=?3 AND reactions<?1`, most, groupID, album); err != nil {
			return err
		}
	}
	for _, m := range messages {
		if m.Message == "" {
			// Its words were removed.
			_, err = tx.ExecContext(ctx, `UPDATE downloads SET caption=NULL, caption_id=NULL WHERE group_id=? AND caption_id=? AND (message_id=? OR album_id=?)`,
				groupID, m.ID, m.ID, nullNum(m.GroupedID))
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE downloads SET caption=?, caption_id=? WHERE group_id=? AND (message_id=? OR (album_id=? AND (caption_id IS NULL OR caption_id=?)))
				AND (caption IS NOT ? OR caption_id IS NOT ?)`,
				m.Message, m.ID, groupID, m.ID, nullNum(m.GroupedID), m.ID, m.Message, m.ID)
		}
		if err != nil {
			return err
		}
	}
	for _, m := range messages {
		if m.GroupedID != 0 && m.Message == "" {
			if err := download.ShareAlbumCaption(ctx, tx, groupID, m.GroupedID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// postsFromArchive fills in the files of chats whose messages are archived.
func (a *App) postsFromArchive(ctx context.Context) error {
	var last int64
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM downloads WHERE `+undatedWhere+` AND EXISTS(SELECT 1 FROM tgdl_chat_messages)`).Scan(&last); err != nil {
		return err
	}
	for from := int64(0); from < last; from += postChunk {
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET posted_at=m.date, album_id=m.grouped_id, caption=NULLIF(m.text,''), caption_id=CASE WHEN m.text<>'' THEN m.message_id END
			FROM tgdl_chat_messages m WHERE m.group_id=downloads.group_id AND m.message_id=downloads.message_id AND m.date>0
			AND downloads.id>? AND downloads.id<=? AND downloads.posted_at IS NULL`, from, from+postChunk); err != nil {
			return err
		}
	}
	for from := int64(0); from < last; from += postChunk {
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET caption=s.text, caption_id=s.message_id
			FROM (SELECT d.id, m.text, MIN(m.message_id) AS message_id FROM downloads d JOIN tgdl_chat_messages m
				ON m.group_id=d.group_id AND m.message_id BETWEEN d.message_id-9 AND d.message_id+9 AND m.grouped_id=d.album_id AND m.text<>''
				WHERE d.id>? AND d.id<=? AND d.album_id IS NOT NULL AND d.caption_id IS NULL GROUP BY d.id) s
			WHERE downloads.id=s.id`, from, from+postChunk); err != nil {
			return err
		}
	}
	return nil
}

// runPostReader asks Telegram, slowly, for the posts of files downloaded
// before their dates and reactions were kept, and once more for new ones when
// people had the time to react. It uses connected accounts only and never
// connects one itself.
func (a *App) runPostReader(ctx context.Context) {
	if err := a.postsFromArchive(ctx); err != nil && ctx.Err() == nil {
		a.logf("post dates: %v", err)
	}
	skip := map[string]time.Time{}
	timer := time.NewTimer(postPause)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		timer.Reset(a.readPosts(ctx, skip))
	}
}

// readPosts reads part of one chat and returns how long to wait.
func (a *App) readPosts(ctx context.Context, skip map[string]time.Time) time.Duration {
	if a.monitor.RequireRunning() != nil || a.purgePending() {
		return postIdle
	}
	groupID, err := a.nextDueChat(ctx, skip)
	if err != nil || groupID == "" {
		return postIdle
	}
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return postIdle
	}
	defer a.startHistoryDrain(false)
	for _, accountID := range postAccounts(cfg, groupID) {
		err = a.readChatPosts(ctx, accountID, groupID)
		if err == nil {
			return postPause
		}
		if ctx.Err() != nil || a.monitor.RequireRunning() != nil {
			return postIdle
		}
		if wait, flood := tgerr.AsFloodWait(err); flood {
			return max(wait, 0) + postIdle
		}
		if telegram.Transient(err) || errors.Is(err, context.DeadlineExceeded) {
			return postIdle
		}
	}
	// No account can read this chat now; the rest go on without it.
	skip[groupID] = time.Now().Add(postRetryChat)
	return postPause
}

func (a *App) nextDueChat(ctx context.Context, skip map[string]time.Time) (string, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT DISTINCT group_id FROM downloads WHERE `+dueWhere, settledBefore())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		if !strings.HasPrefix(id, "unknown:") && time.Now().After(skip[id]) {
			return id, nil
		}
	}
	return "", rows.Err()
}

// postAccounts: the accounts to try for a chat. Message numbers of channels
// and supergroups are the same for everyone; those of private chats and small
// groups differ per account, so only the chat's own account may read them.
func postAccounts(cfg map[string]any, groupID string) []string {
	own := toString(configuredGroups(cfg)[groupID]["monitorAccount"])
	if own == "" {
		own = soleAccountID(cfg)
	}
	list, _ := cfg["accounts"].([]any)
	var out []string
	if own != "" || len(list) == 0 {
		out = append(out, own) // "" is the first connected account
	}
	if strings.HasPrefix(groupID, "-100") && len(groupID) > 13 {
		for _, raw := range list {
			if account, ok := raw.(map[string]any); ok && account["disabled"] != true {
				if id := toString(account["id"]); id != "" && id != own {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func (a *App) readChatPosts(ctx context.Context, accountID, groupID string) error {
	session, err := a.monitor.OpenHistory(ctx, accountID)
	if err != nil {
		return err
	}
	defer session.Close()
	dialog, err := session.Resolve(groupID)
	if err != nil {
		return err
	}
	for range postRunBatches {
		ids, err := a.dueMessages(ctx, groupID)
		if err != nil || len(ids) == 0 {
			return err
		}
		messages, err := session.ReadMany(dialog, ids)
		if err != nil {
			return err
		}
		list := make([]tg.MessageClass, len(messages))
		for i, m := range messages {
			list[i] = m
		}
		a.recordPosts(ctx, list)
		// What did not come back is gone from Telegram; do not ask again.
		args := []any{time.Now().Unix(), groupID}
		for _, id := range ids {
			args = append(args, id)
		}
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET posted_at=COALESCE(posted_at,0), counted_at=? WHERE group_id=? AND (counted_at IS NULL OR counted_at<posted_at+172800) AND message_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...); err != nil {
			return err
		}
		if len(ids) < postBatch {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(postPause):
		}
	}
	return nil
}

func (a *App) dueMessages(ctx context.Context, groupID string) ([]int, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id FROM downloads WHERE group_id=? AND `+dueWhere+` ORDER BY message_id DESC LIMIT ?`, groupID, settledBefore(), postBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// handleUndatedCount says how many files still wait for their post date, and
// for its reactions.
func (a *App) handleUndatedCount(w http.ResponseWriter, r *http.Request) {
	var left, uncounted int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(CASE WHEN posted_at IS NULL THEN 1 END),COUNT(*) FROM downloads WHERE (counted_at IS NULL OR counted_at<posted_at+172800) AND counted_at IS NULL AND message_id>0 AND message_id<4294967296`).Scan(&left, &uncounted); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"left": left, "uncounted": uncounted, "reading": a.monitor.RequireRunning() == nil})
}

// postedOrder is the post's time, or the download's while that is unknown.
const postedOrder = `COALESCE(NULLIF(d.posted_at,0), CAST(strftime('%s', d.created_at) AS INTEGER))`

// librarySearchWhere finds files by their name, chat name and caption, by what
// is said in them and by the text they show. Every word has to be in one of
// them. Words of three or more characters use the
// trigram indexes. Scripts that write without spaces have no
// word starts for the name index to find, so those look inside names too.
func librarySearchWhere(q string, people []namedPerson) (string, []any) {
	var where strings.Builder
	var args []any
	for _, term := range searchTerms(q) {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"
		where.WriteString(` AND (d.id IN (SELECT rowid FROM downloads_fts WHERE downloads_fts MATCH ?)`)
		args = append(args, `"`+term+`"*`)
		if utf8.RuneCountInString(term) >= 3 {
			where.WriteString(` OR d.id IN (SELECT rowid FROM tgdl_captions_fts WHERE tgdl_captions_fts MATCH ?) OR d.id IN (SELECT rowid FROM tgdl_transcripts_fts WHERE tgdl_transcripts_fts MATCH ?)`)
			args = append(args, `"`+term+`"`, `"`+term+`"`)
		} else {
			where.WriteString(` OR d.caption LIKE ? ESCAPE '\'`)
			args = append(args, like)
		}
		shown, shownArgs := pictureTextMatch("d.id", term)
		where.WriteString(` OR ` + shown)
		args = append(args, shownArgs...)
		if len(term) != utf8.RuneCountInString(term) {
			where.WriteString(` OR d.file_name LIKE ? ESCAPE '\' OR d.group_name LIKE ? ESCAPE '\'`)
			args = append(args, like, like)
		}
		if ids := peopleLike(people, term); len(ids) > 0 {
			who, whoArgs := showing("d.id", ids)
			where.WriteString(` OR ` + who)
			args = append(args, whoArgs...)
		}
		where.WriteString(`)`)
	}
	return where.String(), args
}
