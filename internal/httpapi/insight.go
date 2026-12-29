package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

// audited mencatat tiap permintaan yang mengubah data ke audit log. Isi
// permintaan tidak ikut dicatat karena bisa memuat rahasia atau isi pesan.
func audited(a *app.App, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			h(w, r)
			return
		}
		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		h(rec, r)
		a.Audit(r.Context(), "dashboard", r.Method+" "+r.URL.Path, "", rec.status < 400, strconv.Itoa(rec.status))
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Intelijen leads, pemakaian AI, dan audit log.
func registerInsight(mux *http.ServeMux, a *app.App, adminOnly func(http.HandlerFunc) http.Handler) {
	reply := func(w http.ResponseWriter, v any, err error) {
		switch {
		case err != nil:
			writeErr(w, err)
		case v == nil:
			w.WriteHeader(http.StatusNoContent)
		default:
			writeJSON(w, http.StatusOK, v)
		}
	}
	withID := func(h func(w http.ResponseWriter, r *http.Request, id int64)) http.Handler {
		return adminOnly(func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				badRequest(w, "id tidak valid")
				return
			}
			h(w, r, id)
		})
	}
	status := func(w http.ResponseWriter, r *http.Request) {
		st, err := a.InsightStatus(r.Context())
		reply(w, st, err)
	}
	mux.Handle("GET /api/insights", adminOnly(status))
	mux.Handle("PUT /api/insights/config", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var cfg app.InsightConfig
		if !decode(w, r, &cfg) {
			return
		}
		if err := a.SetInsightConfig(r.Context(), cfg); err != nil {
			writeErr(w, err)
			return
		}
		status(w, r)
	}))
	mux.Handle("GET /api/leads/{id}/insight", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		out, err := a.LeadInsight(r.Context(), id)
		reply(w, out, err)
	}))
	mux.Handle("POST /api/leads/{id}/insight", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		out, err := a.AnalyzeLead(r.Context(), id)
		reply(w, out, err)
	}))
	mux.Handle("PUT /api/leads/{id}/memory", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		var in struct {
			Summary string       `json:"summary"`
			Facts   []store.Fact `json:"facts"`
		}
		if !decode(w, r, &in) {
			return
		}
		reply(w, nil, a.SaveMemory(r.Context(), id, in.Summary, in.Facts))
	}))
	mux.Handle("POST /api/leads/{id}/handover/done", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		reply(w, nil, a.Store.CloseHandover(r.Context(), id))
	}))
	// Kontak yang minta berhenti, dan yang masih perlu diputuskan orang.
	mux.Handle("GET /api/opt-outs", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Store.OptOuts(r.Context())
		reply(w, map[string]any{"entries": list}, err)
	}))
	mux.Handle("POST /api/opt-outs/{phone}/allow", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.AllowContact(r.Context(), r.PathValue("phone")))
	}))
	mux.Handle("POST /api/opt-outs/{phone}/confirm", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.Store.ConfirmOptOut(r.Context(), r.PathValue("phone")))
	}))
	mux.Handle("GET /api/ai/usage", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days <= 0 || days > 365 {
			days = 30
		}
		rows, err := a.Store.AIUsageSummary(r.Context(), time.Now().AddDate(0, 0, -days))
		reply(w, map[string]any{"days": days, "rows": rows}, err)
	}))
	mux.Handle("GET /api/audit", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		list, err := a.Store.AuditLog(r.Context(), max(before, 0), 100)
		reply(w, map[string]any{"entries": list}, err)
	}))
}
