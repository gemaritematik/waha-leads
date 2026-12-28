package pages

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	cookieName = "chatgpt_csrf"
	// Prefix __Host- membuat browser menolak cookie dari subdomain lain.
	secureCookieName = "__Host-" + cookieName

	cookieBytes = 32
	minKeyBytes = 32
)

type csrf struct{ d CSRFDeps }

// NewCSRF mengembalikan core.CSRF.
func NewCSRF(d CSRFDeps) core.CSRF { return csrf{d} }

func (c csrf) Issue(w http.ResponseWriter, r *http.Request, binding string) (string, error) {
	if len(c.d.Key) < minKeyBytes {
		return "", errors.New("chatgpt: kunci CSRF kurang dari 32 byte")
	}
	// Cookie lama dipakai lagi supaya form di tab lain tetap berlaku.
	cookie, ok := c.cookie(r)
	if !ok {
		raw := make([]byte, cookieBytes)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		cookie = hex.EncodeToString(raw)
		http.SetCookie(w, &http.Cookie{
			Name: c.cookieName(), Value: cookie, Path: "/",
			Secure: c.secure(), HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	}
	issued := strconv.FormatInt(c.d.Now().Unix(), 10)
	return issued + "." + c.mac(issued, cookie, binding), nil
}

func (c csrf) Verify(r *http.Request, binding string) error {
	if len(c.d.Key) < minKeyBytes || !c.sameOrigin(r) {
		return core.ErrInvalidCSRF
	}
	cookie, ok := c.cookie(r)
	values := r.PostForm[core.FieldCSRF]
	if !ok || len(values) != 1 {
		return core.ErrInvalidCSRF
	}
	issued, mac, _ := strings.Cut(values[0], ".")
	if !hmac.Equal([]byte(mac), []byte(c.mac(issued, cookie, binding))) {
		return core.ErrInvalidCSRF
	}
	unix, err := strconv.ParseInt(issued, 10, 64)
	if err != nil {
		return core.ErrInvalidCSRF
	}
	if age := c.d.Now().Sub(time.Unix(unix, 0)); age < 0 || age >= c.d.Config.FormTTL {
		return core.ErrInvalidCSRF
	}
	return nil
}

// sameOrigin memeriksa header asal yang dikirim browser; header yang tidak ada
// dilewati. Origin "null" wajar karena halaman memakai Referrer-Policy: no-referrer.
func (c csrf) sameOrigin(r *http.Request) bool {
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site != "same-origin" {
			return false
		}
	}
	for _, origin := range r.Header.Values("Origin") {
		if origin != "null" && origin != c.d.Config.Issuer {
			return false
		}
	}
	return true
}

// mac mengikat waktu, cookie, dan permintaan. Issue hanya menandatangani waktu
// berupa angka dan cookie heksadesimal, jadi "\n" cukup sebagai pemisah.
func (c csrf) mac(issued, cookie, binding string) string {
	m := hmac.New(sha256.New, c.d.Key)
	m.Write([]byte(issued + "\n" + cookie + "\n" + binding))
	return hex.EncodeToString(m.Sum(nil))
}

// cookie mengembalikan nilai cookie bila formatnya benar.
func (c csrf) cookie(r *http.Request) (string, bool) {
	ck, err := r.Cookie(c.cookieName())
	if err != nil {
		return "", false
	}
	raw, err := hex.DecodeString(ck.Value)
	return ck.Value, err == nil && len(raw) == cookieBytes
}

// secure hanya mati untuk issuer http (uji lokal).
func (c csrf) secure() bool { return !strings.HasPrefix(c.d.Config.Issuer, "http://") }

func (c csrf) cookieName() string {
	if c.secure() {
		return secureCookieName
	}
	return cookieName
}
