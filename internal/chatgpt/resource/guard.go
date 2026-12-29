package resource

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type guard struct {
	GuardDeps
	originHosts map[string]bool // host Origin yang diterima, huruf kecil
}

// NewGuard melayani core.PathMCP dan meneruskan request yang sah ke d.Next.
// Urutan pemeriksaan mengikuti tabel /mcp/chatgpt di docs/chatgpt-connector.md.
func NewGuard(d GuardDeps) http.Handler {
	hosts := map[string]bool{}
	for _, h := range d.Config.RedirectHosts {
		hosts[strings.ToLower(h)] = true
	}
	if h := originHost(d.Config.Issuer); h != "" {
		hosts[h] = true
	}
	return &guard{GuardDeps: d, originHosts: hosts}
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.allowsOrigin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_origin"})
		return
	}

	// Token diperiksa sebelum method supaya GET/DELETE tanpa token tetap
	// mendapat 401 dan klien bisa menemukan alur OAuth.
	token, ok := bearerToken(r)
	if !ok {
		g.rejectToken(w)
		return
	}
	if token == "" {
		g.askToken(w)
		return
	}
	p, err := g.Verifier.VerifyAccess(r.Context(), token)
	if errors.Is(err, core.ErrInvalidToken) {
		g.rejectToken(w)
		return
	}
	if err != nil {
		g.Log.ErrorContext(r.Context(), "chatgpt: gagal memeriksa access token", "error", err)
		core.WriteOAuthError(w, core.ErrUnavailable())
		return
	}

	if p.Scope != g.Config.Scope {
		g.Log.WarnContext(r.Context(), "chatgpt: scope access token tidak cukup", "client_id", p.ClientID, "grant_id", p.GrantID)
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", `+g.metadataParam())
		writeError(w, http.StatusForbidden, "insufficient_scope", "Izin token tidak mencukupi.")
		return
	}
	if ok, retry := g.Limiter.Allow(core.BucketMCP, p.GrantID); !ok {
		core.WriteOAuthError(w, core.ErrTooManyRequests(retry))
		return
	}
	if r.Method != http.MethodPost {
		core.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}

	// Clone menyalin header, jadi request asli tidak ikut berubah. Token tidak
	// boleh sampai ke server MCP host.
	next := r.Clone(core.WithPrincipal(r.Context(), p))
	next.Header.Del("Authorization")
	g.Next.ServeHTTP(w, next)
}

// allowsOrigin mencegah DNS rebinding. Tanpa Origin (server ke server) boleh;
// bila ada, semua nilainya harus dari host yang dikenal. "null" ditolak karena
// tidak punya host.
func (g *guard) allowsOrigin(r *http.Request) bool {
	for _, origin := range r.Header.Values("Origin") {
		if !g.originHosts[originHost(origin)] {
			return false
		}
	}
	return true
}

// originHost mengambil host tanpa port, huruf kecil; "" bila bukan URL http(s).
func originHost(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// bearerToken membaca token hanya dari header Authorization. Token "" berarti
// tidak dikirim (termasuk skema lain). ok = false bila header-nya lebih dari
// satu: tidak jelas mana yang berlaku, jadi ditolak.
func bearerToken(r *http.Request) (token string, ok bool) {
	values := r.Header.Values("Authorization")
	if len(values) > 1 {
		return "", false
	}
	scheme, token, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", true
	}
	return strings.TrimSpace(token), true
}

func (g *guard) metadataParam() string {
	return `resource_metadata="` + g.Config.ResourceMetadataURL() + `"`
}

// askToken: belum ada token. Sesuai RFC 6750 §3.1 tantangannya tanpa kode error.
func (g *guard) askToken(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer "+g.metadataParam())
	writeError(w, http.StatusUnauthorized, "invalid_token", "Butuh access token OAuth.")
}

func (g *guard) rejectToken(w http.ResponseWriter) {
	const desc = "Token tidak valid atau kedaluwarsa."
	w.Header().Set("WWW-Authenticate", "Bearer "+g.metadataParam()+`, error="invalid_token", error_description="`+desc+`"`)
	writeError(w, http.StatusUnauthorized, "invalid_token", desc)
}

// writeError tidak memakai core.WriteOAuthError karena fungsi itu mengirim
// tantangan Basic untuk 401.
func writeError(w http.ResponseWriter, status int, code, desc string) {
	core.WriteJSON(w, status, map[string]string{"error": code, "error_description": desc})
}
