package policy

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// scopeOffline diminta sebagian klien untuk refresh token. Refresh token selalu
// diberikan, jadi scope ini diterima tetapi tidak dicatat.
const scopeOffline = "offline_access"

// localHosts ditulis seperti di URI: IPv6 memakai kurung siku.
var localHosts = []string{"localhost", "127.0.0.1", "[::1]"}

type rules struct{ cfg core.Config }

// New mengembalikan core.Policy.
func New(cfg core.Config) core.Policy { return rules{cfg} }

func (p rules) AllowsRedirect(uri string) bool {
	_, _, ok := p.RedirectOrigin(uri)
	return ok
}

func (p rules) RedirectOrigin(uri string) (origin, host string, ok bool) {
	if len(uri) > core.MaxRedirectURILen || !plainURI(uri) {
		return "", "", false
	}
	u, err := url.Parse(uri)
	if err != nil || u.Host == "" || u.User != nil {
		return "", "", false
	}
	host = strings.ToLower(u.Host) // termasuk port; url.Parse sudah mengecilkan scheme
	if !p.allowsHost(u.Scheme, host, u.Port()) {
		return "", "", false
	}
	return u.Scheme + "://" + host, host, true
}

// allowsHost membandingkan host apa adanya, jadi "chatgpt.com:443",
// "chatgpt.com:", dan "chatgpt.com." tidak sama dengan "chatgpt.com".
func (p rules) allowsHost(scheme, host, port string) bool {
	if scheme == "https" && port == "" && slices.Contains(p.cfg.RedirectHosts, host) {
		return true
	}
	if !p.cfg.AllowLocalhostRedirects || (scheme != "http" && scheme != "https") {
		return false
	}
	if port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
		host = strings.TrimSuffix(host, ":"+port)
	}
	return slices.Contains(localHosts, host)
}

// plainURI menolak karakter yang bisa dibaca berbeda oleh browser dan url.Parse
// (spasi, kontrol, non-ASCII, backslash), serta fragment walaupun kosong.
func plainURI(uri string) bool {
	for i := 0; i < len(uri); i++ {
		if c := uri[i]; c <= ' ' || c >= 0x7f || c == '\\' || c == '#' {
			return false
		}
	}
	return true
}

func (p rules) ResolveScope(requested string) (scope string, ok bool) {
	// Pemisah scope hanya spasi (RFC 6749 §3.3), jadi bukan strings.Fields.
	for _, s := range strings.Split(requested, " ") {
		if s != "" && s != scopeOffline && s != p.cfg.Scope {
			return "", false
		}
	}
	return p.cfg.Scope, true
}

func (p rules) ResolveResource(requested string) (resource string, ok bool) {
	want := p.cfg.ResourceURL()
	if requested == "" {
		return want, true
	}
	// Dibandingkan sebagai teks, tanpa url.Parse: query, fragment, userinfo, dan
	// path ber-escape otomatis berbeda. Hanya bagian issuer (scheme dan host)
	// yang mengabaikan huruf besar.
	got, n := strings.TrimSuffix(requested, "/"), len(p.cfg.Issuer)
	if len(got) != len(want) || !strings.EqualFold(got[:n], want[:n]) || got[n:] != want[n:] {
		return "", false
	}
	return want, true
}
