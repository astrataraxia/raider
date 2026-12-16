package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type ChatDelta struct {
	ChannelID       string
	SenderChannelID string
	DateYMD         int
	Delta           int64
}

type ViewerDayCount struct {
	ChannelID string
	DateYMD   int
	Count     int64
}

type SenderFirstSeen struct {
	SenderChannelID string
	FirstSeenYMD    int
}

type ChatCountStore struct {
	db *DB
}

func NewChatCountStore(db *DB) *ChatCountStore {
	return &ChatCountStore{db: db}
}

func (s *ChatCountStore) RegisterTrackedViewer(ctx context.Context, senderChannelID string, at time.Time) error {
	if senderChannelID == "" {
		return nil
	}
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		_, err := conn.ExecContext(ctx, `
			INSERT OR IGNORE INTO tracked_viewers (sender_channel_id, tracked_at_utc)
			VALUES (?, ?);
		`, senderChannelID, at.UTC().Format(time.RFC3339Nano))
		return err
	})
}

func (s *ChatCountStore) ListTrackedViewers(ctx context.Context) (map[string]struct{}, error) {
	out := make(map[string]struct{})
	err := s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `SELECT sender_channel_id FROM tracked_viewers;`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = struct{}{}
		}
		return rows.Err()
	})
	return out, err
}

func (s *ChatCountStore) RecordBroadcastDays(ctx context.Context, channelIDs []string, dateKST string) error {
	if len(channelIDs) == 0 || dateKST == "" {
		return nil
	}
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO broadcast_days (channel_id, date_kst) VALUES (?, ?);`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, cid := range channelIDs {
			if _, err := stmt.ExecContext(ctx, cid, dateKST); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

func (s *ChatCountStore) IncrementCounts(ctx context.Context, deltas []ChatDelta) error {
	if len(deltas) == 0 {
		return nil
	}
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		channelIDs := make(map[string]int64)
		senderIDs := make(map[string]int64)

		for _, d := range deltas {
			if d.Delta <= 0 {
				continue
			}
			cid, ok := channelIDs[d.ChannelID]
			if !ok {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO chat_channels (channel_id) VALUES (?);`, d.ChannelID); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT id FROM chat_channels WHERE channel_id = ?;`, d.ChannelID).Scan(&cid); err != nil {
					return err
				}
				channelIDs[d.ChannelID] = cid
			}
			sid, ok := senderIDs[d.SenderChannelID]
			if !ok {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO chat_senders (sender_channel_id) VALUES (?);`, d.SenderChannelID); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT id FROM chat_senders WHERE sender_channel_id = ?;`, d.SenderChannelID).Scan(&sid); err != nil {
					return err
				}
				senderIDs[d.SenderChannelID] = sid
			}

			if _, err := tx.ExecContext(ctx, `
				INSERT INTO chat_day_counts (channel_id, sender_id, date_ymd, count)
				VALUES (?, ?, ?, ?)
				ON CONFLICT (channel_id, sender_id, date_ymd) DO UPDATE SET
					count = chat_day_counts.count + excluded.count;
			`, cid, sid, d.DateYMD, d.Delta); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

func (s *ChatCountStore) QueryViewerCounts(ctx context.Context, senderChannelID string) ([]ViewerDayCount, error) {
	var out []ViewerDayCount
	err := s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `
			SELECT ch.channel_id, d.date_ymd, d.count
			FROM chat_day_counts d
			JOIN chat_channels ch ON ch.id = d.channel_id
			JOIN chat_senders sn ON sn.id = d.sender_id
			WHERE sn.sender_channel_id = ?
			ORDER BY d.date_ymd ASC, ch.channel_id ASC;
		`, senderChannelID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r ViewerDayCount
			if err := rows.Scan(&r.ChannelID, &r.DateYMD, &r.Count); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *ChatCountStore) QueryBroadcastDays(ctx context.Context, channelID string) ([]string, error) {
	var out []string
	err := s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `
			SELECT date_kst
			FROM broadcast_days
			WHERE channel_id = ?
			ORDER BY date_kst ASC;
		`, channelID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

func (s *ChatCountStore) QueryChannelFirstSeen(ctx context.Context, channelID string) ([]SenderFirstSeen, error) {
	var out []SenderFirstSeen
	err := s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `
			SELECT s.sender_channel_id, fs.first_seen
			FROM (
				SELECT d.sender_id, MIN(d.date_ymd) AS first_seen
				FROM chat_day_counts d
				WHERE d.channel_id = (SELECT id FROM chat_channels WHERE channel_id = ?)
				GROUP BY d.sender_id
			) fs
			JOIN chat_senders s ON s.id = fs.sender_id
			ORDER BY fs.first_seen ASC, s.sender_channel_id ASC;
		`, channelID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r SenderFirstSeen
			if err := rows.Scan(&r.SenderChannelID, &r.FirstSeenYMD); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *ChatCountStore) PruneExpired(ctx context.Context, cutoffYMD int, cutoffText string) error {
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `SELECT DISTINCT date_ymd FROM chat_day_counts WHERE date_ymd < ?;`, cutoffYMD)
		if err != nil {
			return err
		}
		var expiredDates []int
		for rows.Next() {
			var d int
			if err := rows.Scan(&d); err != nil {
				_ = rows.Close()
				return err
			}
			expiredDates = append(expiredDates, d)
		}
		_ = rows.Close()

		for _, d := range expiredDates {
			tx, err := conn.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM chat_day_counts WHERE date_ymd = ?;`, d); err != nil {
				_ = tx.Rollback()
				return err
			}
			if err := tx.Commit(); err != nil {
				return fmt.Errorf("commit prune %d: %w", d, err)
			}
		}

		if _, err := conn.ExecContext(ctx, `DELETE FROM broadcast_days WHERE date_kst < ?;`, cutoffText); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `PRAGMA incremental_vacuum(500); PRAGMA wal_checkpoint(PASSIVE);`)
		return err
	})
}
