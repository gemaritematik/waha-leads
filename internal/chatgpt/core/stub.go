package core

import "net/http"

// NotImplemented adalah handler 501 untuk kerangka. Hapus file ini dan
// ErrNotImplemented setelah semua paket selesai (tugas integrasi).
func NotImplemented() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusNotImplemented, map[string]string{"error": "not_implemented"})
	})
}
