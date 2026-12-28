package pages

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

//go:embed authorize.html
var pageHTML string

var pageTemplate = template.Must(template.New("authorize").Parse(pageHTML))

const unnamedClient = "Aplikasi tanpa nama"

// pageData adalah isi template. Form nil = halaman error.
type pageData struct {
	Title string
	Nonce string
	Error string
	Form  *formData
}

type formData struct {
	Action       string
	ClientName   string
	RedirectHost string
	Permissions  []string
	Hidden       []core.Param
	Username     string
}

type renderer struct{ cfg core.Config }

// NewRenderer mengembalikan core.PageRenderer.
func NewRenderer(cfg core.Config) core.PageRenderer { return renderer{cfg} }

func (rd renderer) Authorize(w http.ResponseWriter, status int, p core.AuthorizePage) {
	name := strings.TrimSpace(p.Request.Client.Name)
	if name == "" {
		name = unnamedClient
	}
	rd.write(w, status, rd.formAction(p.Request.RedirectOrigin), pageData{
		Error: p.Error,
		Form: &formData{
			Action:       core.PathAuthorize,
			ClientName:   name,
			RedirectHost: p.Request.RedirectHost,
			Permissions:  rd.cfg.Permissions,
			Hidden:       append(p.Request.FormParams(), core.Param{Name: core.FieldCSRF, Value: p.CSRFToken}),
			Username:     p.Username,
		},
	})
}

func (rd renderer) Error(w http.ResponseWriter, status int, message string) {
	rd.write(w, status, "'none'", pageData{Error: message})
}

// formAction menyusun sumber form-action. Chrome memeriksanya juga untuk setiap
// redirect setelah POST, jadi tujuan redirect dan host lanjutannya harus ada.
func (rd renderer) formAction(origin string) string {
	sources := []string{"'self'"}
	add := func(s string) {
		// Nilai yang bisa menyisipkan sumber atau direktif lain tidak dipakai.
		if s != "" && !strings.ContainsAny(s, " \t\r\n;,'*") && !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	add(origin)
	for _, host := range rd.cfg.RedirectHosts {
		add("https://" + host)
	}
	return strings.Join(sources, " ")
}

func (rd renderer) write(w http.ResponseWriter, status int, formAction string, data pageData) {
	data.Title = rd.cfg.Title
	data.Nonce = rand.Text()

	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+data.Nonce+"'; form-action "+formAction+
		"; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")

	// Dirender ke buffer dulu supaya halaman tidak pernah terkirim setengah jadi.
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, data); err != nil {
		http.Error(w, "Terjadi gangguan di server.", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
