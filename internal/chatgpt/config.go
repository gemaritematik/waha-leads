package chatgpt

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Nama variabel environment.
const (
	envEnabled         = "CHATGPT_ENABLED"
	envRedirectHosts   = "CHATGPT_REDIRECT_HOSTS"
	envAllowLocalhost  = "CHATGPT_ALLOW_LOCALHOST_REDIRECTS"
	envAccessTokenTTL  = "CHATGPT_ACCESS_TOKEN_TTL"
	envRefreshTokenTTL = "CHATGPT_REFRESH_TOKEN_TTL"
	envTrustedProxies  = "CHATGPT_TRUSTED_PROXIES"
)

const (
	defaultRedirectHosts  = "chatgpt.com,chat.openai.com"
	defaultTrustedProxies = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7"

	minAccessTokenTTL  = time.Minute
	maxAccessTokenTTL  = 24 * time.Hour
	maxRefreshTokenTTL = 90 * 24 * time.Hour
)

// LoadConfig membaca env CHATGPT_* dan memvalidasinya. enabled mengikuti
// CHATGPT_ENABLED walaupun err terisi: kosong = menyala, bukan boolean = mati
// dengan err. Semua masalah dilaporkan sekaligus. Pesan error menyebut nama
// variabel, tetapi tidak mengulang nilainya karena error ini masuk log.
func LoadConfig(o Options) (cfg core.Config, enabled bool, err error) {
	if o.Getenv == nil {
		return core.Config{}, true, errors.New("Options.Getenv belum diisi")
	}
	env := func(name string) string { return strings.TrimSpace(o.Getenv(name)) }

	enabled, err = parseBool(envEnabled, env(envEnabled), true)
	if err != nil || !enabled {
		return core.Config{}, false, err
	}

	var errs []error
	note := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	cfg = core.Config{
		Title:           o.Title,
		Permissions:     slices.Clone(o.Permissions),
		Scope:           core.DefaultScope,
		AuthCodeTTL:     core.DefaultAuthCodeTTL,
		FormTTL:         core.DefaultFormTTL,
		UnusedClientTTL: core.DefaultUnusedClientTTL,
		MaxClients:      core.DefaultMaxClients,
		ClientEvictAge:  core.DefaultClientEvictAge,
	}
	cfg.AllowLocalhostRedirects, err = parseBool(envAllowLocalhost, env(envAllowLocalhost), false)
	note(err)
	cfg.Issuer, err = parseIssuer(o.PublicURL, cfg.AllowLocalhostRedirects)
	note(err)
	cfg.RedirectHosts, err = parseHosts(env(envRedirectHosts))
	note(err)
	cfg.TrustedProxies, err = parseProxies(env(envTrustedProxies))
	note(err)

	cfg.AccessTokenTTL, err = parseTTL(envAccessTokenTTL, env(envAccessTokenTTL), core.DefaultAccessTokenTTL)
	if err == nil && (cfg.AccessTokenTTL < minAccessTokenTTL || cfg.AccessTokenTTL > maxAccessTokenTTL) {
		err = fmt.Errorf("%s harus antara 1m dan 24h", envAccessTokenTTL)
	}
	note(err)
	cfg.RefreshTokenTTL, err = parseTTL(envRefreshTokenTTL, env(envRefreshTokenTTL), core.DefaultRefreshTokenTTL)
	if err == nil && (cfg.RefreshTokenTTL <= cfg.AccessTokenTTL || cfg.RefreshTokenTTL > maxRefreshTokenTTL) {
		err = fmt.Errorf("%s harus lebih lama dari %s dan maksimal 2160h", envRefreshTokenTTL, envAccessTokenTTL)
	}
	note(err)

	if len(errs) > 0 {
		return core.Config{}, true, errors.Join(errs...)
	}
	return cfg, true, nil
}

func parseBool(name, value string, def bool) (bool, error) {
	if value == "" {
		return def, nil
	}
	v, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s harus true atau false", name)
	}
	return v, nil
}

func parseTTL(name, value string, def time.Duration) (time.Duration, error) {
	if value == "" {
		return def, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s bukan durasi yang valid, contoh: 1h", name)
	}
	return d, nil
}

// parseIssuer menormalkan PUBLIC_URL menjadi origin persis seperti header Origin
// browser: huruf kecil, tanpa port bawaan dan tanpa garis miring di akhir. Paket
// lain membandingkannya sebagai string.
func parseIssuer(raw string, allowLocal bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("PUBLIC_URL wajib diisi")
	}
	// Error url.Parse memuat URL-nya (bisa berisi password), jadi tidak diteruskan.
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("PUBLIC_URL bukan URL yang valid")
	}
	if u.User != nil || strings.ContainsAny(raw, "?#@") || u.Path != "" && u.Path != "/" {
		return "", errors.New("PUBLIC_URL harus berupa origin saja, tanpa path, query, fragment, atau userinfo")
	}

	host := strings.ToLower(u.Hostname())
	ip, ipErr := netip.ParseAddr(host)
	isIP := ipErr == nil && ip.Zone() == ""
	if !isIP && !validHostname(host) {
		return "", errors.New("PUBLIC_URL memuat nama host yang tidak valid")
	}
	defaultPort := uint64(443)
	switch u.Scheme {
	case "https":
	case "http":
		if !allowLocal || host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", fmt.Errorf("PUBLIC_URL harus memakai https (http hanya untuk localhost bila %s=true)", envAllowLocalhost)
		}
		defaultPort = 80
	default:
		return "", errors.New("PUBLIC_URL harus memakai https")
	}
	port := defaultPort
	if u.Port() != "" || strings.HasSuffix(u.Host, ":") {
		port, err = strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return "", errors.New("PUBLIC_URL memuat port yang tidak valid")
		}
	}

	if isIP && ip.Is6() {
		host = "[" + ip.String() + "]"
	}
	if port != defaultPort {
		host += ":" + strconv.FormatUint(port, 10)
	}
	return u.Scheme + "://" + host, nil
}

// parseHosts mengembalikan nama host huruf kecil tanpa duplikat.
func parseHosts(value string) ([]string, error) {
	if value == "" {
		value = defaultRedirectHosts
	}
	var out []string
	for i, host := range strings.Split(value, ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		_, ipErr := netip.ParseAddr(host)
		if !validHostname(host) || ipErr == nil {
			return nil, fmt.Errorf("%s: entri ke-%d harus nama host saja, tanpa scheme, port, path, atau *", envRedirectHosts, i+1)
		}
		if !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out, nil
}

func parseProxies(value string) ([]netip.Prefix, error) {
	if value == "" {
		value = defaultTrustedProxies
	}
	if strings.EqualFold(value, "none") {
		return nil, nil
	}
	var out []netip.Prefix
	for i, item := range strings.Split(value, ",") {
		p, ok := parsePrefix(strings.TrimSpace(item))
		if !ok {
			return nil, fmt.Errorf("%s: entri ke-%d harus IP atau CIDR", envTrustedProxies, i+1)
		}
		// Mempercayai semua alamat membuat X-Forwarded-For bisa dipalsukan
		// siapa saja dan mematikan batas login per IP.
		if p.Bits() == 0 {
			return nil, fmt.Errorf("%s: entri ke-%d mencakup semua alamat", envTrustedProxies, i+1)
		}
		out = append(out, p)
	}
	return out, nil
}

// parsePrefix menerima IP atau CIDR. IPv4-mapped IPv6 diubah ke IPv4 karena
// clientip juga membandingkan alamat dalam bentuk itu.
func parsePrefix(s string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		addr, err := netip.ParseAddr(s)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, false
		}
		p = netip.PrefixFrom(addr, addr.BitLen())
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked(), true
}

// validHostname memeriksa nama host huruf kecil (RFC 1123), tanpa titik di akhir.
func validHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range []byte(label) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}
