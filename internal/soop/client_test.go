package soop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "fixtures", "soop", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func TestCollectFixtures(t *testing.T) {
	opts := config.SoopOptions{ClientID: "soop-cid"}

	t.Run("normal", func(t *testing.T) {
		body := loadFixture(t, "normal.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[]}`))
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		streams, err := c.Collect(context.Background(), nil)
		if err != nil {
			t.Fatalf("Collect() error = %v", err)
		}
		if len(streams) == 0 {
			t.Fatal("expected streams from normal.json")
		}
	})

	t.Run("empty-missing-page-no", func(t *testing.T) {
		body := loadFixture(t, "empty.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				_, _ = w.Write([]byte(`{"broad_category":[]}`))
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		_, err := c.Collect(context.Background(), nil)
		var ce *collection.CollectionError
		if !errors.As(err, &ce) || ce.Kind != collection.ErrContract {
			t.Fatalf("expected Contract error for missing page_no, got %v", err)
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

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		streams, err := c.Collect(context.Background(), nil)
		if err != nil {
			t.Fatalf("Collect() error = %v", err)
		}
		if len(streams) != 0 {
			t.Fatalf("expected 0 streams, got %d", len(streams))
		}
	})

	t.Run("error-invalid-client", func(t *testing.T) {
		body := loadFixture(t, "error-invalid-client.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		c.retryDelay = time.Millisecond
		_, err := c.Collect(context.Background(), nil)
		var ce *collection.CollectionError
		if !errors.As(err, &ce) || ce.Kind != collection.ErrAuthentication {
			t.Fatalf("expected Authentication error, got %v", err)
		}
	})

	t.Run("missing-required-field", func(t *testing.T) {
		body := loadFixture(t, "missing-required-field.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/broad/category/list" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		streams, err := c.Collect(context.Background(), nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(streams) != 0 {
			t.Fatalf("expected invalid stream excluded, got %d", len(streams))
		}
	})

	t.Run("pagination-and-partial", func(t *testing.T) {
		first := loadFixture(t, "pagination-first.json")
		last := loadFixture(t, "pagination-last.json")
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
		c := NewClient(srv.Client(), srv.URL, opts, nil)
		streams, err := c.Collect(context.Background(), func(s []live.Stream) {
			partialCalls++
		})
		if err != nil {
			t.Fatalf("Collect() error = %v", err)
		}
		if partialCalls != 1 {
			t.Fatalf("partialCalls = %d, want 1", partialCalls)
		}
		if len(streams) < 2 {
			t.Fatalf("expected merged pages, got %d streams", len(streams))
		}
	})
}
