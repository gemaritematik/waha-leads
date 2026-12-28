// Package clientip menentukan IP klien di belakang reverse proxy.
package clientip

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// unknown dipakai bila RemoteAddr bukan alamat IP (mis. soket Unix). Semua
// koneksi seperti itu berbagi satu batas laju.
const unknown = "0.0.0.0"

type resolver struct{ trusted []netip.Prefix }

// New mengembalikan core.ClientIPResolver.
func New(trusted []netip.Prefix) core.ClientIPResolver {
	return resolver{slices.Clone(trusted)}
}

// ClientIP hanya membaca X-Forwarded-For bila koneksi datang dari proxy
// tepercaya. Setiap proxy menambahkan alamat di kanan, jadi penelusuran dari
// kanan berhenti di alamat pertama yang tidak tepercaya; semua yang di kirinya
// bisa dipalsukan klien.
func (s resolver) ClientIP(r *http.Request) string {
	ip, ok := parseAddr(r.RemoteAddr)
	if !ok {
		return unknown
	}
	headers := r.Header.Values("X-Forwarded-For")
	for i := len(headers) - 1; i >= 0; i-- {
		rest, more := headers[i], true
		for more {
			if !s.isTrusted(ip) {
				return ip.String()
			}
			var part string
			if cut := strings.LastIndexByte(rest, ','); cut >= 0 {
				rest, part = rest[:cut], rest[cut+1:]
			} else {
				part, more = rest, false
			}
			next, ok := parseAddr(strings.TrimSpace(part))
			if !ok {
				return ip.String()
			}
			ip = next
		}
	}
	return ip.String()
}

func (s resolver) isTrusted(ip netip.Addr) bool {
	return slices.ContainsFunc(s.trusted, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// parseAddr menerima IP dengan atau tanpa port. Zona IPv6 dibuang supaya bisa
// dicocokkan dengan prefix.
func parseAddr(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		ap, err := netip.ParseAddrPort(s)
		if err != nil {
			return netip.Addr{}, false
		}
		addr = ap.Addr()
	}
	return addr.Unmap().WithZone(""), true
}
