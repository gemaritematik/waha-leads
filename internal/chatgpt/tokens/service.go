package tokens

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// maxFormBytes adalah batas badan form di endpoint token dan revoke.
const maxFormBytes = 16 << 10

// Service adalah layanan token.
type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// TokenHandler melayani core.PathToken.
func (s *Service) TokenHandler() http.Handler {
	return s.endpoint(func(ctx context.Context, log *slog.Logger, client core.Client, form url.Values) (any, error) {
		switch form.Get("grant_type") {
		case "":
			return nil, core.ErrInvalidRequest("grant_type wajib diisi.")
		case core.GrantAuthorizationCode:
			return s.exchange(ctx, log, client, form)
		case core.GrantRefreshToken:
			return s.refresh(ctx, log, client, form)
		}
		return nil, core.ErrUnsupportedGrantType()
	})
}

// RevokeHandler melayani core.PathRevoke (RFC 7009).
func (s *Service) RevokeHandler() http.Handler { return s.endpoint(s.revoke) }

// action adalah isi endpoint setelah klien terautentikasi. Penolakan =
// *core.OAuthError; error lain = gangguan internal.
type action func(ctx context.Context, log *slog.Logger, client core.Client, form url.Values) (any, error)

// endpoint adalah bagian yang sama untuk token dan revoke: method, batas laju,
// form, autentikasi klien, lalu penulisan jawaban dan log.
func (s *Service) endpoint(do action) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			core.WriteMethodNotAllowed(w, http.MethodPost)
			return
		}
		ip := s.d.ClientIP.ClientIP(r)
		log := s.d.Log.With("path", r.URL.Path, "ip", ip)
		if ok, retry := s.d.Limiter.Allow(core.BucketToken, ip); !ok {
			core.WriteOAuthError(w, core.ErrTooManyRequests(retry))
			return
		}
		r, err := parseForm(w, r)
		if err != nil {
			fail(w, r, log, err)
			return
		}
		client, err := s.d.ClientAuth.AuthenticateClient(r)
		if err != nil {
			fail(w, r, log, err)
			return
		}
		log = log.With("client_id", client.ID)
		out, err := do(r.Context(), log, client, r.PostForm)
		if err != nil {
			fail(w, r, log, err)
			return
		}
		core.WriteJSON(w, http.StatusOK, out)
	})
}

// parseForm mengembalikan salinan request dengan PostForm terisi dari badan
// saja. Query dibuang supaya rahasia di URL tidak pernah dipakai dan query yang
// rusak tidak memengaruhi hasil. Error asli ParseForm tidak diteruskan karena
// bisa memuat potongan badan request.
func parseForm(w http.ResponseWriter, r *http.Request) (*http.Request, error) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/x-www-form-urlencoded" {
		return r, core.ErrInvalidRequest("Content-Type harus application/x-www-form-urlencoded.")
	}
	c, u := *r, *r.URL
	u.RawQuery = ""
	c.URL, c.Form, c.PostForm = &u, nil, nil
	c.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := c.ParseForm(); err != nil {
		return r, core.ErrInvalidRequest("Badan form tidak valid atau terlalu besar.")
	}
	for _, v := range c.PostForm {
		if len(v) > 1 {
			return r, core.ErrInvalidRequest("Parameter tidak boleh dikirim lebih dari sekali.")
		}
	}
	return &c, nil
}

// fail mencatat lalu menulis error. Description OAuthError selalu teks tetap,
// jadi aman dicatat; penyebab gangguan internal hanya masuk log.
func fail(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	var e *core.OAuthError
	if errors.As(err, &e) {
		log.InfoContext(r.Context(), "chatgpt: permintaan token ditolak", "error", e.Code, "alasan", e.Description)
	} else {
		log.ErrorContext(r.Context(), "chatgpt: gangguan di endpoint token", "error", err)
	}
	core.WriteOAuthError(w, err)
}

// tokenResponse adalah jawaban sukses endpoint token (RFC 6749 §5.1).
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// newTokens membuat pasangan token baru: baris untuk disimpan (hash saja) dan
// jawaban untuk klien.
func (s *Service) newTokens(g core.Grant, now time.Time) (core.TokenPair, tokenResponse, error) {
	access, err := s.d.Secrets.Generate(core.PrefixAccess)
	if err != nil {
		return core.TokenPair{}, tokenResponse{}, err
	}
	refresh, err := s.d.Secrets.Generate(core.PrefixRefresh)
	if err != nil {
		return core.TokenPair{}, tokenResponse{}, err
	}
	pair := core.TokenPair{
		GrantID:          g.ID,
		AccessHash:       s.d.Secrets.Hash(access),
		RefreshHash:      s.d.Secrets.Hash(refresh),
		CreatedAt:        now,
		AccessExpiresAt:  now.Add(s.d.Config.AccessTokenTTL),
		RefreshExpiresAt: now.Add(s.d.Config.RefreshTokenTTL),
	}
	return pair, tokenResponse{
		AccessToken:  access,
		TokenType:    "Bearer",
		ExpiresIn:    int64(s.d.Config.AccessTokenTTL / time.Second),
		RefreshToken: refresh,
		Scope:        g.Scope,
	}, nil
}

// checkResource memeriksa parameter resource dan memastikan grant memang untuk
// layanan ini. Grant untuk alamat lama (PUBLIC_URL berubah) = invalid_grant,
// supaya klien meminta otorisasi baru.
func (s *Service) checkResource(requested string, g core.Grant) error {
	if _, ok := s.d.Policy.ResolveResource(requested); !ok {
		return core.ErrInvalidTarget("resource tidak dikenal oleh server ini.")
	}
	if g.Resource != s.d.Config.ResourceURL() {
		return core.ErrInvalidGrant("Izin dibuat untuk alamat layanan yang lain.")
	}
	return nil
}

// checkUser memeriksa akun pemilik grant. Bila tidak berlaku lagi, grant
// dicabut dan hasilnya core.ErrUserInvalid. Gagal mencabut hanya dicatat:
// permintaan tetap ditolak dan pencabutan dicoba lagi di pemakaian berikutnya.
func (s *Service) checkUser(ctx context.Context, log *slog.Logger, g core.Grant, now time.Time) error {
	err := s.d.Users.CheckUser(ctx, g.UserID, g.UserVersion)
	if !errors.Is(err, core.ErrUserInvalid) {
		return err
	}
	if rerr := s.revokeGrant(ctx, log, g, core.RevokedUserInvalid, now); rerr != nil {
		log.ErrorContext(ctx, "chatgpt: gagal mencabut grant", "grant_id", g.ID, "error", rerr)
	}
	return core.ErrUserInvalid
}

// revokeGrant mencabut grant walaupun klien sudah memutus koneksi, supaya
// pencabutan tidak bisa dihindari dengan menutup koneksi lebih cepat.
func (s *Service) revokeGrant(ctx context.Context, log *slog.Logger, g core.Grant, reason string, now time.Time) error {
	ctx = context.WithoutCancel(ctx)
	if err := s.d.Grants.RevokeGrant(ctx, g.ID, reason, now); err != nil {
		return err
	}
	log.WarnContext(ctx, "chatgpt: grant dicabut", "grant_id", g.ID, "alasan", reason)
	return nil
}

// touchClient mencatat pemakaian klien; gagal mencatat tidak membatalkan token
// yang sudah tersimpan.
func (s *Service) touchClient(ctx context.Context, log *slog.Logger, id string, now time.Time) {
	if err := s.d.Clients.TouchClient(ctx, id, now); err != nil {
		log.ErrorContext(ctx, "chatgpt: gagal mencatat pemakaian klien", "error", err)
	}
}

// expired: waktu kedaluwarsa itu sendiri sudah tidak berlaku.
func expired(at, now time.Time) bool { return !now.Before(at) }
