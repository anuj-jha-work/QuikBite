package main

import (
	"log/slog"
	"net/http"
	"strconv"
)

func (s *store) planningRoutes(mux *http.ServeMux) {
	post := func(path string, action func(*http.Request) (int, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if r.ParseForm() != nil {
				http.Error(w, "Invalid request", 400)
				return
			}
			status, err := action(r)
			if err != nil || status >= 400 {
				slog.Warn("planning_rejected", "operation", path, "status", status)
				http.Error(w, "Request rejected: check availability, cutoff or form values", status)
				return
			}
			slog.Info("planning_action", "operation", path, "status", status)
			http.Redirect(w, r, "/", 303)
		})
	}
	intField := func(r *http.Request, k string) int {
		v, e := strconv.Atoi(r.FormValue(k))
		if e != nil {
			return -1
		}
		return v
	}
	idField := func(r *http.Request) int64 { v, _ := strconv.ParseInt(r.FormValue("id"), 10, 64); return v }
	post("/schedule", func(r *http.Request) (int, error) {
		return s.schedule(r.Context(), r.FormValue("key"), intField(r, "quantity"), intField(r, "delay"))
	})
	post("/group", func(r *http.Request) (int, error) {
		return s.createGroup(r.Context(), r.FormValue("key"), intField(r, "delay"))
	})
	post("/contribute", func(r *http.Request) (int, error) {
		return s.contribute(r.Context(), idField(r), r.FormValue("participant"), intField(r, "quantity"))
	})
	post("/recurring", func(r *http.Request) (int, error) {
		return s.createRecurring(r.Context(), r.FormValue("key"), intField(r, "quantity"), intField(r, "delay"), intField(r, "interval"))
	})
	post("/cancel-plan", func(r *http.Request) (int, error) { return s.cancelPlan(r.Context(), r.FormValue("kind"), idField(r)) })
	post("/scheduler", func(r *http.Request) (int, error) { return s.runScheduler(r.Context(), intField(r, "advance")) })
	post("/inventory", func(r *http.Request) (int, error) {
		dishID := r.FormValue("dish")
		if dishID == "" {
			dishID = "paneer"
		}
		return s.adjustDishStock(r.Context(), r.FormValue("key"), r.FormValue("kind"), dishID, intField(r, "quantity"))
	})
}
