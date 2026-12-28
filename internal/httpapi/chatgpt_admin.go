package httpapi

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt"
)

// Menu ChatGPT di dashboard: status connector dan sambungan aktif.
func registerChatGPT(mux *http.ServeMux, m *chatgpt.Module, adminOnly func(http.HandlerFunc) http.Handler) {
	type connection struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		CreatedAt  int64  `json:"created_at"`
		LastUsedAt int64  `json:"last_used_at"` // 0 = belum pernah dipakai
	}
	mux.Handle("GET /api/chatgpt", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		list, err := m.Connections(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		out := make([]connection, 0, len(list))
		for _, c := range list {
			row := connection{ID: c.GrantID, Name: c.ClientName, CreatedAt: c.CreatedAt.Unix()}
			if !c.LastUsedAt.IsZero() {
				row.LastUsedAt = c.LastUsedAt.Unix()
			}
			out = append(out, row)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"status": m.Status(), "url": m.URL(), "connections": out})
	}))
	mux.Handle("DELETE /api/chatgpt/connections/{id}", adminOnly(func(w http.ResponseWriter, r *http.Request) {
		if err := m.Disconnect(r.Context(), r.PathValue("id")); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
