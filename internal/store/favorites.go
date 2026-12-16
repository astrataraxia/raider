package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/astrataraxia/raider/internal/live"
)

type Favorite struct {
	Platform     live.Platform
	ChannelID    string
	StreamerName string
	Category     string
	CreatedAtUTC time.Time
	UpdatedAtUTC time.Time
}

type FavoriteStore struct {
	db *DB
}

func NewFavoriteStore(db *DB) *FavoriteStore {
	return &FavoriteStore{db: db}
}

func (s *FavoriteStore) List(ctx context.Context) ([]Favorite, error) {
	var out []Favorite
	err := s.db.withConn(ctx, func(conn *sql.DB) error {
		rows, err := conn.QueryContext(ctx, `
			SELECT Platform, channel_id, streamer_name, category, created_at_utc, updated_at_utc
			FROM Favorites;
		`)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var platStr, cid, name, cat, createdStr, updatedStr string
			if err := rows.Scan(&platStr, &cid, &name, &cat, &createdStr, &updatedStr); err != nil {
				return err
			}
			plat, err := live.ParsePlatform(platStr)
			if err != nil {
				continue
			}
			created, _ := time.Parse(time.RFC3339Nano, createdStr)
			updated, _ := time.Parse(time.RFC3339Nano, updatedStr)
			if cat == "" {
				cat = "기본"
			}
			out = append(out, Favorite{
				Platform:     plat,
				ChannelID:    cid,
				StreamerName: name,
				Category:     cat,
				CreatedAtUTC: created,
				UpdatedAtUTC: updated,
			})
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StreamerName != out[j].StreamerName {
			return out[i].StreamerName < out[j].StreamerName
		}
		if out[i].Platform.Order() != out[j].Platform.Order() {
			return out[i].Platform.Order() < out[j].Platform.Order()
		}
		return out[i].ChannelID < out[j].ChannelID
	})
	return out, nil
}

func (s *FavoriteStore) Upsert(ctx context.Context, fav Favorite) error {
	if fav.Platform != live.PlatformChzzk && fav.Platform != live.PlatformSoop {
		return fmt.Errorf("invalid platform: %q", fav.Platform)
	}
	if strings.TrimSpace(fav.ChannelID) == "" {
		return fmt.Errorf("channel ID is required")
	}
	if strings.TrimSpace(fav.StreamerName) == "" {
		return fmt.Errorf("streamer name is required")
	}
	cat := strings.TrimSpace(fav.Category)
	if cat == "" {
		cat = "기본"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	return s.db.withConn(ctx, func(conn *sql.DB) error {
		_, err := conn.ExecContext(ctx, `
			INSERT INTO Favorites (Platform, channel_id, streamer_name, category, created_at_utc, updated_at_utc)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (Platform, channel_id) DO UPDATE SET
				streamer_name = excluded.streamer_name,
				updated_at_utc = excluded.updated_at_utc;
		`, string(fav.Platform), fav.ChannelID, fav.StreamerName, cat, nowStr, nowStr)
		return err
	})
}

func (s *FavoriteStore) Delete(ctx context.Context, platform live.Platform, channelID string) error {
	if platform != live.PlatformChzzk && platform != live.PlatformSoop {
		return fmt.Errorf("invalid platform: %q", platform)
	}
	if strings.TrimSpace(channelID) == "" {
		return fmt.Errorf("channel ID is required")
	}
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		_, err := conn.ExecContext(ctx, `DELETE FROM Favorites WHERE LOWER(Platform) = ? AND channel_id = ?;`, string(platform), channelID)
		return err
	})
}

func (s *FavoriteStore) UpdateCategory(ctx context.Context, platform live.Platform, channelID, category string) error {
	if platform != live.PlatformChzzk && platform != live.PlatformSoop {
		return fmt.Errorf("invalid platform: %q", platform)
	}
	if strings.TrimSpace(channelID) == "" {
		return fmt.Errorf("channel ID is required")
	}
	trimmed := strings.TrimSpace(category)
	if trimmed == "" {
		return fmt.Errorf("category is required")
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	return s.db.withConn(ctx, func(conn *sql.DB) error {
		_, err := conn.ExecContext(ctx, `
			UPDATE Favorites SET category = ?, updated_at_utc = ?
			WHERE LOWER(Platform) = ? AND channel_id = ?;
		`, trimmed, nowStr, string(platform), channelID)
		return err
	})
}
