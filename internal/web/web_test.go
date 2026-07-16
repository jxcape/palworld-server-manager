package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"palserver-manager/internal/config"
)

func TestStatusReportsJobError(t *testing.T) {
	s := New(t.TempDir())
	s.job = &job{Name: "install", Running: false, Err: "boom", log: &safeBuf{}}

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))

	var got map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["installed"] != false || got["busy"] != false {
		t.Errorf("unexpected status: %v", got)
	}
	if got["jobError"] != "boom" || got["jobName"] != "install" {
		t.Errorf("job state not surfaced to the panel: %v", got)
	}
}

func TestSettingsSaveWritesIniIntoGameDir(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)

	body := strings.NewReader(`{"ServerName":"My Pals","ExpRate":"2"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/settings", body)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save failed: %d %s", rec.Code, rec.Body.String())
	}

	// The ini must land under the game dir (<dir>/server), where PalServer
	// actually reads it — not under the manager root.
	b, err := os.ReadFile(config.ConfigPath(s.steam.GameDir()))
	if err != nil {
		t.Fatalf("ini not written into game dir: %v", err)
	}
	for _, want := range []string{`ServerName="My Pals"`, "ExpRate=2.000000"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("ini missing %q:\n%s", want, b)
		}
	}
}

func TestStartRefusesWhenNotInstalled(t *testing.T) {
	s := New(t.TempDir())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/server/start", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for start-before-install, got %d", rec.Code)
	}
}
