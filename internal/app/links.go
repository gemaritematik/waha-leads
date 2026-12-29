package app

import (
	"regexp"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// linkRe: calon link: berskema, berawalan www., atau domain polos seperti
// bit.ly/promo (juga alamat email). Domain polos disaring lagi di bareLink.
var linkRe = regexp.MustCompile(`(?i)[a-z][a-z0-9+-]*://\S+|www\.\S+|` +
	`((?:[\p{L}\p{N}._%+-]+@)?(?:[\p{L}\p{N}][\p{L}\p{M}\p{N}_-]*\.)+[\p{L}\p{N}][\p{L}\p{M}\p{N}_-]*)((?::\d+)?(?:[/?#\\]\S*)?)`)

// titleRe: gelar yang mirip domain, misalnya "S.Si", "M.Sc", atau "Dr.Ir".
var titleRe = regexp.MustCompile(`^(?:[A-Z][a-z]?\.)+[A-Z][A-Za-z]$`)

// findLinks mengembalikan link di teks dalam bentuk baku, supaya bisa
// dibandingkan utuh: tanpa http(s)://, www., garis miring dan tanda baca akhir.
func findLinks(text string) []string {
	var out []string
	for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
		u := m[0]
		if m[1] != "" {
			if u = bareLink(m[1], m[2]); u == "" {
				continue
			}
		}
		u = strings.TrimSuffix(strings.TrimRight(u, ".,!?;:)]}>\"'*~”’…"), "/")
		for _, p := range []string{"https://", "http://", "www."} {
			if len(u) > len(p) && strings.EqualFold(u[:len(p)], p) {
				u = u[len(p):]
			}
		}
		// Hanya nama domain yang tidak membedakan huruf besar.
		host := len(u)
		if i := strings.IndexAny(u, `/?#\`); i >= 0 {
			host = i
		}
		out = append(out, strings.ToLower(u[:host])+u[host:])
	}
	return out
}

// bareLink memotong kata yang menempel di belakang domain ("toko.com.Nanti"),
// atau mengembalikan "" kalau tidak ada akhiran domain yang dikenal.
func bareLink(host, tail string) string {
	for cut := false; ; cut = true {
		i := strings.LastIndexByte(host, '.')
		if i < 0 || strings.HasSuffix(host[:i], "@") {
			return ""
		}
		tld := host[i+1:]
		if !isTLD(tld) {
			// "toko.com-murah" atau "_toko.com_"
			if j := strings.IndexAny(tld, "-_"); j > 0 && isTLD(tld[:j]) {
				tld, cut = tld[:j], true
			} else {
				host = host[:i]
				continue
			}
		}
		if cut {
			tail = ""
		}
		if host = host[:i+1] + tld; tail == "" && titleRe.MatchString(host) {
			return ""
		}
		return host + tail
	}
}

func isTLD(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true // akhiran non-latin: biar orang yang mengecek
		}
	}
	_, icann := publicsuffix.PublicSuffix("contoh." + strings.ToLower(s))
	return icann
}
