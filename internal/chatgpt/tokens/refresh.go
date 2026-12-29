package tokens

import (
	"context"
	"errors"
	"log/slog"
	"net/url"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// refresh memutar refresh token (grant_type=refresh_token). Refresh token lama
// yang dipakai lagi dianggap bocor: seluruh grant dicabut. Kecuali dalam
// core.RefreshReuseGrace, supaya dua refresh bersamaan tidak memutus sambungan.
func (s *Service) refresh(ctx context.Context, log *slog.Logger, client core.Client, form url.Values) (any, error) {
	token := form.Get("refresh_token")
	if token == "" || len(token) > core.MaxSecretLen {
		return nil, core.ErrInvalidRequest("refresh_token wajib diisi dan berformat benar.")
	}

	now, hash := s.d.Now(), s.d.Secrets.Hash(token)
	grant, old, err := s.d.Grants.FindRefresh(ctx, hash)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	// Token milik klien lain dijawab sama dengan token yang tidak ada.
	if err != nil || grant.ClientID != client.ID {
		return nil, core.ErrInvalidGrant("Refresh token tidak valid.")
	}
	if !grant.RevokedAt.IsZero() {
		return nil, core.ErrInvalidGrant("Izin sudah dicabut.")
	}
	if old.JustRotated(now) {
		return nil, core.ErrInvalidGrant("Refresh token baru saja dipakai.")
	}
	if !old.RotatedAt.IsZero() {
		// Gagal mencabut = 500, supaya percobaan ulang mencabutnya lagi.
		if err := s.revokeGrant(ctx, log, grant, core.RevokedRefreshReused, now); err != nil {
			return nil, err
		}
		return nil, core.ErrInvalidGrant("Refresh token sudah pernah dipakai.")
	}
	if expired(old.RefreshExpiresAt, now) {
		return nil, core.ErrInvalidGrant("Refresh token sudah kedaluwarsa.")
	}

	if requested := form.Get(core.ParamScope); requested != "" {
		if scope, ok := s.d.Policy.ResolveScope(requested); !ok || scope != grant.Scope {
			return nil, core.ErrInvalidScope("Scope berbeda dari yang disetujui.")
		}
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
	// Keadaan bisa berubah sejak FindRefresh; RotateRefresh memeriksanya lagi
	// secara atomik.
	err = s.d.Grants.RotateRefresh(ctx, hash, client.ID, pair, now)
	switch {
	case errors.Is(err, core.ErrReused):
		log.WarnContext(ctx, "chatgpt: grant dicabut", "grant_id", grant.ID, "alasan", core.RevokedRefreshReused)
		return nil, core.ErrInvalidGrant("Refresh token sudah pernah dipakai.")
	case errors.Is(err, core.ErrNotFound), errors.Is(err, core.ErrRevoked), errors.Is(err, core.ErrExpired), errors.Is(err, core.ErrJustRotated):
		return nil, core.ErrInvalidGrant("Refresh token tidak berlaku lagi.")
	case err != nil:
		return nil, err
	}
	s.touchClient(ctx, log, client.ID, now)
	log.InfoContext(ctx, "chatgpt: token diperbarui", "grant_id", grant.ID)
	return out, nil
}
