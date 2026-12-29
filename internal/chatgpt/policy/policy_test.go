package policy

import (
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const testResource = "https://leads.example.com/mcp/chatgpt"

func testPolicy(localhost bool) core.Policy {
	return New(core.Config{
		Issuer:                  "https://leads.example.com",
		Scope:                   core.DefaultScope,
		RedirectHosts:           []string{"chatgpt.com", "chat.openai.com"},
		AllowLocalhostRedirects: localhost,
	})
}

func TestRedirectDiterima(t *testing.T) {
	const base = "https://chatgpt.com/"
	for uri, host := range map[string]string{
		"https://chatgpt.com/connector_platform_oauth_redirect":      "chatgpt.com",
		"https://chat.openai.com/aip/g-1/oauth/callback":             "chat.openai.com",
		"https://chatgpt.com":                                        "chatgpt.com",
		"https://chatgpt.com/cb?a=1&b=%20":                           "chatgpt.com",
		"https://chatgpt.com/@nama":                                  "chatgpt.com",
		"HTTPS://ChatGPT.com/CB":                                     "chatgpt.com",
		base + strings.Repeat("a", core.MaxRedirectURILen-len(base)): "chatgpt.com",
	} {
		for _, localhost := range []bool{false, true} {
			p := testPolicy(localhost)
			origin, gotHost, ok := p.RedirectOrigin(uri)
			if !ok || !p.AllowsRedirect(uri) || gotHost != host || origin != "https://"+host {
				t.Errorf("%s (localhost=%v): %q %q %v", uri, localhost, origin, gotHost, ok)
			}
		}
	}
}

func TestRedirectDitolak(t *testing.T) {
	const base = "https://chatgpt.com/"
	for _, uri := range []string{
		"",
		"chatgpt.com/cb",
		"//chatgpt.com/cb",
		"/cb",
		"https:chatgpt.com/cb",
		"https:/chatgpt.com/cb",
		"https:///chatgpt.com/cb",
		"https://",
		"http://chatgpt.com",
		"http://chatgpt.com/cb",
		"ftp://chatgpt.com/cb",
		"javascript:alert(1)",
		"javascript://chatgpt.com/%0aalert(1)",
		"data:text/html,x",
		// Host lain yang mirip.
		"https://evil.com/cb",
		"https://chatgpt.com.evil.com",
		"https://evil.com/chatgpt.com",
		"https://evil.com?chatgpt.com",
		"https://evilchatgpt.com/cb",
		"https://sub.chatgpt.com/cb",
		"https://chatgpt.com./cb",
		"https://chatgpt.com.",
		"https://%63hatgpt.com/cb",
		"https://chatgpt%2ecom/cb",
		"https://chatgpt.com%2f.evil.com/cb",
		"https://chatgpt.com;evil.com/cb",
		// Userinfo.
		"https://chatgpt.com@evil.com",
		"https://chatgpt.com:x@evil.com/cb",
		"https://user@chatgpt.com/cb",
		"https://user:pass@chatgpt.com/cb",
		"https://@chatgpt.com/cb",
		"https://:@chatgpt.com/cb",
		// Port, termasuk port bawaan dan kosong.
		"https://chatgpt.com:8443",
		"https://chatgpt.com:443/cb",
		"https://chatgpt.com:/cb",
		"https://chatgpt.com:x/cb",
		// Fragment.
		"https://chatgpt.com/cb#x",
		"https://chatgpt.com/cb#",
		"https://chatgpt.com#@evil.com",
		// Karakter terlarang.
		"https://chatgpt.com\\@evil.com",
		"https://evil.com\\.chatgpt.com/cb",
		"https://chatgpt.com/a\\b",
		" https://chatgpt.com/cb",
		"https://chatgpt.com/cb ",
		"https://chatgpt.com/a b",
		"https://chatgpt.com/cb\n",
		"https://chatgpt.com/cb\r\nSet-Cookie:x",
		"java\tscript://chatgpt.com/",
		"https://chatgpt.com/\x00",
		"https://chatgpt.com/\x7f",
		"https://chatgpt.com/é",
		"https://chatgpt。com/cb",
		"https://chаtgpt.com/cb", // "а" Sirilik
		"https://chatgpt.com/%zz",
		base + strings.Repeat("a", core.MaxRedirectURILen-len(base)+1),
		// Localhost yang bukan localhost, atau port tidak sah.
		"http://localhost.evil.com/cb",
		"http://localhost@evil.com/cb",
		"http://user@localhost/cb",
		"http://localhost./cb",
		"http://127.0.0.1.evil.com/cb",
		"http://127.0.0.2/cb",
		"http://0.0.0.0/cb",
		"http://[::2]/cb",
		"http://[::1%25eth0]/cb",
		"http://::1/cb",
		"http://localhost:/cb",
		"http://localhost:0/cb",
		"http://localhost:65536/cb",
		"http://localhost:80:80/cb",
		"http://localhost:3000/cb#x",
		"ws://localhost/cb",
	} {
		for _, localhost := range []bool{false, true} {
			p := testPolicy(localhost)
			origin, host, ok := p.RedirectOrigin(uri)
			if ok || origin != "" || host != "" || p.AllowsRedirect(uri) {
				t.Errorf("%q (localhost=%v) harus ditolak: %q %q", uri, localhost, origin, host)
			}
		}
	}
}

func TestRedirectLocalhost(t *testing.T) {
	for uri, want := range map[string][2]string{
		"http://localhost/cb":           {"http://localhost", "localhost"},
		"http://LocalHost:3000/cb":      {"http://localhost:3000", "localhost:3000"},
		"https://localhost:65535/cb":    {"https://localhost:65535", "localhost:65535"},
		"http://127.0.0.1:8080/cb?x=1":  {"http://127.0.0.1:8080", "127.0.0.1:8080"},
		"http://[::1]/cb":               {"http://[::1]", "[::1]"},
		"http://[::1]:6274/oauth/debug": {"http://[::1]:6274", "[::1]:6274"},
	} {
		p := testPolicy(true)
		origin, host, ok := p.RedirectOrigin(uri)
		if !ok || !p.AllowsRedirect(uri) || origin != want[0] || host != want[1] {
			t.Errorf("%s: %q %q %v", uri, origin, host, ok)
		}
		if testPolicy(false).AllowsRedirect(uri) {
			t.Errorf("%s harus ditolak saat flag mati", uri)
		}
	}
}

func TestRedirectAllowlistKosong(t *testing.T) {
	p := New(core.Config{})
	for _, uri := range []string{"https://chatgpt.com/cb", "https:///cb", "https://"} {
		if p.AllowsRedirect(uri) {
			t.Errorf("%s harus ditolak", uri)
		}
	}
}

func TestResolveScope(t *testing.T) {
	p := testPolicy(false)
	for _, s := range []string{"", " ", "leads", "offline_access", "leads offline_access", "offline_access  leads", "leads leads"} {
		if got, ok := p.ResolveScope(s); !ok || got != core.DefaultScope {
			t.Errorf("%q: %q %v", s, got, ok)
		}
	}
	for _, s := range []string{"admin", "leads admin", "offline_access admin", "Leads", "leads,offline_access", "leads\toffline_access", "leads\n", "openid"} {
		if got, ok := p.ResolveScope(s); ok || got != "" {
			t.Errorf("%q harus ditolak: %q", s, got)
		}
	}
}

func TestResolveResource(t *testing.T) {
	p := testPolicy(false)
	for _, r := range []string{"", testResource, testResource + "/", "HTTPS://Leads.Example.COM/mcp/chatgpt"} {
		if got, ok := p.ResolveResource(r); !ok || got != testResource {
			t.Errorf("%q: %q %v", r, got, ok)
		}
	}
	for _, r := range []string{
		"/",
		"https://leads.example.com",
		"https://leads.example.com/",
		"https://leads.example.com/mcp",
		"https://leads.example.com/mcp/admin",
		"https://leads.example.com/mcp/ChatGPT",
		"https://leads.example.com/mcp%2Fchatgpt",
		"https://leads.example.com//mcp/chatgpt",
		"http://leads.example.com/mcp/chatgpt",
		"https://leads.example.org/mcp/chatgpt",
		"https://leads.example.com.evil.com/mcp/chatgpt",
		"https://leads.example.com:443/mcp/chatgpt",
		"https://user@leads.example.com/mcp/chatgpt",
		"https://leads.example.com@evil.com/mcp/chatgpt",
		testResource + "?",
		testResource + "?a=1",
		testResource + "#",
		testResource + "#x",
		testResource + "/x",
		testResource + "//",
		" " + testResource,
		testResource + " ",
		// "ſ" (U+017F) dianggap sama dengan "s" oleh EqualFold.
		"httpſ://leads.example.com/mcp/chatgpt",
		"httpſ://leads.example.com/mcp/chatgp",
	} {
		if got, ok := p.ResolveResource(r); ok || got != "" {
			t.Errorf("%q harus ditolak: %q", r, got)
		}
	}
}
