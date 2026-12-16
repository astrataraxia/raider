package chzzk

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "fixtures", "chzzk", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func TestCollectFixtures(t *testing.T) {
	opts := config.ChzzkOptions{ClientID: "cid", ClientSecret: "csec"}

	t.Run("normal", func(t *testing.T) {
		body := loadFixture(t, "normal.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Client-Id") != "cid" || r.Header.Get("Client-Secret") != "csec" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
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

	t.Run("empty", func(t *testing.T) {
		body := loadFixture(t, "empty.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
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

	t.Run("error-401", func(t *testing.T) {
		body := loadFixture(t, "error-401.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		_, err := c.Collect(context.Background(), nil)
		var ce *collection.CollectionError
		if !errors.As(err, &ce) || ce.Kind != collection.ErrAuthentication {
			t.Fatalf("expected Authentication error, got %v", err)
		}
	})

	t.Run("error-invalid-client", func(t *testing.T) {
		body := loadFixture(t, "error-invalid-client.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		c := NewClient(srv.Client(), srv.URL, opts, nil)
		_, err := c.Collect(context.Background(), nil)
		var ce *collection.CollectionError
		if !errors.As(err, &ce) || ce.Kind != collection.ErrContract {
			t.Fatalf("expected Contract error, got %v", err)
		}
	})

	t.Run("missing-required-field", func(t *testing.T) {
		body := loadFixture(t, "missing-required-field.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			if r.URL.Query().Get("next") == "" {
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

	t.Run("missing-config", func(t *testing.T) {
		c := NewClient(nil, "", config.ChzzkOptions{}, nil)
		_, err := c.Collect(context.Background(), nil)
		var ce *collection.CollectionError
		if !errors.As(err, &ce) || ce.Kind != collection.ErrConfiguration {
			t.Fatalf("expected Configuration error, got %v", err)
		}
	})
}
