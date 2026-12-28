package tokens

import (
	"context"
	"errors"
	"fmt"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// VerifyAccess memenuhi core.AccessVerifier. Gangguan internal tidak dicatat di
// sini, tetapi dikembalikan ke pemanggil.
func (s *Service) VerifyAccess(ctx context.Context, token string) (core.Principal, error) {
	if token == "" || len(token) > core.MaxSecretLen {
		return core.Principal{}, core.ErrInvalidToken
	}
	now := s.d.Now()
	grant, err := s.d.Grants.FindAccess(ctx, s.d.Secrets.Hash(token), now)
	if errors.Is(err, core.ErrNotFound) {
		return core.Principal{}, core.ErrInvalidToken
	}
	if err != nil {
		return core.Principal{}, fmt.Errorf("mencari access token: %w", err)
	}
	if grant.Resource != s.d.Config.ResourceURL() {
		return core.Principal{}, core.ErrInvalidToken
	}
	log := s.d.Log.With("client_id", grant.ClientID)
	if err := s.checkUser(ctx, log, grant, now); errors.Is(err, core.ErrUserInvalid) {
		return core.Principal{}, core.ErrInvalidToken
	} else if err != nil {
		return core.Principal{}, fmt.Errorf("memeriksa akun: %w", err)
	}
	if err := s.d.Grants.TouchGrant(ctx, grant.ID, now); err != nil {
		log.ErrorContext(ctx, "chatgpt: gagal mencatat pemakaian grant", "grant_id", grant.ID, "error", err)
	}
	return core.Principal{GrantID: grant.ID, ClientID: grant.ClientID, UserID: grant.UserID, Scope: grant.Scope}, nil
}
