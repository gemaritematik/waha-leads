package authorize

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	msgFormExpired = "Formulir kedaluwarsa. Silakan ulangi."
	msgBadDecision = "Pilihan tidak dikenal. Pilih Izinkan atau Tolak."
	msgTooMany     = "Terlalu banyak percobaan login. Coba lagi nanti."
	msgBadLogin    = "Username atau password salah."
	msgInternal    = "Terjadi gangguan di server. Coba lagi nanti."
)

type handler struct{ d Deps }

// New melayani core.PathAuthorize (GET, HEAD, dan POST).
func New(d Deps) http.Handler { return &handler{d} }

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		core.WriteMethodNotAllowed(w, http.MethodGet, http.MethodHead, http.MethodPost)
		return
	}

	params, err := readParams(w, r)
	if err != nil {
		h.d.Pages.Error(w, http.StatusBadRequest, msgBadRequest)
		return
	}
	req, err := h.validate(r.Context(), params)
	if err != nil {
		var page *pageError
		var redir *redirectError
		switch {
		case errors.As(err, &page):
			h.d.Pages.Error(w, http.StatusBadRequest, page.message)
		case errors.As(err, &redir):
			h.redirectError(w, redir)
		default:
			h.internalError(w, "membaca klien", err)
		}
		return
	}

	if r.Method == http.MethodPost {
		h.submit(w, r, req)
		return
	}
	h.page(w, r, http.StatusOK, req, "", "")
}

// submit memproses form. req berasal dari badan form dan sudah divalidasi ulang.
func (h *handler) submit(w http.ResponseWriter, r *http.Request, req core.AuthorizationRequest) {
	if err := h.d.CSRF.Verify(r, req.Binding()); err != nil {
		if !errors.Is(err, core.ErrInvalidCSRF) {
			h.internalError(w, "memeriksa form", err)
			return
		}
		// Asal form tidak terbukti, jadi username kirimannya tidak diisi ulang.
		h.page(w, r, http.StatusForbidden, req, "", msgFormExpired)
		return
	}

	ip := h.d.ClientIP.ClientIP(r)
	log := h.d.Log.With("client_id", req.Client.ID, "ip", ip)
	username := r.PostForm.Get(core.FieldUsername)

	decision := r.PostForm.Get(core.FieldDecision)
	if len(r.PostForm[core.FieldDecision]) > 1 {
		decision = "" // dua keputusan sekaligus = tidak jelas
	}
	switch decision {
	case core.DecisionApprove:
	case core.DecisionDeny:
		log.Info("chatgpt: sambungan ditolak pengguna")
		h.redirectError(w, &redirectError{req.RedirectURI, req.State, "access_denied", "Pengguna menolak akses."})
		return
	default:
		h.page(w, r, http.StatusBadRequest, req, username, msgBadDecision)
		return
	}

	ok, retry := h.d.Limiter.Allow(core.BucketLogin, ip)
	if ok {
		ok, retry = h.d.Limiter.Allow(core.BucketLoginGlobal, "")
	}
	if !ok {
		log.Warn("chatgpt: login gagal", "alasan", "batas_laju")
		w.Header().Set("Retry-After", retrySeconds(retry))
		h.page(w, r, http.StatusTooManyRequests, req, username, msgTooMany)
		return
	}

	user, err := h.d.Users.Authenticate(r.Context(), username, r.PostForm.Get(core.FieldPassword))
	if errors.Is(err, core.ErrInvalidCredentials) {
		log.Warn("chatgpt: login gagal", "alasan", "kredensial_salah")
		h.page(w, r, http.StatusUnprocessableEntity, req, username, msgBadLogin)
		return
	}
	if err != nil {
		h.internalError(w, "memeriksa login", err)
		return
	}
	h.d.Limiter.Reset(core.BucketLogin, ip)

	code, grantID, err := h.issueCode(r.Context(), req, user)
	if err != nil {
		h.internalError(w, "membuat kode", err)
		return
	}
	log.Info("chatgpt: sambungan disetujui", "grant_id", grantID)
	h.redirect(w, req.RedirectURI, req.State, core.Param{Name: "code", Value: code})
}

// issueCode menyimpan grant beserta kodenya; kode polos hanya dikembalikan.
func (h *handler) issueCode(ctx context.Context, req core.AuthorizationRequest, user core.User) (code, grantID string, err error) {
	if grantID, err = h.d.Secrets.Generate(core.PrefixGrant); err != nil {
		return "", "", err
	}
	if code, err = h.d.Secrets.Generate(core.PrefixCode); err != nil {
		return "", "", err
	}
	now := h.d.Now()
	err = h.d.Grants.CreateGrant(ctx, core.Grant{
		ID:          grantID,
		ClientID:    req.Client.ID,
		UserID:      user.ID,
		UserVersion: user.Version,
		Scope:       req.Scope,
		Resource:    req.Resource,
		CreatedAt:   now,
	}, core.AuthCode{
		Hash:          h.d.Secrets.Hash(code),
		GrantID:       grantID,
		RedirectURI:   req.RedirectURI,
		CodeChallenge: req.CodeChallenge,
		CreatedAt:     now,
		ExpiresAt:     now.Add(h.d.Config.AuthCodeTTL),
	})
	if err != nil {
		return "", "", err
	}
	return code, grantID, nil
}

// page menampilkan halaman login + persetujuan dengan token form baru.
func (h *handler) page(w http.ResponseWriter, r *http.Request, status int, req core.AuthorizationRequest, username, message string) {
	token, err := h.d.CSRF.Issue(w, r, req.Binding())
	if err != nil {
		w.Header().Del("Retry-After")
		h.internalError(w, "membuat token form", err)
		return
	}
	h.d.Pages.Authorize(w, status, core.AuthorizePage{Request: req, CSRFToken: token, Username: username, Error: message})
}

// internalError mencatat sebabnya dan menampilkan halaman 500 tanpa rincian.
func (h *handler) internalError(w http.ResponseWriter, step string, err error) {
	h.d.Log.Error("chatgpt: gangguan otorisasi", "langkah", step, "error", err)
	h.d.Pages.Error(w, http.StatusInternalServerError, msgInternal)
}

// retrySeconds membulatkan ke atas, minimal 1 detik.
func retrySeconds(d time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(d.Seconds()))))
}
