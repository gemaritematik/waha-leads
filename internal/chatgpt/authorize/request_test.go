package authorize

import (
	"net/url"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Selama klien dan redirect_uri belum sah: halaman error, tidak pernah redirect.
func TestErrorTanpaRedirect(t *testing.T) {
	for name, set := range map[string]func(*env, url.Values){
		"client_id kosong":      func(_ *env, v url.Values) { v.Del("client_id") },
		"client_id dobel":       func(_ *env, v url.Values) { v.Add("client_id", "satu") },
		"client_id asing":       func(_ *env, v url.Values) { v.Set("client_id", "asing") },
		"redirect dobel":        func(_ *env, v url.Values) { v.Add("redirect_uri", callback) },
		"redirect dobel jahat":  func(_ *env, v url.Values) { v.Add("redirect_uri", "https://evil.example/") },
		"redirect asing":        func(_ *env, v url.Values) { v.Set("redirect_uri", "https://evil.example/") },
		"redirect beda akhiran": func(_ *env, v url.Values) { v.Set("redirect_uri", callback+"/") },
		"redirect beda huruf":   func(_ *env, v url.Values) { v.Set("redirect_uri", strings.ToUpper(callback)) },
		"redirect tambah query": func(_ *env, v url.Values) { v.Set("redirect_uri", callback+"?a=1") },
		"redirect milik lain":   func(_ *env, v url.Values) { v.Set("redirect_uri", "https://chatgpt.com/lain?a=1%20b&c") },
		"ditolak kebijakan":     func(e *env, _ url.Values) { e.denied[callback] = true },
		"kosong tapi ditolak":   func(e *env, v url.Values) { e.denied[callback] = true; v.Del("redirect_uri") },
		"kosong, klien punya 2": func(_ *env, v url.Values) { v.Set("client_id", "dua"); v.Del("redirect_uri") },
		"kosong, klien tanpa":   func(_ *env, v url.Values) { v.Set("client_id", "nol"); v.Del("redirect_uri") },
		"error lain ikut serta": func(_ *env, v url.Values) { v.Set("redirect_uri", "https://evil.example/"); v.Set("scope", "x") },
		"client_id terlalu panjang": func(e *env, v url.Values) {
			id := strings.Repeat("a", core.MaxClientIDLen+1)
			e.clients[id] = core.Client{ID: id, RedirectURIs: []string{callback}}
			v.Set("client_id", id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			v := params()
			set(e, v)
			e.wantErrorPage(e.get(v), 400)
			// Lewat POST hasilnya harus sama.
			e = newEnv(t)
			v = form()
			set(e, v)
			e.wantErrorPage(e.post(v), 400)
			if len(e.calls) != 0 {
				t.Errorf("panggilan %v", e.calls)
			}
		})
	}
	e := newEnv(t)
	e.wantErrorPage(e.send("GET", params().Encode()+"&x=%zz", "", ""), 400)
}

func TestErrorDenganRedirect(t *testing.T) {
	long := strings.Repeat("s", core.MaxStateLen+1)
	for _, c := range []struct {
		name, code string
		noState    bool
		set        func(url.Values)
	}{
		{"state dobel", "invalid_request", true, func(v url.Values) { v.Add("state", "lain") }},
		{"state terlalu panjang", "invalid_request", true, func(v url.Values) { v.Set("state", long) }},
		{"state baris baru", "invalid_request", true, func(v url.Values) { v.Set("state", "a\r\nSet-Cookie: x=1") }},
		{"state LF", "invalid_request", true, func(v url.Values) { v.Set("state", "a\n") }},
		{"state tab", "invalid_request", true, func(v url.Values) { v.Set("state", "a\tb") }},
		{"state NUL", "invalid_request", true, func(v url.Values) { v.Set("state", "\x00") }},
		{"state 0x1f", "invalid_request", true, func(v url.Values) { v.Set("state", "a\x1f") }},
		{"state DEL", "invalid_request", true, func(v url.Values) { v.Set("state", "a\x7f") }},
		{"state bukan UTF-8", "invalid_request", true, func(v url.Values) { v.Set("state", "a\xff") }},
		{"response_type dobel", "invalid_request", false, func(v url.Values) { v.Add("response_type", "code") }},
		{"challenge dobel", "invalid_request", false, func(v url.Values) { v.Add("code_challenge", challenge) }},
		{"method dobel", "invalid_request", false, func(v url.Values) { v.Add("code_challenge_method", "S256") }},
		{"scope dobel", "invalid_request", false, func(v url.Values) { v.Add("scope", "leads") }},
		{"resource dobel", "invalid_request", false, func(v url.Values) { v.Add("resource", "") }},
		{"response_type kosong", "invalid_request", false, func(v url.Values) { v.Del("response_type") }},
		{"response_type lain", "unsupported_response_type", false, func(v url.Values) { v.Set("response_type", "token") }},
		{"challenge kosong", "invalid_request", false, func(v url.Values) { v.Del("code_challenge") }},
		{"challenge salah", "invalid_request", false, func(v url.Values) { v.Set("code_challenge", "pendek") }},
		{"method kosong", "invalid_request", false, func(v url.Values) { v.Del("code_challenge_method") }},
		{"method plain", "invalid_request", false, func(v url.Values) { v.Set("code_challenge_method", "plain") }},
		{"scope lain", "invalid_scope", false, func(v url.Values) { v.Set("scope", "leads admin") }},
		{"resource lain", "invalid_target", false, func(v url.Values) { v.Set("resource", "https://lain.example/") }},
		// Urutan pemeriksaan.
		{"state sebelum lainnya", "invalid_request", true, func(v url.Values) { v.Add("state", "x"); v.Set("response_type", "token") }},
		{"dobel sebelum response_type", "invalid_request", false, func(v url.Values) { v.Set("response_type", "token"); v.Add("scope", "x") }},
		{"response_type sebelum PKCE", "unsupported_response_type", false, func(v url.Values) { v.Set("response_type", "token"); v.Del("code_challenge") }},
		{"PKCE sebelum scope", "invalid_request", false, func(v url.Values) { v.Del("code_challenge"); v.Set("scope", "x") }},
		{"scope sebelum resource", "invalid_scope", false, func(v url.Values) { v.Set("scope", "x"); v.Set("resource", "x") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			v := params()
			c.set(v)
			q := e.wantRedirect(e.get(v), callback+"?")
			if q.Get("error") != c.code || q.Has("code") {
				t.Errorf("query %v", q)
			}
			if q.Has("state") == c.noState || (!c.noState && q.Get("state") != "st-rahasia") {
				t.Errorf("state %q", q["state"])
			}
			desc := q.Get("error_description")
			if desc == "" || strings.ContainsFunc(desc, func(r rune) bool { return r < ' ' || r > '~' || r == '"' || r == '\\' }) {
				t.Errorf("error_description %q", desc)
			}
			if len(e.pages)+len(e.errMsgs) != 0 {
				t.Error("halaman ikut ditulis")
			}
			e.wantCleanLog()
		})
	}
}

func TestParameterOpsional(t *testing.T) {
	e := newEnv(t)
	v := params()
	v.Del("scope")
	v.Set("resource", "")
	v.Set("state", strings.Repeat("s", core.MaxStateLen))
	v["prompt"] = []string{"a", "b"} // parameter tak dikenal diabaikan
	p := e.wantForm(e.get(v), 200, "")
	if p.Request.Scope != "leads" || p.Request.Resource != issuer+core.PathMCP || len(p.Request.State) != core.MaxStateLen {
		t.Errorf("%+v", p.Request)
	}
}

func TestStateKembaliUtuh(t *testing.T) {
	state := "a b+c&d=e#f?g/%20\"\\é;'<漢"
	v := params()
	v.Set("state", state)
	v.Set("scope", "x")
	e := newEnv(t)
	w := e.get(v)
	if q := e.wantRedirect(w, callback); q.Get("state") != state {
		t.Errorf("state %q", q.Get("state"))
	}
	if loc := w.Header().Get("Location"); strings.ContainsAny(loc, " +#\r\n") {
		t.Errorf("location tidak di-escape: %q", loc)
	}
}

func TestQueryRedirectDipertahankan(t *testing.T) {
	uri := "https://chatgpt.com/lain?a=1%20b&c"
	v := params()
	v.Set("client_id", "dua")
	v.Set("redirect_uri", uri)
	v.Set("scope", "x")
	e := newEnv(t)
	e.wantRedirect(e.get(v), uri+"&error=invalid_scope&")

	one := []core.Param{{Name: "code", Value: "k"}}
	for in, want := range map[string]string{
		"https://h/p":      "https://h/p?code=k",
		"https://h/p?":     "https://h/p?code=k",
		"https://h/p?a=1":  "https://h/p?a=1&code=k",
		"https://h/p?a=1&": "https://h/p?a=1&code=k",
	} {
		if got := appendQuery(in, one); got != want {
			t.Errorf("appendQuery(%q) = %q", in, got)
		}
	}
}
