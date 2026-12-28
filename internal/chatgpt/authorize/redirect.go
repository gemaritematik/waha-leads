package authorize

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// redirect mengirim hasil ke redirectURI, yang WAJIB sudah lolos validate.
// state (bila ada) dan iss (RFC 9207) selalu ditambahkan. http.Redirect tidak
// dipakai karena menulis ulang URL di badan respons, termasuk kodenya.
func (h *handler) redirect(w http.ResponseWriter, redirectURI, state string, params ...core.Param) {
	if state != "" {
		params = append(params, core.Param{Name: core.ParamState, Value: state})
	}
	params = append(params, core.Param{Name: "iss", Value: h.d.Config.Issuer})

	head := w.Header()
	head.Set("Location", appendQuery(redirectURI, params))
	head.Set("Cache-Control", "no-store")
	head.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusSeeOther)
}

func (h *handler) redirectError(w http.ResponseWriter, e *redirectError) {
	h.redirect(w, e.redirectURI, e.state,
		core.Param{Name: "error", Value: e.code},
		core.Param{Name: "error_description", Value: e.description})
}

// appendQuery menambah parameter tanpa mengubah query yang sudah ada di uri.
func appendQuery(uri string, params []core.Param) string {
	var b strings.Builder
	b.WriteString(uri)
	sep := "?"
	if strings.Contains(uri, "?") {
		sep = "&"
		if strings.HasSuffix(uri, "?") || strings.HasSuffix(uri, "&") {
			sep = ""
		}
	}
	for _, p := range params {
		// Spasi sebagai %20, bukan "+", supaya terbaca benar oleh semua parser.
		b.WriteString(sep + p.Name + "=" + strings.ReplaceAll(url.QueryEscape(p.Value), "+", "%20"))
		sep = "&"
	}
	return b.String()
}
