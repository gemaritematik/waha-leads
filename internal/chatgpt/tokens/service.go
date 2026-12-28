package tokens

import (
	"context"
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Service adalah layanan token.
//
// KERANGKA: isi diganti paket kerja 6; tanda tangan tetap.
type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// TokenHandler melayani core.PathToken.
func (s *Service) TokenHandler() http.Handler { return core.NotImplemented() }

// RevokeHandler melayani core.PathRevoke (RFC 7009).
func (s *Service) RevokeHandler() http.Handler { return core.NotImplemented() }

// VerifyAccess memenuhi core.AccessVerifier.
func (s *Service) VerifyAccess(ctx context.Context, token string) (core.Principal, error) {
	return core.Principal{}, core.ErrNotImplemented
}
