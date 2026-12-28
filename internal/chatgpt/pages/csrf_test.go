package pages

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type csrfFixture struct {
	core.CSRF
	now time.Time
}

func newCSRF(issuer string) *csrfFixture {
	f := &csrfFixture{now: time.Unix(1_800_000_000, 500)}
	cfg := testConfig()
	cfg.Issuer = issuer
	f.CSRF = NewCSRF(CSRFDeps{Config: cfg, Key: bytes.Repeat([]byte{7}, 32), Now: func() time.Time { return f.now }})
	return f
}

// issue membuka halaman dengan cookie yang sudah ada (boleh nil) dan
// mengembalikan token serta cookie yang dipasang (nil bila tidak ada).
func (f *csrfFixture) issue(t *testing.T, have *http.Cookie, binding string) (string, *http.Cookie) {
	t.Helper()
	r := httptest.NewRequest("GET", core.PathAuthorize, nil)
	if have != nil {
		r.AddCookie(have)
	}
	w := httptest.NewRecorder()
	token, err := f.Issue(w, r, binding)
	if err != nil {
		t.Fatal(err)
	}
	set := w.Result().Cookies()
	if len(set) == 0 {
		return token, nil
	}
	return token, set[0]
}

func post(cookie *http.Cookie, tokens ...string) *http.Request {
	r := httptest.NewRequest("POST", core.PathAuthorize, strings.NewReader(url.Values{core.FieldCSRF: tokens}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if err := r.ParseForm(); err != nil {
		panic(err)
	}
	return r
}

const issuer = "https://leads.example.com"

func TestCSRFCookie(t *testing.T) {
	for _, c := range []struct {
		issuer, name string
		secure       bool
	}{
		{issuer, "__Host-chatgpt_csrf", true},
		{"http://localhost:8080", "chatgpt_csrf", false},
	} {
		f := newCSRF(c.issuer)
		token, ck := f.issue(t, nil, "b")
		if ck == nil {
			t.Fatal("cookie tidak dipasang")
		}
		if ck.Name != c.name || ck.Secure != c.secure || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode ||
			ck.Path != "/" || ck.Domain != "" || len(ck.Value) != 64 {
			t.Errorf("cookie %s: %s", c.issuer, ck.Raw)
		}
		if !strings.HasPrefix(token, "1800000000.") {
			t.Errorf("token %q", token)
		}
		r := post(ck, token)
		r.Header.Set("Origin", c.issuer)
		if err := f.Verify(r, "b"); err != nil {
			t.Errorf("%s: %v", c.issuer, err)
		}
		if _, other := f.issue(t, nil, "b"); other.Value == ck.Value {
			t.Error("cookie harus acak")
		}
	}
}

func TestCSRFDuaTab(t *testing.T) {
	f := newCSRF(issuer)
	first, ck := f.issue(t, nil, "satu")
	f.now = f.now.Add(time.Minute)
	second, again := f.issue(t, ck, "dua")
	if again != nil {
		t.Error("cookie yang masih sah tidak boleh diganti")
	}
	if err := f.Verify(post(ck, first), "satu"); err != nil {
		t.Errorf("tab pertama: %v", err)
	}
	if err := f.Verify(post(ck, second), "dua"); err != nil {
		t.Errorf("tab kedua: %v", err)
	}
}

func TestCSRFCookieRusakDiganti(t *testing.T) {
	f := newCSRF(issuer)
	for _, v := range []string{"", "abc", strings.Repeat("z", 64), strings.Repeat("a", 62), strings.Repeat("a", 66)} {
		bad := &http.Cookie{Name: secureCookieName, Value: v}
		token, ck := f.issue(t, bad, "b")
		if ck == nil {
			t.Errorf("cookie %q tidak diganti", v)
			continue
		}
		if err := f.Verify(post(ck, token), "b"); err != nil {
			t.Errorf("cookie pengganti %q: %v", v, err)
		}
	}
}

func TestCSRFDitolak(t *testing.T) {
	f := newCSRF(issuer)
	token, ck := f.issue(t, nil, "b")
	_, otherCookie := f.issue(t, nil, "b")
	unix, mac, _ := strings.Cut(token, ".")
	insecure := &http.Cookie{Name: cookieName, Value: ck.Value}

	unparsed := httptest.NewRequest("POST", core.PathAuthorize, nil)
	unparsed.AddCookie(ck)
	inQuery := httptest.NewRequest("POST", core.PathAuthorize+"?"+url.Values{core.FieldCSRF: {token}}.Encode(), nil)
	inQuery.AddCookie(ck)
	_ = inQuery.ParseForm()

	for name, c := range map[string]struct {
		r       *http.Request
		binding string
	}{
		"binding lain":          {post(ck, token), "c"},
		"tanpa cookie":          {post(nil, token), "b"},
		"cookie lain":           {post(otherCookie, token), "b"},
		"cookie tanpa prefix":   {post(insecure, token), "b"},
		"tanpa token":           {post(ck), "b"},
		"token kosong":          {post(ck, ""), "b"},
		"token dobel":           {post(ck, token, token), "b"},
		"tanpa titik":           {post(ck, unix), "b"},
		"mac kosong":            {post(ck, unix+"."), "b"},
		"mac salah":             {post(ck, unix+"."+strings.Repeat("0", len(mac))), "b"},
		"waktu diubah":          {post(ck, "1800000001."+mac), "b"},
		"waktu bukan angka":     {post(ck, "x."+mac), "b"},
		"form belum dibaca":     {unparsed, "b"},
		"token hanya di query":  {inQuery, "b"},
		"token ditambah ekstra": {post(ck, token+"0"), "b"},
	} {
		if err := f.Verify(c.r, c.binding); !errors.Is(err, core.ErrInvalidCSRF) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Kunci proses lain (mis. setelah restart).
	other := NewCSRF(CSRFDeps{Config: testConfig(), Key: bytes.Repeat([]byte{8}, 32), Now: func() time.Time { return f.now }})
	if err := other.Verify(post(ck, token), "b"); !errors.Is(err, core.ErrInvalidCSRF) {
		t.Errorf("kunci lain: %v", err)
	}
	if err := f.Verify(post(ck, token), "b"); err != nil {
		t.Errorf("token asli: %v", err)
	}
}

func TestCSRFMasaBerlaku(t *testing.T) {
	f := newCSRF(issuer)
	token, ck := f.issue(t, nil, "b")
	issued := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		after time.Duration
		ok    bool
	}{
		{0, true}, {core.DefaultFormTTL - time.Second, true}, {core.DefaultFormTTL, false}, {24 * time.Hour, false}, {-time.Second, false},
	} {
		f.now = issued.Add(c.after)
		if err := f.Verify(post(ck, token), "b"); (err == nil) != c.ok {
			t.Errorf("setelah %v: %v", c.after, err)
		}
	}
}

func TestCSRFAsalRequest(t *testing.T) {
	f := newCSRF(issuer)
	token, ck := f.issue(t, nil, "b")
	for _, c := range []struct {
		header, value string
		ok            bool
	}{
		{"Sec-Fetch-Site", "same-origin", true},
		{"Sec-Fetch-Site", "same-site", false},
		{"Sec-Fetch-Site", "cross-site", false},
		{"Sec-Fetch-Site", "none", false},
		{"Sec-Fetch-Site", "", false},
		{"Origin", issuer, true},
		{"Origin", "null", true},
		{"Origin", "https://evil.example", false},
		{"Origin", "http://leads.example.com", false},
		{"Origin", issuer + ".evil.example", false},
		{"Origin", "", false},
	} {
		r := post(ck, token)
		r.Header.Set(c.header, c.value)
		if err := f.Verify(r, "b"); (err == nil) != c.ok {
			t.Errorf("%s: %q: %v", c.header, c.value, err)
		}
	}
	r := post(ck, token)
	r.Header.Set("Origin", "null")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if err := f.Verify(r, "b"); !errors.Is(err, core.ErrInvalidCSRF) {
		t.Errorf("Origin null lintas situs: %v", err)
	}
}

func TestCSRFKunciPendek(t *testing.T) {
	c := NewCSRF(CSRFDeps{Config: testConfig(), Key: []byte("pendek"), Now: time.Now})
	if _, err := c.Issue(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), "b"); err == nil {
		t.Error("Issue harus gagal")
	}
	if err := c.Verify(post(nil, "1.a"), "b"); !errors.Is(err, core.ErrInvalidCSRF) {
		t.Errorf("Verify: %v", err)
	}
}
