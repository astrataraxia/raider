package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/pkg/apperr"
)

func loadFixture(t *testing.T, dir, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "test", "fixtures", dir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func TestChzzkCollectFixtures(t *testing.T) {
	opts := config.ChzzkOptions{ClientID: "cid", ClientSecret: "csec"}

	t.Run("normal", func(t *testing.T) {
		body := loadFixture(t, "chzzk", "normal.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Client-Id") != "cid" || r.Header.Get("Client-Secret") != "csec" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		streams, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) == 0 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
		}
	})

	t.Run("empty", func(t *testing.T) {
		body := loadFixture(t, "chzzk", "empty.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		defer srv.Close()

		streams, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) != 0 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
		}
	})

	t.Run("error-401", func(t *testing.T) {
		body := loadFixture(t, "chzzk", "error-401.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		_, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		var ce *apperr.CollectionError
		if !errors.As(err, &ce) || ce.Kind != apperr.ErrAuthentication {
			t.Fatalf("expected Authentication error, got %v", err)
		}
	})

	t.Run("error-invalid-client", func(t *testing.T) {
		body := loadFixture(t, "chzzk", "error-invalid-client.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		defer srv.Close()

		_, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		var ce *apperr.CollectionError
		if !errors.As(err, &ce) || ce.Kind != apperr.ErrContract {
			t.Fatalf("expected Contract error, got %v", err)
		}
	})

	t.Run("missing-required-field", func(t *testing.T) {
		body := loadFixture(t, "chzzk", "missing-required-field.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		defer srv.Close()

		streams, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) != 0 {
			t.Fatalf("expected 0 streams, got %d (%v)", len(streams), err)
		}
	})

	t.Run("pagination-and-partial", func(t *testing.T) {
		first, last := loadFixture(t, "chzzk", "pagination-first.json"), loadFixture(t, "chzzk", "pagination-last.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("next") == "" {
				_, _ = w.Write(first)
			} else {
				_, _ = w.Write(last)
			}
		}))
		defer srv.Close()

		var partialCalls int
		streams, err := NewChzzkClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), func([]model.Stream) { partialCalls++ })
		if err != nil || partialCalls != 1 || len(streams) < 2 {
			t.Fatalf("partialCalls=%d len=%d err=%v", partialCalls, len(streams), err)
		}
	})

	t.Run("missing-config", func(t *testing.T) {
		_, err := NewChzzkClient(nil, "", config.ChzzkOptions{}, nil).Collect(context.Background(), nil)
		var ce *apperr.CollectionError
		if !errors.As(err, &ce) || ce.Kind != apperr.ErrConfiguration {
			t.Fatalf("expected Configuration error, got %v", err)
		}
	})
}

func TestSoopCollectFixtures(t *testing.T) {
	opts := config.SoopOptions{ClientID: "soop-cid"}

	t.Run("normal", func(t *testing.T) {
		body := loadFixture(t, "soop", "normal.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[]}`))
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		streams, err := NewSoopClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) != 1 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
		}
		if streams[0].BroadcastID != "2001" || streams[0].ChannelID != "fixture-user-1" {
			t.Fatalf("SOOP IDs = broadcast:%q channel:%q, want 2001 / fixture-user-1", streams[0].BroadcastID, streams[0].ChannelID)
		}
	})

	t.Run("empty-missing-page-no", func(t *testing.T) {
		body := loadFixture(t, "soop", "empty.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[]}`))
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		_, err := NewSoopClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		var ce *apperr.CollectionError
		if !errors.As(err, &ce) || ce.Kind != apperr.ErrContract {
			t.Fatalf("expected Contract error, got %v", err)
		}
	})

	t.Run("empty-valid", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"total_cnt":0,"page_no":"1","broad":[]}`))
		}))
		defer srv.Close()

		streams, err := NewSoopClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) != 0 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
		}
	})

	t.Run("error-invalid-client", func(t *testing.T) {
		body := loadFixture(t, "soop", "error-invalid-client.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		defer srv.Close()

		c := NewSoopClient(srv.Client(), srv.URL, opts, nil)
		c.retryDelay = time.Millisecond
		_, err := c.Collect(context.Background(), nil)
		var ce *apperr.CollectionError
		if !errors.As(err, &ce) || ce.Kind != apperr.ErrAuthentication {
			t.Fatalf("expected Authentication error, got %v", err)
		}
	})

	t.Run("missing-required-field", func(t *testing.T) {
		body := loadFixture(t, "soop", "missing-required-field.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		streams, err := NewSoopClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), nil)
		if err != nil || len(streams) != 0 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
		}
	})

	t.Run("pagination-and-partial", func(t *testing.T) {
		first, last := loadFixture(t, "soop", "pagination-first.json"), loadFixture(t, "soop", "pagination-last.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[{"cate_no":"00130000","cate_name":"토크"}]}`))
				return
			}
			if r.URL.Query().Get("page_no") == "1" {
				_, _ = w.Write(first)
			} else {
				_, _ = w.Write(last)
			}
		}))
		defer srv.Close()

		var partialCalls int
		streams, err := NewSoopClient(srv.Client(), srv.URL, opts, nil).Collect(context.Background(), func([]model.Stream) { partialCalls++ })
		if err != nil || partialCalls != 1 || len(streams) < 2 {
			t.Fatalf("partialCalls=%d len=%d err=%v", partialCalls, len(streams), err)
		}
	})
}

func TestChzzkCursorCycleGuard(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"code":200,"content":{"data":[{"liveId":1,"liveTitle":"T","channelId":"c1","channelName":"N","concurrentUserCount":10}],"page":{"next":"loop-cursor"}}}`))
	}))
	defer srv.Close()

	streams, err := NewChzzkClient(srv.Client(), srv.URL, config.ChzzkOptions{ClientID: "id", ClientSecret: "sec"}, nil).Collect(context.Background(), nil)
	if err != nil || len(streams) != 1 {
		t.Fatalf("Collect() = %d, %v", len(streams), err)
	}
	if calls != 2 {
		t.Fatalf("expected cursor loop to stop after 2 pages, got %d calls", calls)
	}
}

func TestSoopConcurrentPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broad/category/list" {
			_, _ = w.Write([]byte(`{"broad_category":[]}`))
			return
		}
		p := r.URL.Query().Get("page_no")
		_, _ = w.Write([]byte(`{"total_cnt":240,"page_no":"` + p + `","broad":[{"broad_no":"` + p + `01","user_id":"user` + p + `","user_nick":"Nick` + p + `","broad_title":"Title` + p + `","total_view_cnt":"1` + p + `"}]}`))
	}))
	defer srv.Close()

	streams, err := NewSoopClient(srv.Client(), srv.URL, config.SoopOptions{ClientID: "cid"}, nil).Collect(context.Background(), nil)
	if err != nil || len(streams) != 4 {
		t.Fatalf("Collect() = %d, %v", len(streams), err)
	}
}

func TestSoopCategoryCache(t *testing.T) {
	catCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broad/category/list" {
			catCalls++
			if catCalls == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"broad_category":[{"cate_no":"10","cate_name":"토크"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"total_cnt":1,"page_no":"1","broad":[{"broad_no":"101","user_id":"u1","user_nick":"N","broad_title":"T","total_view_cnt":"5","broad_cate_no":"10"}]}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	c := NewSoopClient(srv.Client(), srv.URL, config.SoopOptions{ClientID: "cid"}, func() time.Time { return now })

	// 1st call fails category list -> must NOT cache empty map.
	if _, err := c.Collect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	// 2nd call fetches categories and caches them.
	s2, err := c.Collect(context.Background(), nil)
	if err != nil || len(s2) != 1 || len(s2[0].Tags) != 1 || s2[0].Tags[0] != "토크" {
		t.Fatalf("2nd Collect() tags = %+v, err=%v", s2, err)
	}
	// 3rd call within TTL reuses cache.
	now = now.Add(30 * time.Minute)
	if _, err := c.Collect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if catCalls != 2 {
		t.Fatalf("category calls = %d, want 2 (1 failed + 1 cached)", catCalls)
	}
	// 4th call after TTL expires refreshes cache.
	now = now.Add(time.Hour)
	if _, err := c.Collect(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if catCalls != 3 {
		t.Fatalf("category calls after TTL = %d, want 3", catCalls)
	}
}
