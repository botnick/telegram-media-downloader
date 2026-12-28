package app

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// Several servers with the same chats (#159): what one has need not be
// downloaded by the others, and one that is away can be stood in for. Both are
// off until somebody switches them on (config.cluster).

// clusterCatchUp is how long downloads wait for that after a start.
const clusterCatchUp = 90 * time.Second

func clusterSettings(cfg map[string]any) (skipOwned bool, standIn time.Duration) {
	c, _ := cfg["cluster"].(map[string]any)
	return c["skipOwned"] == true, time.Duration(number(c["standInHours"], 0) * float64(time.Hour))
}

// peerHas tells whether a paired server has the file of a message, here or at
// its archive location, so far as its last sync says.
func (a *App) peerHas(ctx context.Context, cfg map[string]any, media telegram.Attachment) (bool, error) {
	if skip, _ := clusterSettings(cfg); !skip {
		return false, nil
	}
	// After a start, first hear what the others got meanwhile.
	if a.clusterCaughtUp != nil {
		select {
		case <-a.clusterCaughtUp:
		case <-time.After(time.Until(a.clusterSince.Add(clusterCatchUp))):
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	var has bool
	err := a.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_downloads d JOIN peers p ON p.peer_id=d.peer_id
		WHERE d.group_id=? AND d.message_id=? AND p.status<>'revoked' AND COALESCE(d.file_type,'')<>'stories' AND COALESCE(d.status,'completed')='completed')`,
		media.GroupID, media.MessageID).Scan(&has)
	return has, err
}

// peerAway tells whether the server that downloads a chat was not heard of
// for so long that this one stands in.
func (a *App) peerAway(ctx context.Context, cfg map[string]any, peerID string) (bool, error) {
	_, after := clusterSettings(cfg)
	if after <= 0 {
		return false, nil
	}
	var seen int64
	var status string
	err := a.db.Reader.QueryRowContext(ctx, `SELECT status,MAX(COALESCE(last_seen_at,0),COALESCE(ws_last_seen,0),COALESCE(paired_at,0)) FROM peers WHERE peer_id=?`, peerID).Scan(&status, &seen)
	if errors.Is(err, sql.ErrNoRows) || err == nil && status == "revoked" {
		return false, nil // not paired any more: the choice in the chat stands
	}
	// Silence only counts while this server was there to listen.
	since := time.UnixMilli(seen)
	if a.clusterSince.After(since) {
		since = a.clusterSince
	}
	return err == nil && time.Since(since) > after, err
}
