package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRunHealthcheck(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		redir  bool
		want   int
	}{
		{"healthy", http.StatusOK, `{"status":"Healthy"}`, false, 0},
		{"degraded", http.StatusOK, `{"status":"Degraded"}`, false, 0},
		{"unhealthy-json", http.StatusOK, `{"status":"Unhealthy"}`, false, 1},
		{"503", http.StatusServiceUnavailable, `{"status":"Unhealthy"}`, false, 1},
		{"redirect", http.StatusFound, "", true, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.redir {
					http.Redirect(w, r, "/other", http.StatusFound)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			if got := runHealthcheck(srv.URL); got != tc.want {
				t.Fatalf("runHealthcheck() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRunInitData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if code := runInitData(dir); code != 0 {
		t.Fatalf("runInitData() = %d, want 0", code)
	}
	info, err := os.Stat(filepath.Join(dir, "dp-keys"))
	if err != nil || !info.IsDir() {
		t.Fatalf("expected dp-keys dir, err=%v", err)
	}
}
