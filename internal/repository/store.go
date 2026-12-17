package repository

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/astrataraxia/raider/internal/model"
	_ "modernc.org/sqlite"
)

const schemaSQL = `
PRAGMA auto_vacuum = INCREMENTAL; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA busy_timeout = 5000;
CREATE TABLE IF NOT EXISTS Favorites (Platform TEXT NOT NULL, channel_id TEXT NOT NULL, streamer_name TEXT NOT NULL, category TEXT NOT NULL DEFAULT '기본', created_at_utc TEXT NOT NULL, updated_at_utc TEXT NOT NULL, PRIMARY KEY (Platform, channel_id));
CREATE TABLE IF NOT EXISTS chat_channels (id INTEGER PRIMARY KEY, channel_id TEXT NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS chat_senders (id INTEGER PRIMARY KEY, sender_channel_id TEXT NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS chat_day_counts (channel_id INTEGER NOT NULL, sender_id INTEGER NOT NULL, date_ymd INTEGER NOT NULL, count INTEGER NOT NULL, PRIMARY KEY (channel_id, sender_id, date_ymd)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_chat_day_counts_sender ON chat_day_counts (sender_id, date_ymd);
CREATE TABLE IF NOT EXISTS broadcast_days (channel_id TEXT NOT NULL, date_kst TEXT NOT NULL, PRIMARY KEY (channel_id, date_kst));
CREATE TABLE IF NOT EXISTS tracked_viewers (sender_channel_id TEXT NOT NULL PRIMARY KEY, tracked_at_utc TEXT NOT NULL);
`

type DB struct {
	path string
	sql  *sql.DB
}

func NewDB(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("a database path is required")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA busy_timeout = 5000; PRAGMA synchronous = NORMAL;"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &DB{path, conn}, nil
}

func (d *DB) Path() string { return d.path }
func (d *DB) Close() error { return d.sql.Close() }

func (d *DB) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) Initialize(ctx context.Context) error {
	var legacy int
	if d.sql.QueryRowContext(ctx, `SELECT 1 FROM pragma_table_info('chat_day_counts') WHERE lower(name) = 'sender_channel_id' LIMIT 1;`).Scan(&legacy) == nil {
		return errors.New("Legacy chat_day_counts schema detected. Run scripts/migrate_chat_counts.py before starting Raider.")
	}
	if _, err := d.sql.ExecContext(ctx, schemaSQL); err != nil {
		return err
	}
	_, _ = d.sql.ExecContext(ctx, "ALTER TABLE favorites ADD COLUMN category TEXT NOT NULL DEFAULT '기본';")
	return nil
}

func (d *DB) CheckWritable(ctx context.Context) error {
	var one int
	return d.sql.QueryRowContext(ctx, "SELECT 1;").Scan(&one)
}

func queryRows[T any](ctx context.Context, db *DB, scan func(*sql.Rows) (T, bool, error), q string, args ...any) ([]T, error) {
	rows, err := db.sql.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		if item, ok, err := scan(rows); err != nil {
			return nil, err
		} else if ok {
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

func validKey(p model.Platform, cid string) bool {
	return (p == model.PlatformChzzk || p == model.PlatformSoop) && strings.TrimSpace(cid) != ""
}

func (d *DB) ListFavorites(ctx context.Context) ([]model.Favorite, error) {
	out, err := queryRows(ctx, d, func(r *sql.Rows) (model.Favorite, bool, error) {
		var pStr, cid, name, cat, cStr, uStr string
		if err := r.Scan(&pStr, &cid, &name, &cat, &cStr, &uStr); err != nil {
			return model.Favorite{}, false, err
		}
		plat, err := model.ParsePlatform(pStr)
		if err != nil {
			return model.Favorite{}, false, nil
		}
		c, _ := time.Parse(time.RFC3339Nano, cStr)
		u, _ := time.Parse(time.RFC3339Nano, uStr)
		return model.Favorite{Platform: plat, ChannelID: cid, StreamerName: name, Category: cmp.Or(cat, "기본"), CreatedAtUTC: c, UpdatedAtUTC: u}, true, nil
	}, `SELECT Platform, channel_id, streamer_name, category, created_at_utc, updated_at_utc FROM Favorites;`)
	slices.SortFunc(out, func(a, b model.Favorite) int {
		return cmp.Or(cmp.Compare(a.StreamerName, b.StreamerName), cmp.Compare(a.Platform.Order(), b.Platform.Order()), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	return out, err
}

func (d *DB) UpsertFavorite(ctx context.Context, fav model.Favorite) error {
	if !validKey(fav.Platform, fav.ChannelID) || strings.TrimSpace(fav.StreamerName) == "" {
		return fmt.Errorf("invalid favorite")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := d.sql.ExecContext(ctx, `INSERT INTO Favorites (Platform, channel_id, streamer_name, category, created_at_utc, updated_at_utc) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (Platform, channel_id) DO UPDATE SET streamer_name = excluded.streamer_name, updated_at_utc = excluded.updated_at_utc;`,
		string(fav.Platform), fav.ChannelID, fav.StreamerName, cmp.Or(strings.TrimSpace(fav.Category), "기본"), now, now)
	return err
}

func (d *DB) DeleteFavorite(ctx context.Context, p model.Platform, cid string) error {
	if !validKey(p, cid) {
		return fmt.Errorf("invalid favorite key")
	}
	_, err := d.sql.ExecContext(ctx, `DELETE FROM Favorites WHERE LOWER(Platform) = ? AND channel_id = ?;`, string(p), cid)
	return err
}

func (d *DB) UpdateFavoriteCategory(ctx context.Context, p model.Platform, cid, category string) error {
	if !validKey(p, cid) || strings.TrimSpace(category) == "" {
		return fmt.Errorf("invalid category update")
	}
	_, err := d.sql.ExecContext(ctx, `UPDATE Favorites SET category = ?, updated_at_utc = ? WHERE LOWER(Platform) = ? AND channel_id = ?;`,
		strings.TrimSpace(category), time.Now().UTC().Format(time.RFC3339Nano), string(p), cid)
	return err
}

func (d *DB) ListFavoriteViews(ctx context.Context, snap *model.Snapshot, now time.Time) ([]model.FavoriteView, error) {
	favs, err := d.ListFavorites(ctx)
	if err != nil {
		return nil, err
	}
	type key struct {
		p  model.Platform
		id string
	}
	streams := map[key]model.Stream{}
	for _, st := range snap.Platforms {
		src := st.Streams
		if st.IsPartial {
			src = st.SettledStreams
		}
		for _, s := range src {
			if k := (key{s.Platform, s.ChannelID}); streams[k].ChannelID == "" {
				streams[k] = s
			}
		}
	}
	views := make([]model.FavoriteView, 0, len(favs))
	for _, f := range favs {
		st, s := snap.Platforms[f.Platform], streams[key{f.Platform, f.ChannelID}]
		isLive, status := s.ChannelID != "", "live"
		if !st.IsPartial && (st.Error != nil || st.LastSuccessAt == nil || now.Sub(*st.LastSuccessAt) > model.StaleAfter) {
			status = "delayed"
		} else if !isLive {
			status = "offline"
		}
		watchURL := "https://www.sooplive.com/station/" + f.ChannelID
		if f.Platform == model.PlatformChzzk {
			watchURL = "https://chzzk.naver.com/live/" + f.ChannelID
		}
		if isLive && s.WatchURL != "" {
			watchURL = s.WatchURL
		}
		var viewers *int
		if status == "live" && isLive {
			v := s.ViewerCount
			viewers = &v
		}
		views = append(views, model.FavoriteView{
			Platform:     string(f.Platform),
			ChannelID:    f.ChannelID,
			StreamerName: f.StreamerName,
			Status:       status,
			WatchURL:     watchURL,
			ViewerCount:  viewers,
			Category:     f.Category,
		})
	}
	rank := map[string]int{"live": 0, "offline": 1, "delayed": 2}
	slices.SortFunc(views, func(a, b model.FavoriteView) int {
		return cmp.Or(cmp.Compare(rank[a.Status], rank[b.Status]), cmp.Compare(strings.ToLower(a.StreamerName), strings.ToLower(b.StreamerName)), cmp.Compare(a.Platform, b.Platform), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	return views, nil
}

func (d *DB) RegisterTrackedViewer(ctx context.Context, id string, at time.Time) error {
	if id == "" {
		return nil
	}
	_, err := d.sql.ExecContext(ctx, `INSERT OR IGNORE INTO tracked_viewers (sender_channel_id, tracked_at_utc) VALUES (?, ?);`, id, at.UTC().Format(time.RFC3339Nano))
	return err
}

func (d *DB) ListTrackedViewers(ctx context.Context) (map[string]struct{}, error) {
	ids, err := queryRows(ctx, d, func(r *sql.Rows) (string, bool, error) { var id string; return id, true, r.Scan(&id) }, `SELECT sender_channel_id FROM tracked_viewers;`)
	out := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out, err
}

func (d *DB) RecordBroadcastDays(ctx context.Context, channelIDs []string, dateKST string) error {
	if len(channelIDs) == 0 || dateKST == "" {
		return nil
	}
	return d.withTx(ctx, func(tx *sql.Tx) error {
		for _, cid := range channelIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO broadcast_days (channel_id, date_kst) VALUES (?, ?);`, cid, dateKST); err != nil {
				return err
			}
		}
		return nil
	})
}

func upsertID(ctx context.Context, tx *sql.Tx, cache map[string]int64, table, col, val string) (int64, error) {
	if id, ok := cache[val]; ok {
		return id, nil
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO "+table+" ("+col+") VALUES (?);", val); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM "+table+" WHERE "+col+" = ?;", val).Scan(&id)
	cache[val] = id
	return id, err
}

func (d *DB) IncrementChatCounts(ctx context.Context, deltas []model.ChatDelta) error {
	if len(deltas) == 0 {
		return nil
	}
	return d.withTx(ctx, func(tx *sql.Tx) error {
		channels, senders := map[string]int64{}, map[string]int64{}
		for _, item := range deltas {
			if item.Delta <= 0 {
				continue
			}
			cid, err := upsertID(ctx, tx, channels, "chat_channels", "channel_id", item.ChannelID)
			if err != nil {
				return err
			}
			sid, err := upsertID(ctx, tx, senders, "chat_senders", "sender_channel_id", item.SenderChannelID)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_day_counts (channel_id, sender_id, date_ymd, count) VALUES (?, ?, ?, ?)
				ON CONFLICT (channel_id, sender_id, date_ymd) DO UPDATE SET count = chat_day_counts.count + excluded.count;`, cid, sid, item.DateYMD, item.Delta); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) QueryViewerCounts(ctx context.Context, senderID string) ([]model.ViewerDayCount, error) {
	return queryRows(ctx, d, func(r *sql.Rows) (model.ViewerDayCount, bool, error) {
		var v model.ViewerDayCount
		return v, true, r.Scan(&v.ChannelID, &v.DateYMD, &v.Count)
	}, `SELECT ch.channel_id, d.date_ymd, d.count FROM chat_day_counts d JOIN chat_channels ch ON ch.id = d.channel_id JOIN chat_senders sn ON sn.id = d.sender_id WHERE sn.sender_channel_id = ? ORDER BY d.date_ymd ASC, ch.channel_id ASC;`, senderID)
}

func (d *DB) QueryBroadcastDays(ctx context.Context, channelID string) ([]string, error) {
	return queryRows(ctx, d, func(r *sql.Rows) (string, bool, error) { var day string; return day, true, r.Scan(&day) },
		`SELECT date_kst FROM broadcast_days WHERE channel_id = ? ORDER BY date_kst ASC;`, channelID)
}

func (d *DB) QueryChannelFirstSeen(ctx context.Context, channelID string) ([]model.SenderFirstSeen, error) {
	return queryRows(ctx, d, func(r *sql.Rows) (model.SenderFirstSeen, bool, error) {
		var v model.SenderFirstSeen
		return v, true, r.Scan(&v.SenderChannelID, &v.FirstSeenYMD)
	}, `SELECT s.sender_channel_id, fs.first_seen FROM (SELECT d.sender_id, MIN(d.date_ymd) AS first_seen FROM chat_day_counts d WHERE d.channel_id = (SELECT id FROM chat_channels WHERE channel_id = ?) GROUP BY d.sender_id) fs JOIN chat_senders s ON s.id = fs.sender_id ORDER BY fs.first_seen ASC, s.sender_channel_id ASC;`, channelID)
}

func (d *DB) PruneExpiredChat(ctx context.Context, cutoffYMD int, cutoffText string) error {
	if err := d.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_day_counts WHERE date_ymd < ?;`, cutoffYMD); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM broadcast_days WHERE date_kst < ?;`, cutoffText)
		return err
	}); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(ctx, `PRAGMA incremental_vacuum(500); PRAGMA wal_checkpoint(PASSIVE);`)
	return err
}
