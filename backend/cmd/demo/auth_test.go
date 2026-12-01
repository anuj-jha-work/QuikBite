package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnauthenticatedRequestsDenied(t *testing.T) {
	s := &store{}
	a := &authConfig{base: "https://quickbite.example", secure: true}
	h := s.authHandler(a, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("anonymous request passed auth") }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/checkout", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Google sign-in setup is pending") {
		t.Fatal("missing login page")
	}
	if w.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Fatal("form POSTs must retain their origin without exposing URL paths")
	}
}
func TestCustomerViewNoStaffControls(t *testing.T) {
	var b bytes.Buffer
	if err := page.Execute(&b, snapshot{SignedIn: true, UserName: "Customer", Stock: 3, Key: "a"}); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"Kitchen command center", "Dispatch mission control", "Payment events", "Run scheduler", "Record waste"} {
		if strings.Contains(strings.ToLower(b.String()), strings.ToLower(forbidden)) {
			t.Errorf("customer rendered staff UI: %s", forbidden)
		}
	}
	if !strings.Contains(b.String(), "Sign out") {
		t.Fatal("missing sign out")
	}
}
func TestScopedIdempotency(t *testing.T) {
	a := context.WithValue(context.Background(), principalKey{}, &account{ID: "a"})
	b := context.WithValue(context.Background(), principalKey{}, &account{ID: "b"})
	if scopedKey(a, "same") == scopedKey(b, "same") || scopedKey(a, "same") != scopedKey(a, "same") {
		t.Fatal("identity key scope")
	}
}

func TestPostgresAuthIsolation(t *testing.T) {
	s, _ := integrationStore(t)
	ctx := context.Background()
	for _, id := range []string{"google:a", "google:b"} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO app_users(id,email,display_name) VALUES($1,$2,'Test customer')`, id, id+"@example.test"); err != nil {
			t.Fatal("seed account failed")
		}
	}
	for _, id := range []string{"google:a", "google:b"} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO app_sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, tokenHash(id), id); err != nil {
			t.Fatal("seed session failed")
		}
	}
	a := &authConfig{base: "https://quickbite.example", secure: true, staff: map[string]bool{}}
	h := s.authHandler(a, s.routes())
	post := func(id, path, body, origin string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: a.sessionName(), Value: id})
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if post("google:a", "/checkout", "key=same&quantity=1", a.base) != 303 || post("google:b", "/checkout", "key=same&quantity=1", a.base) != 303 {
		t.Fatal("checkout rejected")
	}
	for _, id := range []string{"google:a", "google:b"} {
		scope := context.WithValue(ctx, principalKey{}, &account{ID: id})
		v, err := s.snapshot(scope)
		if err != nil || len(v.Orders) != 1 {
			t.Fatalf("account isolation failed: %d", len(v.Orders))
		}
	}
	if post("google:b", "/advance", "id=1&expected=Confirmed&next=Cancelled", a.base) != 403 {
		t.Fatal("cross-account action allowed")
	}
	if post("google:a", "/capacity", "capacity=3", a.base) != 403 {
		t.Fatal("staff action allowed")
	}
	if post("google:a", "/checkout", "key=forged&quantity=1", "https://other.example") != 403 {
		t.Fatal("cross-origin action allowed")
	}
	if post("google:a", "/advance", "id=1&expected=Confirmed&next=Cancelled", a.base) != 303 {
		t.Fatal("own cancellation rejected")
	}
	if post("google:a", "/auth/logout", "", a.base) != 303 {
		t.Fatal("logout failed")
	}
	if post("google:a", "/checkout", "key=expired&quantity=1", a.base) != 401 {
		t.Fatal("revoked session retained")
	}
}
