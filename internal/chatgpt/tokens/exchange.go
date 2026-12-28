package tokens

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// exchange menukar kode otorisasi (grant_type=authorization_code). Kode sudah
// ditandai terpakai sebelum redirect_uri dan PKCE dicek, jadi tebakan yang salah
// menghanguskan kode.
func (s *Service) exchange(ctx context.Context, log *slog.Logger, client core.Client, form url.Values) (any, error) {
	code, verifier, redirectURI := form.Get("code"), form.Get("code_verifier"), form.Get(core.ParamRedirectURI)
	if code == "" || len(code) > core.MaxSecretLen {
		return nil, core.ErrInvalidRequest("code wajib diisi dan berformat benar.")
	}
	if !s.d.Secrets.ValidVerifier(verifier) {
		return nil, core.ErrInvalidRequest("code_verifier (PKCE) wajib diisi dan berformat benar.")
	}
	if redirectURI == "" {
		return nil, core.ErrInvalidRequest("redirect_uri wajib diisi.")
	}

	now := s.d.Now()
	// Tidak ikut batal bila klien memutus koneksi: pencabutan karena kode dipakai
	// ulang terjadi di dalam ConsumeCode dan tidak boleh bisa dihindari.
	consumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	grant, saved, err := s.d.Grants.ConsumeCode(consumeCtx, s.d.Secrets.Hash(code), client.ID, now)
	switch {
	case errors.Is(err, core.ErrReused):
		log.WarnContext(ctx, "chatgpt: grant dicabut", "alasan", core.RevokedCodeReused)
		return nil, core.ErrInvalidGrant("Kode otorisasi sudah pernah dipakai.")
	case errors.Is(err, core.ErrNotFound), errors.Is(err, core.ErrRevoked):
		return nil, core.ErrInvalidGrant("Kode otorisasi tidak valid.")
	case err != nil:
		return nil, err
	}

	if expired(saved.ExpiresAt, now) {
		return nil, core.ErrInvalidGrant("Kode otorisasi sudah kedaluwarsa.")
	}
	if redirectURI != saved.RedirectURI {
		return nil, core.ErrInvalidGrant("redirect_uri tidak cocok dengan permintaan otorisasi.")
	}
	if !s.d.Secrets.VerifyPKCE(verifier, saved.CodeChallenge) {
		return nil, core.ErrInvalidGrant("code_verifier tidak cocok (PKCE).")
	}
	if err := s.checkResource(form.Get(core.ParamResource), grant); err != nil {
		return nil, err
	}
	if err := s.checkUser(ctx, log, grant, now); errors.Is(err, core.ErrUserInvalid) {
		return nil, core.ErrInvalidGrant("Akun tidak berlaku lagi.")
	} else if err != nil {
		return nil, err
	}

	pair, out, err := s.newTokens(grant, now)
	if err != nil {
		return nil, err
	}
	// ErrRevoked di sini berarti kode yang sama dipakai ulang secara bersamaan.
	if err := s.d.Grants.CreateTokens(ctx, pair); errors.Is(err, core.ErrRevoked) || errors.Is(err, core.ErrNotFound) {
		return nil, core.ErrInvalidGrant("Izin sudah dicabut.")
	} else if err != nil {
		return nil, err
	}
	s.touchClient(ctx, log, client.ID, now)
	log.InfoContext(ctx, "chatgpt: token diterbitkan", "grant_id", grant.ID)
	return out, nil
}
