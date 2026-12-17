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
		if err != nil || len(streams) == 0 {
			t.Fatalf("Collect() = %d, %v", len(streams), err)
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
