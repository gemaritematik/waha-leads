package authorize

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// maxFormBytes adalah batas badan POST.
const maxFormBytes = 16 << 10

const (
	msgBadRequest  = "Permintaan tidak dapat dibaca. Ulangi penyambungan dari ChatGPT."
	msgBadClient   = "Aplikasi (client_id) tidak dikenal atau sudah dihapus. Hapus lalu tambahkan ulang konektor di ChatGPT."
	msgBadRedirect = "Alamat kembali (redirect_uri) tidak terdaftar atau tidak diizinkan untuk aplikasi ini."
)

// pageError ditampilkan di halaman error 400. Dipakai selama klien dan
// redirect_uri belum terbukti sah, jadi tidak boleh ada redirect.
type pageError struct{ message string }

func (e *pageError) Error() string { return e.message }

// redirectError dikirim ke redirect_uri yang sudah lolos pemeriksaan.
type redirectError struct {
	redirectURI string
	state       string
	code        string
	description string // ASCII, tanpa mengulang input klien
}

func (e *redirectError) Error() string { return e.code + ": " + e.description }

// readParams membaca parameter dari query (GET, HEAD) atau badan form (POST).
// Query pada POST diabaikan. Error-nya bisa memuat input, jadi jangan dicatat.
func readParams(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	if r.Method != http.MethodPost {
		// Bukan r.URL.Query(): yang itu diam-diam membuang bagian yang rusak.
		return url.ParseQuery(r.URL.RawQuery)
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	if mediaType != "application/x-www-form-urlencoded" {
		return nil, errors.New("content-type tidak didukung")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	return r.PostForm, nil
}

// validate memeriksa parameter sesuai urutan tabel /authorize di dokumen
// rancangan. Error: *pageError, *redirectError, atau gangguan internal.
func (h *handler) validate(ctx context.Context, params url.Values) (core.AuthorizationRequest, error) {
	var req core.AuthorizationRequest

	clientID := params.Get(core.ParamClientID)
	if len(params[core.ParamClientID]) != 1 || clientID == "" || len(clientID) > core.MaxClientIDLen {
		return req, &pageError{msgBadClient}
	}
	client, err := h.d.Clients.GetClient(ctx, clientID)
	if errors.Is(err, core.ErrNotFound) {
		return req, &pageError{msgBadClient}
	}
	if err != nil {
		return req, err
	}

	redirectURI := params.Get(core.ParamRedirectURI)
	if len(params[core.ParamRedirectURI]) > 1 {
		return req, &pageError{msgBadRedirect}
	}
	if redirectURI == "" && len(client.RedirectURIs) == 1 {
		redirectURI = client.RedirectURIs[0]
	}
	if !slices.Contains(client.RedirectURIs, redirectURI) || !h.d.Policy.AllowsRedirect(redirectURI) {
		return req, &pageError{msgBadRedirect}
	}
	origin, host, ok := h.d.Policy.RedirectOrigin(redirectURI)
	if !ok {
		return req, &pageError{msgBadRedirect}
	}

	// Mulai dari sini redirect_uri sah; error boleh dikirim ke klien.
	state := params.Get(core.ParamState)
	fail := func(code, description string) (core.AuthorizationRequest, error) {
		return core.AuthorizationRequest{}, &redirectError{redirectURI, state, code, description}
	}
	// Karakter kontrol ditolak: browser mengubah baris baru menjadi CRLF saat
	// form dikirim, sehingga ikatan CSRF tidak akan pernah cocok. UTF-8 rusak
	// juga ditolak: browser mengirimnya kembali sebagai U+FFFD.
	if len(params[core.ParamState]) > 1 || len(state) > core.MaxStateLen || strings.ContainsFunc(state, isControl) || !utf8.ValidString(state) {
		state = ""
		return fail("invalid_request", "state dobel, terlalu panjang, atau memuat karakter yang tidak valid.")
	}
	for _, name := range []string{
		core.ParamResponseType, core.ParamCodeChallenge, core.ParamCodeChallengeMethod, core.ParamScope, core.ParamResource,
	} {
		if len(params[name]) > 1 {
			return fail("invalid_request", name+" dikirim lebih dari sekali.")
		}
	}
	switch params.Get(core.ParamResponseType) {
	case "code":
	case "":
		return fail("invalid_request", "response_type wajib diisi.")
	default:
		return fail("unsupported_response_type", "Hanya response_type=code yang didukung.")
	}
	challenge := params.Get(core.ParamCodeChallenge)
	if !h.d.Secrets.ValidChallenge(challenge) {
		return fail("invalid_request", "code_challenge (PKCE) wajib diisi dengan format S256.")
	}
	if params.Get(core.ParamCodeChallengeMethod) != "S256" {
		return fail("invalid_request", "code_challenge_method wajib S256.")
	}
	scope, ok := h.d.Policy.ResolveScope(params.Get(core.ParamScope))
	if !ok {
		return fail("invalid_scope", "Scope tidak dikenal.")
	}
	resource, ok := h.d.Policy.ResolveResource(params.Get(core.ParamResource))
	if !ok {
		return fail("invalid_target", "resource tidak dikenal oleh server ini.")
	}

	return core.AuthorizationRequest{
		Client:         client,
		RedirectURI:    redirectURI,
		RedirectOrigin: origin,
		RedirectHost:   host,
		State:          state,
		CodeChallenge:  challenge,
		Scope:          scope,
		Resource:       resource,
	}, nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
