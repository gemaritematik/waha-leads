package pages

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type csrf struct{ d CSRFDeps }

// NewCSRF mengembalikan core.CSRF.
//
// KERANGKA: isi diganti paket kerja 5; tanda tangan tetap.
func NewCSRF(d CSRFDeps) core.CSRF { return csrf{d} }

func (csrf) Issue(w http.ResponseWriter, r *http.Request, binding string) (string, error) {
	return "", core.ErrNotImplemented
}

func (csrf) Verify(r *http.Request, binding string) error { return core.ErrNotImplemented }
