// Package chatgpt adalah connector ChatGPT: server MCP jarak jauh dengan OAuth 2.1.
//
// Paket ini tidak mengenal paket lain di repo. Host menyerahkan login, database,
// dan handler MCP lewat Options, lalu memanggil Mount dan Run. Rancangan ada di
// docs/chatgpt-connector.md.
package chatgpt

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Options diisi host. File ini milik fondasi; jangan diubah.
type Options struct {
	// Getenv membaca environment (os.Getenv). Nama variabel ada di dokumen.
	Getenv func(string) string
	// PublicURL adalah PUBLIC_URL host dan menjadi issuer OAuth.
	PublicURL string
	// Title dan Permissions tampil di halaman persetujuan.
	Title       string
	Permissions []string

	DB    *sql.DB
	Users core.UserAuthenticator
	// MCP adalah server MCP host. Connector sudah memeriksa token sebelum
	// memanggilnya; Principal ada di context (core.PrincipalFrom).
	MCP http.Handler
	Log *slog.Logger // nil = slog.Default()
	Now core.Clock   // nil = time.Now
}

// Mux adalah bagian http.ServeMux yang dibutuhkan Mount.
type Mux interface {
	Handle(pattern string, handler http.Handler)
}

// Status adalah keadaan modul setelah Setup.
type Status string

const (
	StatusDisabled    Status = "disabled"    // CHATGPT_ENABLED mati: tidak memasang route
	StatusUnavailable Status = "unavailable" // dinyalakan tapi gagal disiapkan: semua route 503
	StatusReady       Status = "ready"
)
