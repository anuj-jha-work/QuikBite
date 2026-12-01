package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Order struct {
	MenuSummary                    string    `json:"menu_summary"`
	ID                             int64     `json:"id"`
	Quantity                       int       `json:"quantity"`
	Total                          int       `json:"total"`
	Status                         string    `json:"status"`
	PrepMinutes                    int       `json:"prep_minutes"`
	PromisedAt                     time.Time `json:"promised_at"`
	Courier                        string    `json:"courier,omitempty"`
	PickupMinutes                  int       `json:"pickup_minutes"`
	DeliveryMinutes                int       `json:"delivery_minutes"`
	ETA                            Estimate  `json:"eta"`
	Captured, Refunded, Refundable int64
}

func (s *store) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if s.db.PingContext(ctx) != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.Write([]byte("ready"))
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		var v snapshot
		var err error
		// Deliver the branded shell quickly; the browser loads live state behind it.
		if strings.Contains(r.Header.Get("Accept"), "text/html") && r.Header.Get("X-QuickBite-Data") != "1" && r.URL.Query().Get("data") != "1" {
			v.Loading = true
		} else {
			v, err = s.snapshot(r.Context())
		}
		if err != nil {
			slog.Warn("snapshot_failed")
			http.Error(w, "Database temporarily unavailable; retry shortly.", 503)
			return
		}
		if a := actor(r.Context()); a != nil {
			v.SignedIn = true
			v.UserName = a.Name
			v.Staff = a.Staff
		} else {
			v.Staff = true
		}
		var key [16]byte
		if _, err = rand.Read(key[:]); err != nil {
			http.Error(w, "Try again", 503)
			return
		}
		v.Key = hex.EncodeToString(key[:])
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err = page.Execute(w, v); err != nil {
			slog.Warn("render_failed")
		}
	})
	mux.HandleFunc("POST /checkout", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		qty, _ := strconv.Atoi(r.FormValue("quantity"))
		c, ok := makeCart(r.FormValue("cart"), qty)
		if !ok {
			http.Error(w, "Choose 1–10 valid portions", 400)
			return
		}
		o, status, err := s.checkoutCart(r.Context(), r.FormValue("key"), c)
		if err != nil {
			var dbErr *pq.Error
			if errors.As(err, &dbErr) {
				slog.Warn("checkout_failed", "status", status, "sqlstate", string(dbErr.Code), "constraint", dbErr.Constraint)
			} else {
				slog.Warn("checkout_failed", "status", status)
			}
		}
		if status >= 400 {
			http.Error(w, map[int]string{400: "Invalid quantity or request key", 409: "Insufficient stock or conflicting checkout key", 503: "Database unavailable; retry the same request"}[status], status)
			return
		}
		slog.Info("checkout", "order_id", o.ID, "quantity", o.Quantity, "status", status)
		if r.Header.Get("Accept") == "application/json" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(o)
			return
		}
		http.Redirect(w, r, "/", 303)
	})
	mux.HandleFunc("POST /advance", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		status, err := s.advance(r.Context(), id, r.FormValue("expected"), r.FormValue("next"))
		if err != nil {
			slog.Warn("transition_failed", "order_id", id)
		}
		if status != 200 {
			http.Error(w, "Transition rejected or temporarily unavailable", status)
			return
		}
		slog.Info("transition", "order_id", id, "state", r.FormValue("next"))
		http.Redirect(w, r, "/", 303)
	})
	mux.HandleFunc("POST /capacity", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		v, _ := strconv.Atoi(r.FormValue("capacity"))
		status, err := s.setCapacity(r.Context(), v)
		if err != nil || status != 200 {
			http.Error(w, "Capacity update failed", status)
			return
		}
		slog.Info("capacity_changed", "capacity", v)
		http.Redirect(w, r, "/", 303)
	})
	mux.HandleFunc("POST /courier", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		id, _ := strconv.Atoi(r.FormValue("id"))
		available, err := strconv.ParseBool(r.FormValue("available"))
		if err != nil {
			http.Error(w, "Invalid availability", 400)
			return
		}
		status, err := s.setCourier(r.Context(), id, available)
		if err != nil || status != 200 {
			http.Error(w, "Courier update failed", status)
			return
		}
		slog.Info("courier_availability", "courier_id", id, "available", available)
		http.Redirect(w, r, "/", 303)
	})
	mux.HandleFunc("POST /refund", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		amount, err := strconv.ParseInt(r.FormValue("amount"), 10, 64)
		if err != nil || amount < 1 || amount > 3500 {
			http.Error(w, "Enter a whole rupee refund", 400)
			return
		}
		status, err := s.refund(r.Context(), id, r.FormValue("key"), amount*100)
		if err != nil || status != 200 {
			http.Error(w, "Refund rejected or temporarily unavailable", status)
			return
		}
		slog.Info("simulated_refund", "order_id", id, "amount_minor", amount*100)
		http.Redirect(w, r, "/", 303)
	})
	mux.HandleFunc("POST /replay-payment", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
		status, err := s.replayCapture(r.Context(), id)
		if err != nil || status != 200 {
			http.Error(w, "Replay rejected", status)
			return
		}
		slog.Info("payment_callback_replay", "order_id", id)
		http.Redirect(w, r, "/", 303)
	})
	s.planningRoutes(mux)
	return mux
}

//go:embed page.html
var pageHTML string

//go:embed menu.html
var menuHTML string

var page = template.Must(template.New("demo").Funcs(template.FuncMap{
	"dishes":     func() []dish { return menu },
	"label":      presentationLabel,
	"portions":   portionLabel,
	"orderTitle": orderTitle,
	"next": func(s string) string {
		return map[string]string{"Confirmed": "Preparing", "Preparing": "Ready", "Assigned": "PickedUp", "PickedUp": "Delivered"}[s]
	},
	"clock":  func(t time.Time) string { return t.In(time.FixedZone("IST", 19800)).Format("3:04 PM IST") },
	"date":   func(t time.Time) string { return t.In(time.FixedZone("IST", 19800)).Format("02 Jan, 3:04 PM IST") },
	"money":  formatRupees,
	"rupees": func(n int) string { return formatIndianInteger(int64(n)) },
}).Parse(menuHTML + pageHTML))

func main() {
	loadLocalEnv()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := openStore(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
	defer s.db.Close()
	if err = s.migrate(ctx); err != nil {
		slog.Error("migration failed")
		os.Exit(1)
	}
	auth, err := newAuth(ctx)
	if err != nil {
		slog.Error("authentication configuration unavailable")
		os.Exit(1)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	slog.Info("starting persistent synthetic demo", "port", port)
	server := &http.Server{Addr: ":" + port, Handler: s.authHandler(auth, s.routes()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	if err = server.ListenAndServe(); err != nil {
		slog.Error("server stopped")
		os.Exit(1)
	}
}
