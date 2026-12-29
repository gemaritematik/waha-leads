package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/sodikinnaa/waha-leads/internal/ai"
	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

// Auto follow up: penyedia AI, persona, pengaturan, dan peninjauan draft.
func registerFollowUp(mux *http.ServeMux, a *app.App, adminOnly func(http.HandlerFunc) http.Handler) {
	reply := func(w http.ResponseWriter, v any, err error) {
		var test *app.ErrAITest
		switch {
		case errors.As(err, &test):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "unreachable": true})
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
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id tidak valid"})
				return
			}
			h(w, r, id)
		})
	}

	// Penyedia AI
	mux.Handle("GET /api/ai/providers", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		list, err := a.AIProviders(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"providers": list, "presets": ai.Presets})
	}))
	saveAI := func(w http.ResponseWriter, r *http.Request, id int64) {
		var in app.AIInput
		if !decode(w, r, &in) {
			return
		}
		in.ID = id
		out, err := a.SaveAI(r.Context(), in)
		reply(w, out, err)
	}
	mux.Handle("POST /api/ai/providers", adminOnly(func(w http.ResponseWriter, r *http.Request) { saveAI(w, r, 0) }))
	mux.Handle("PUT /api/ai/providers/{id}", withID(saveAI))
	mux.Handle("DELETE /api/ai/providers/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		reply(w, nil, a.DeleteAI(r.Context(), id))
	}))
	mux.Handle("POST /api/ai/providers/{id}/test", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		out, err := a.CheckAI(r.Context(), id)
		reply(w, out, err)
	}))
	mux.Handle("POST /api/ai/providers/{id}/main", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		out, err := a.SelectAI(r.Context(), id, "")
		reply(w, out, err)
	}))
	// Daftar model dari key yang baru diketik (atau key tersimpan kalau ada id).
	mux.Handle("POST /api/ai/models", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var in app.AIInput
		if !decode(w, r, &in) {
			return
		}
		list, err := a.AIModels(r.Context(), in)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": list})
	}))

	// Persona
	mux.Handle("GET /api/personas", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Store.ListPersonas(r.Context())
		reply(w, list, err)
	}))
	savePersona := func(w http.ResponseWriter, r *http.Request, id int64) {
		var p store.Persona
		if !decode(w, r, &p) {
			return
		}
		p.ID = id
		out, err := a.Store.SavePersona(r.Context(), p)
		reply(w, out, err)
	}
	mux.Handle("POST /api/personas", adminOnly(func(w http.ResponseWriter, r *http.Request) { savePersona(w, r, 0) }))
	mux.Handle("PUT /api/personas/{id}", withID(savePersona))
	mux.Handle("DELETE /api/personas/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		reply(w, nil, a.DeletePersona(r.Context(), id))
	}))
	// Contoh hasil; tidak menyimpan dan tidak mengirim apa pun.
	mux.Handle("POST /api/persona-preview", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			store.Persona
			LeadID int64 `json:"lead_id"`
		}
		if !decode(w, r, &in) {
			return
		}
		text, warn, err := a.TryPersona(r.Context(), in.Persona, in.LeadID)
		reply(w, map[string]string{"text": text, "warning": warn}, err)
	}))

	// Pengaturan dan draft
	status := func(w http.ResponseWriter, r *http.Request) {
		st, err := a.FollowUpStatus(r.Context())
		reply(w, st, err)
	}
	mux.Handle("GET /api/followup", adminOnly(status))
	mux.Handle("PUT /api/followup", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var cfg app.FollowUpConfig
		if !decode(w, r, &cfg) {
			return
		}
		if _, err := a.SetFollowUp(r.Context(), cfg); err != nil {
			writeErr(w, err)
			return
		}
		status(w, r)
	}))
	mux.Handle("POST /api/followup/drafts/{id}/approve", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		var in struct {
			Body string `json:"body"`
		}
		if !decode(w, r, &in) {
			return
		}
		reply(w, nil, a.ApproveFollowUp(r.Context(), id, in.Body))
	}))
	mux.Handle("POST /api/followup/drafts/{id}/discard", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		reply(w, nil, a.DiscardFollowUp(r.Context(), id))
	}))
}
