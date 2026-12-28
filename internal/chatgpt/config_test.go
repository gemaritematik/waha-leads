package chatgpt

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func envOptions(publicURL string, env map[string]string) Options {
	return Options{
		Getenv:      func(name string) string { return env[name] },
		PublicURL:   publicURL,
		Title:       "Waha Leads",
		Permissions: []string{"Membaca chat."},
	}
}

func TestLoadConfigBawaan(t *testing.T) {
	cfg, enabled, err := LoadConfig(envOptions("https://leads.example.com", nil))
	if err != nil || !enabled {
		t.Fatalf("enabled = %v, err = %v", enabled, err)
	}
	want := core.Config{
		Issuer: "https://leads.example.com", Title: "Waha Leads", Permissions: []string{"Membaca chat."},
		Scope: core.DefaultScope, RedirectHosts: []string{"chatgpt.com", "chat.openai.com"},
		AuthCodeTTL: core.DefaultAuthCodeTTL, FormTTL: core.DefaultFormTTL,
		AccessTokenTTL: core.DefaultAccessTokenTTL, RefreshTokenTTL: core.DefaultRefreshTokenTTL,
		UnusedClientTTL: core.DefaultUnusedClientTTL, MaxClients: core.DefaultMaxClients, ClientEvictAge: core.DefaultClientEvictAge,
		TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("10.0.0.0/8"),
			netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
		},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("cfg = %+v\nmau   %+v", cfg, want)
	}
}

func TestLoadConfigEnabled(t *testing.T) {
	for _, c := range []struct {
		value       string
		enabled, ok bool
	}{
		{"", true, true}, {"  ", true, true}, {"true", true, true}, {"1", true, true}, {" T ", true, true},
		{"false", false, true}, {"0", false, true}, {"F", false, true},
		{"ya", false, false}, {"on", false, false}, {"off", false, false},
	} {
		_, enabled, err := LoadConfig(envOptions("https://a.example", map[string]string{envEnabled: c.value}))
		if enabled != c.enabled || (err == nil) != c.ok {
			t.Errorf("%q: enabled = %v, err = %v", c.value, enabled, err)
		}
		if err != nil && !strings.Contains(err.Error(), envEnabled) {
			t.Errorf("%q: error tidak menyebut variabel: %v", c.value, err)
		}
	}

	// Mati: pengaturan lain tidak diperiksa.
	if _, enabled, err := LoadConfig(envOptions("", map[string]string{envEnabled: "false", envAccessTokenTTL: "x"})); enabled || err != nil {
		t.Errorf("mati: enabled = %v, err = %v", enabled, err)
	}
	if _, enabled, err := LoadConfig(Options{}); !enabled || err == nil {
		t.Errorf("tanpa Getenv: enabled = %v, err = %v", enabled, err)
	}
}

func TestLoadConfigPublicURL(t *testing.T) {
	for _, c := range []struct {
		url   string
		local bool
		want  string // "" = ditolak
	}{
		{"https://leads.example.com", false, "https://leads.example.com"},
		{" https://leads.example.com/ ", false, "https://leads.example.com"},
		{"HTTPS://Leads.Example.COM:443/", false, "https://leads.example.com"},
		{"https://leads.example.com:0443", false, "https://leads.example.com"},
		{"https://leads.example.com:80", false, "https://leads.example.com:80"},
		{"https://leads.example.com:8443", false, "https://leads.example.com:8443"},
		{"https://[2001:DB8::1]:8443", false, "https://[2001:db8::1]:8443"},
		{"", false, ""},
		{"leads.example.com", false, ""},
		{"https://", false, ""},
		{"https:leads.example.com", false, ""},
		{"ftp://leads.example.com", false, ""},
		{"http://leads.example.com", false, ""},
		{"http://leads.example.com", true, ""},
		{"https://leads.example.com/app", false, ""},
		{"https://leads.example.com//", false, ""},
		{"https://leads.example.com?", false, ""},
		{"https://leads.example.com?a=1", false, ""},
		{"https://leads.example.com#", false, ""},
		{"https://leads.example.com#x", false, ""},
		{"https://user:rahasia@leads.example.com", false, ""},
		{"https://user:rahasia@leads.example.com:port", false, ""},
		{"https://@leads.example.com", false, ""},
		{"https://leads.example.com:", false, ""},
		{"https://leads.example.com:0", false, ""},
		{"https://leads.example.com:70000", false, ""},
		{"https://leads.example.com.", false, ""},
		{"https://leads;x.example.com", false, ""},
		{"https://[fe80::1%25eth0]", false, ""},
		{"http://localhost:8080", false, ""},
		{"http://127.0.0.1", false, ""},
		{"http://localhost:8080", true, "http://localhost:8080"},
		{"HTTP://LocalHost:80/", true, "http://localhost"},
		{"http://localhost:443", true, "http://localhost:443"},
		{"http://127.0.0.1:8080", true, "http://127.0.0.1:8080"},
		{"http://[::1]:8080", true, "http://[::1]:8080"},
		{"http://127.0.0.2", true, ""},
		{"http://localhost.evil.com", true, ""},
	} {
		env := map[string]string{}
		if c.local {
			env[envAllowLocalhost] = "true"
		}
		cfg, enabled, err := LoadConfig(envOptions(c.url, env))
		if !enabled || cfg.Issuer != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q lokal=%v: issuer = %q, enabled = %v, err = %v; mau %q", c.url, c.local, cfg.Issuer, enabled, err, c.want)
		}
		if err != nil && (!strings.Contains(err.Error(), "PUBLIC_URL") || strings.Contains(err.Error(), "rahasia")) {
			t.Errorf("%q: pesan error: %v", c.url, err)
		}
	}
}

func TestLoadConfigNilaiValid(t *testing.T) {
	cfg, _, err := LoadConfig(envOptions("https://a.example", map[string]string{
		envRedirectHosts:   " ChatGPT.com , chatgpt.com,x-1.example.org",
		envAllowLocalhost:  "1",
		envAccessTokenTTL:  "24h",
		envRefreshTokenTTL: "2160h",
		envTrustedProxies:  "203.0.113.7, 10.1.2.3/8,2001:db8::1, ::ffff:192.0.2.9/120",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"chatgpt.com", "x-1.example.org"}; !reflect.DeepEqual(cfg.RedirectHosts, want) {
		t.Errorf("RedirectHosts = %v", cfg.RedirectHosts)
	}
	if !cfg.AllowLocalhostRedirects || cfg.AccessTokenTTL != 24*time.Hour || cfg.RefreshTokenTTL != 2160*time.Hour {
		t.Errorf("cfg = %+v", cfg)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("203.0.113.7/32"), netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("2001:db8::1/128"), netip.MustParsePrefix("192.0.2.0/24"),
	}
	if !reflect.DeepEqual(cfg.TrustedProxies, want) {
		t.Errorf("TrustedProxies = %v", cfg.TrustedProxies)
	}

	cfg, _, err = LoadConfig(envOptions("https://a.example", map[string]string{
		envTrustedProxies: "none", envAccessTokenTTL: "1m", envRefreshTokenTTL: "61s",
	}))
	if err != nil || len(cfg.TrustedProxies) != 0 || cfg.AccessTokenTTL != time.Minute {
		t.Errorf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestLoadConfigNilaiDitolak(t *testing.T) {
	for name, values := range map[string][]string{
		envRedirectHosts: {
			"https://chatgpt.com", "chatgpt.com:443", "chatgpt.com/cb", "*.chatgpt.com", "*", ",", "chatgpt.com,",
			"chatgpt.com.", "chatgpt..com", "-a.com", "user@chatgpt.com", "chat gpt.com", "127.0.0.1", "[::1]", "contoh\u00e9.com",
			strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 130) + "com", "a.com; script-src *",
		},
		envAllowLocalhost:  {"ya", "localhost"},
		envAccessTokenTTL:  {"satu jam", "3600", "59s", "24h1s", "-1h", "0"},
		envRefreshTokenTTL: {"30d", "1h", "30m", "2160h1s", "-1h"},
		envTrustedProxies: {
			"proxy.local", "10.0.0.0/33", "10.0.0.1,", "none,10.0.0.1", "10.0.0.1:80", "fe80::1%eth0",
			"0.0.0.0/0", "::/0", "::ffff:0.0.0.0/96",
		},
	} {
		for _, v := range values {
			cfg, enabled, err := LoadConfig(envOptions("https://a.example", map[string]string{name: v}))
			if err == nil || !enabled || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: enabled = %v, err = %v", name, v, enabled, err)
			}
			if !reflect.DeepEqual(cfg, core.Config{}) {
				t.Errorf("%s=%q: config harus kosong saat error", name, v)
			}
		}
	}
}

func TestLoadConfigMelaporkanSemuaMasalah(t *testing.T) {
	_, _, err := LoadConfig(envOptions("", map[string]string{envRedirectHosts: "*", envTrustedProxies: "x"}))
	for _, name := range []string{"PUBLIC_URL", envRedirectHosts, envTrustedProxies} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error tidak menyebut %s: %v", name, err)
		}
	}
}
