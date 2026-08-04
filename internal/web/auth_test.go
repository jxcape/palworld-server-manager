package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireAuthForPublic(t *testing.T) {
	cases := []struct {
		addr, user, pass string
		wantErr          bool
	}{
		{"127.0.0.1:8080", "", "", false},   // loopback needs no login
		{"localhost:8080", "", "", false},   //
		{"[::1]:8080", "", "", false},       //
		{"0.0.0.0:8210", "", "", true},      // reachable from anywhere: refuse
		{":8210", "", "", true},             // same, written differently
		{"147.47.125.227:8210", "", "", true},
		{"0.0.0.0:8210", "admin", "pw", false}, // credentials given: allowed
		{"0.0.0.0:8210", "admin", "", true},    // half-configured is not auth
	}
	for _, c := range cases {
		err := RequireAuthForPublic(c.addr, c.user, c.pass)
		if (err != nil) != c.wantErr {
			t.Errorf("RequireAuthForPublic(%q, %q, %q) error = %v, wantErr %v",
				c.addr, c.user, c.pass, err, c.wantErr)
		}
	}
}

func TestBasicAuthGuardsEverything(t *testing.T) {
	s := New(t.TempDir())
	s.SetAuth("admin", "s3cret")
	h := s.Handler()

	// Both the API and the UI must be behind the login.
	for _, path := range []string{"/api/status", "/", "/app.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without credentials = %d, want 401", path, rec.Code)
		}
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: missing WWW-Authenticate header", path)
		}
	}

	// Wrong password stays out.
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.SetBasicAuth("admin", "wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password = %d, want 401", rec.Code)
	}

	// Correct credentials get through.
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.SetBasicAuth("admin", "s3cret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("correct credentials = %d, want 200", rec.Code)
	}
}

func TestNoAuthConfiguredLeavesPanelOpen(t *testing.T) {
	s := New(t.TempDir()) // loopback use: no credentials set
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("unauthenticated panel = %d, want 200", rec.Code)
	}
}
