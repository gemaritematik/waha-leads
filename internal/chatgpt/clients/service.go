package clients

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Service mendaftarkan dan mengautentikasi klien.
//
// KERANGKA: isi diganti paket kerja 3; tanda tangan tetap.
type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// RegisterHandler melayani core.PathRegister.
func (s *Service) RegisterHandler() http.Handler { return core.NotImplemented() }

// AuthenticateClient memenuhi core.ClientAuthenticator.
func (s *Service) AuthenticateClient(r *http.Request) (core.Client, error) {
	return core.Client{}, core.ErrNotImplemented
}
