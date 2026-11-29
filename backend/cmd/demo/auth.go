package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type account struct {
	ID, Email, Name string
	Staff           bool
}
type principalKey struct{}

func actor(ctx context.Context) *account { a, _ := ctx.Value(principalKey{}).(*account); return a }
func owner(ctx context.Context) string {
	if a := actor(ctx); a != nil {
		return a.ID
	}
	return ""
}
func staffScope(ctx context.Context) bool { a := actor(ctx); return a == nil || a.Staff }
func scopedKey(ctx context.Context, key string) string {
	if owner(ctx) == "" {
		return key
	}
	return "user:" + tokenHash(owner(ctx)+"\x00"+key)
}
func tokenHash(raw string) string { b := sha256.Sum256([]byte(raw)); return hex.EncodeToString(b[:]) }
func randomToken() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:]), err
}

type authConfig struct {
	base     string
	secure   bool
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	staff    map[string]bool
}

func newAuth(ctx context.Context) (*authConfig, error) {
	base := strings.TrimRight(os.Getenv("QUICKBITE_BASE_URL"), "/")
	if base == "" {
		base = "https://quikbite-evolved.onrender.com"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "localhost")) {
		return nil, fmt.Errorf("invalid QUICKBITE_BASE_URL")
	}
	a := &authConfig{base: base, secure: u.Scheme == "https", staff: map[string]bool{}}
	for _, email := range strings.Split(os.Getenv("QUICKBITE_ADMIN_EMAILS"), ",") {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" {
			a.staff[email] = true
		}
	}
	id, secret := os.Getenv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_SECRET")
	if id == "" || secret == "" {
		return a, nil
	} // fail closed: no mutations or identities until configured
	provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
	if err != nil {
		return nil, fmt.Errorf("Google identity provider unavailable")
	}
	a.oauth = oauth2.Config{ClientID: id, ClientSecret: secret, Endpoint: provider.Endpoint(), RedirectURL: base + "/auth/google/callback", Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}
	a.verifier = provider.Verifier(&oidc.Config{ClientID: id})
	return a, nil
}

func (a *authConfig) cookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
func (a *authConfig) sessionName() string {
	if a.secure {
		return "__Host-qb_session"
	}
	return "qb_session"
}
func readCookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

//go:embed login.html
var loginHTML string
var loginPage = template.Must(template.New("login").Parse(strings.Replace(strings.Replace(loginHTML, `<html lang="en">`, `<html lang="en" class="login-page">`, 1), `</head>`, `<link rel="stylesheet" href="/assets/brand.css"></head>`, 1)))

func (a *authConfig) renderLogin(w http.ResponseWriter, notice string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = loginPage.Execute(w, struct {
		Ready  bool
		Notice string
	}{a.verifier != nil, notice})
}

func (s *store) authHandler(a *authConfig, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Preserve the origin on same-origin form POSTs (including logout),
		// without disclosing URL paths or OAuth callback query parameters.
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Method == "GET" && serveBrandAsset(w, r.URL.Path) {
			return
		}
		if r.Method == "GET" && (r.URL.Path == "/healthz" || r.URL.Path == "/readyz") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/auth/google":
			if r.Method != "GET" {
				http.Error(w, "Method not allowed", 405)
				return
			}
			a.begin(w, r)
			return
		case "/auth/google/callback":
			if r.Method != "GET" {
				http.Error(w, "Method not allowed", 405)
				return
			}
			s.googleCallback(a, w, r)
			return
		case "/privacy":
			if r.Method != "GET" {
				http.Error(w, "Method not allowed", 405)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<h1>QuickBite privacy</h1><p>This portfolio simulation stores your verified identity, email, display name, session and synthetic orders. No real payments or delivery addresses are collected. Google performs sign-in. Do not submit personal data in group names. Contact the project owner on GitHub to request account deletion.</p><a href='/'>Back to QuickBite</a>")
			return
		}
		raw := readCookie(r, a.sessionName())
		var user account
		if raw != "" {
			err := s.db.QueryRowContext(r.Context(), `SELECT u.id,u.email,u.display_name FROM app_sessions x JOIN app_users u ON u.id=x.user_id WHERE x.token_hash=$1 AND x.expires_at>now()`, tokenHash(raw)).Scan(&user.ID, &user.Email, &user.Name)
			if err != nil {
				user = account{}
			}
		}
		if user.ID == "" {
			if r.Method == "GET" && r.URL.Path == "/" {
				a.renderLogin(w, "")
			} else {
				http.Error(w, "Please sign in to QuickBite", 401)
			}
			return
		}
		user.Staff = a.staff[strings.ToLower(user.Email)]
		if r.Method == "POST" {
			if r.Header.Get("Origin") != a.base {
				http.Error(w, "Request origin not allowed", 403)
				return
			}
			if r.URL.Path == "/auth/logout" {
				if _, err := s.db.ExecContext(r.Context(), `DELETE FROM app_sessions WHERE token_hash=$1`, tokenHash(raw)); err != nil {
					http.Error(w, "Could not sign out; retry", 503)
					return
				}
				a.cookie(w, a.sessionName(), "", -1)
				http.Redirect(w, r, "/", 303)
				return
			}
			if !user.Staff {
				r.Body = http.MaxBytesReader(w, r.Body, 4096)
				if r.ParseForm() != nil {
					http.Error(w, "Invalid request", 400)
					return
				}
				if !s.customerAllowed(r, user.ID) {
					http.Error(w, "This action is not available to your account", 403)
					return
				}
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, &user)))
	})
}

func (s *store) customerAllowed(r *http.Request, id string) bool {
	var table string
	switch r.URL.Path {
	case "/checkout", "/schedule", "/group", "/recurring":
		return true
	case "/advance":
		if r.FormValue("expected") != "Confirmed" || r.FormValue("next") != "Cancelled" {
			return false
		}
		table = "orders"
	case "/contribute":
		table = "group_orders"
	case "/cancel-plan":
		switch r.FormValue("kind") {
		case "scheduled":
			table = "future_orders"
		case "group":
			table = "group_orders"
		case "recurring":
			table = "recurring_rules"
		default:
			return false
		}
	default:
		return false
	}
	objectID, e := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if e != nil {
		return false
	}
	var allowed bool
	// Table is selected only from the fixed allowlist above, never user input.
	e = s.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=$1 AND owner_id=$2)", objectID, id).Scan(&allowed)
	return e == nil && allowed
}

func (a *authConfig) begin(w http.ResponseWriter, r *http.Request) {
	if a.verifier == nil {
		a.renderLogin(w, "Google sign-in is awaiting configuration.")
		return
	}
	state, e := randomToken()
	if e != nil {
		http.Error(w, "Try again", 503)
		return
	}
	nonce, e := randomToken()
	if e != nil {
		http.Error(w, "Try again", 503)
		return
	}
	verifier := oauth2.GenerateVerifier()
	a.cookie(w, "qb_oauth", state+"."+nonce+"."+verifier, 600)
	http.Redirect(w, r, a.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), 302)
}

func (s *store) googleCallback(a *authConfig, w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(readCookie(r, "qb_oauth"), ".")
	a.cookie(w, "qb_oauth", "", -1)
	if a.verifier == nil || len(parts) != 3 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(r.URL.Query().Get("state"))) != 1 || r.URL.Query().Get("code") == "" {
		a.renderLogin(w, "Sign-in expired or was cancelled. Please try again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	token, e := a.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(parts[2]))
	if e != nil {
		a.renderLogin(w, "Google sign-in failed. Try again.")
		return
	}
	encoded, ok := token.Extra("id_token").(string)
	if !ok {
		a.renderLogin(w, "Google did not return a verified identity.")
		return
	}
	identity, e := a.verifier.Verify(ctx, encoded)
	if e != nil || identity.Nonce != parts[1] {
		a.renderLogin(w, "Could not verify Google identity.")
		return
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		Name     string `json:"name"`
	}
	if e = identity.Claims(&claims); e != nil || !claims.Verified || claims.Email == "" || identity.Subject == "" {
		a.renderLogin(w, "A verified Google email is required.")
		return
	}
	id := "google:" + identity.Subject
	name := strings.TrimSpace(claims.Name)
	if name == "" {
		name = "QuickBite customer"
	}
	raw, e := randomToken()
	if e != nil {
		http.Error(w, "Try again", 503)
		return
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		http.Error(w, "Sign-in temporarily unavailable", 503)
		return
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `INSERT INTO app_users(id,email,display_name) VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET email=excluded.email,display_name=excluded.display_name`, id, strings.ToLower(claims.Email), name); e != nil {
		http.Error(w, "Sign-in temporarily unavailable", 503)
		return
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM app_sessions WHERE expires_at<=now()`); e != nil {
		http.Error(w, "Sign-in temporarily unavailable", 503)
		return
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO app_sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '7 days')`, tokenHash(raw), id); e != nil {
		http.Error(w, "Sign-in temporarily unavailable", 503)
		return
	}
	if e = tx.Commit(); e != nil {
		http.Error(w, "Sign-in temporarily unavailable", 503)
		return
	}
	a.cookie(w, a.sessionName(), raw, 7*24*60*60)
	http.Redirect(w, r, "/", 303)
}
