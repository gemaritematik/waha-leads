package pages

import (
	"html"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func testConfig() core.Config {
	return core.Config{
		Issuer: "https://leads.example.com", Title: "WAHA Leads", Scope: core.DefaultScope,
		Permissions:   []string{"Membaca chat dan leads", "Mengirim pesan <WhatsApp>"},
		RedirectHosts: []string{"chatgpt.com", "chat.openai.com"},
		FormTTL:       core.DefaultFormTTL,
	}
}

func testPage() core.AuthorizePage {
	return core.AuthorizePage{
		Request: core.AuthorizationRequest{
			Client:      core.Client{ID: "wl_client_1", Name: "ChatGPT"},
			RedirectURI: "https://chatgpt.com/connector/cb?a=1&b=2", RedirectOrigin: "https://chatgpt.com", RedirectHost: "chatgpt.com",
			State: `s"><script>&+ é`, CodeChallenge: strings.Repeat("x", 43),
			Scope: "leads", Resource: "https://leads.example.com/mcp/chatgpt",
		},
		CSRFToken: "1.abc",
	}
}

func render(cfg core.Config, status int, p core.AuthorizePage) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	NewRenderer(cfg).Authorize(w, status, p)
	return w
}

var (
	hiddenRE = regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`)
	styleRE  = regexp.MustCompile(`<style nonce="([^"]+)">`)
)

func TestAuthorizeIsiHalaman(t *testing.T) {
	p := testPage()
	w := render(testConfig(), 200, p)
	body := w.Body.String()
	if w.Code != 200 {
		t.Errorf("status %d", w.Code)
	}
	for _, want := range []string{
		`<html lang="id">`, `name="viewport"`, "WAHA Leads", "ChatGPT", "Kembali ke: chatgpt.com",
		"<li>Membaca chat dan leads</li>", "<li>Mengirim pesan &lt;WhatsApp&gt;</li>",
		`<form method="post" action="` + core.PathAuthorize + `">`,
		`<label for="username">`, `<label for="password">`, `autocomplete="username"`, `autocomplete="current-password"`,
		`name="` + core.FieldUsername + `"`, `name="` + core.FieldPassword + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman tidak memuat %s", want)
		}
	}
	for _, bad := range []string{`role="alert"`, "<script", "javascript:", "<link", "<img", "src=", "style=", " onclick", "ZgotmplZ", "erverifikasi"} {
		if strings.Contains(body, bad) {
			t.Errorf("halaman memuat %q", bad)
		}
	}

	// Parameter tersembunyi harus kembali utuh, ditambah token CSRF.
	var got []core.Param
	for _, m := range hiddenRE.FindAllStringSubmatch(body, -1) {
		got = append(got, core.Param{Name: m[1], Value: html.UnescapeString(m[2])})
	}
	if want := append(p.Request.FormParams(), core.Param{Name: core.FieldCSRF, Value: p.CSRFToken}); !slices.Equal(got, want) {
		t.Errorf("parameter tersembunyi:\n%q\nmau\n%q", got, want)
	}
}

func TestAuthorizeTombol(t *testing.T) {
	body := render(testConfig(), 200, testPage()).Body.String()
	buttons := regexp.MustCompile(`<button[^>]*>[^<]*`).FindAllString(body, -1)
	if len(buttons) != 2 {
		t.Fatalf("tombol: %q", buttons)
	}
	// Tombol submit pertama dipakai saat Enter ditekan.
	for i, want := range []struct {
		value, label string
		noValidate   bool
	}{{core.DecisionApprove, "Izinkan", false}, {core.DecisionDeny, "Tolak", true}} {
		b := buttons[i]
		if !strings.Contains(b, `type="submit" name="`+core.FieldDecision+`" value="`+want.value+`"`) ||
			!strings.HasSuffix(b, ">"+want.label) || strings.Contains(b, "formnovalidate") != want.noValidate {
			t.Errorf("tombol %d: %s", i, b)
		}
	}
}

func TestAuthorizeNamaKlien(t *testing.T) {
	for name, want := range map[string]string{
		"":                          unnamedClient,
		"  ":                        unnamedClient,
		`<script>alert(1)</script>`: "&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		p := testPage()
		p.Request.Client.Name = name
		body := render(testConfig(), 200, p).Body.String()
		if !strings.Contains(body, "<bdi>"+want+"</bdi>") || strings.Contains(body, "<script") {
			t.Errorf("nama %q tidak tampil sebagai %q", name, want)
		}
	}
}

func TestAuthorizeError(t *testing.T) {
	p := testPage()
	p.Error = "Username atau password <salah>."
	p.Username = `adm"in`
	w := render(testConfig(), 422, p)
	body := w.Body.String()
	if w.Code != 422 {
		t.Errorf("status %d", w.Code)
	}
	if !strings.Contains(body, `role="alert">Username atau password &lt;salah&gt;.</p>`) {
		t.Error("pesan error tidak tampil dengan role=alert")
	}
	if !strings.Contains(body, `value="adm&#34;in"`) {
		t.Error("username tidak diisi ulang")
	}
	password := regexp.MustCompile(`<input type="password"[^>]*>`).FindString(body)
	if password == "" || strings.Contains(password, "value") {
		t.Errorf("isian password: %q", password)
	}
}

func checkHeaders(t *testing.T, w *httptest.ResponseRecorder, formAction string) {
	t.Helper()
	m := styleRE.FindStringSubmatch(w.Body.String())
	if m == nil {
		t.Fatal("style tanpa nonce")
	}
	for name, want := range map[string]string{
		"Content-Security-Policy": "default-src 'none'; style-src 'nonce-" + m[1] + "'; form-action " + formAction +
			"; base-uri 'none'; frame-ancestors 'none'",
		"Content-Type":           "text/html; charset=utf-8",
		"X-Frame-Options":        "DENY",
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
		"X-Robots-Tag":           "noindex",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, mau %q", name, got, want)
		}
	}
}

func TestHeader(t *testing.T) {
	const hosts = "https://chatgpt.com https://chat.openai.com"
	// Origin yang sudah ada di RedirectHosts tidak ditulis dua kali.
	w := render(testConfig(), 200, testPage())
	checkHeaders(t, w, "'self' "+hosts)
	if other := render(testConfig(), 200, testPage()); styleRE.FindString(other.Body.String()) == styleRE.FindString(w.Body.String()) {
		t.Error("nonce harus berbeda di setiap respons")
	}

	for origin, want := range map[string]string{
		"http://localhost:8123":        "'self' http://localhost:8123 " + hosts,
		"":                             "'self' " + hosts,
		"https://x; script-src *":      "'self' " + hosts,
		"https://x\r\nSet-Cookie: a=b": "'self' " + hosts,
	} {
		p := testPage()
		p.Request.RedirectOrigin = origin
		checkHeaders(t, render(testConfig(), 200, p), want)
	}
}

func TestHeaderPemanggilTetapAda(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("Retry-After", "30")
	w.Header().Set("Set-Cookie", "a=b")
	NewRenderer(testConfig()).Authorize(w, 429, testPage())
	if w.Code != 429 || w.Header().Get("Retry-After") != "30" || w.Header().Get("Set-Cookie") != "a=b" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
}

func TestHalamanError(t *testing.T) {
	w := httptest.NewRecorder()
	NewRenderer(testConfig()).Error(w, 400, "Klien <b>tidak</b> dikenal.")
	if w.Code != 400 {
		t.Errorf("status %d", w.Code)
	}
	checkHeaders(t, w, "'none'")
	body := w.Body.String()
	if !strings.Contains(body, `role="alert">Klien &lt;b&gt;tidak&lt;/b&gt; dikenal.</p>`) {
		t.Error("pesan tidak tampil atau tidak di-escape")
	}
	for _, bad := range []string{"<form", "<input", "<button", "<a ", "href"} {
		if strings.Contains(body, bad) {
			t.Errorf("halaman error memuat %q", bad)
		}
	}
}
