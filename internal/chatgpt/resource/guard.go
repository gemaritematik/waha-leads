package resource

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// NewGuard melayani core.PathMCP dan meneruskan request yang sah ke d.Next.
//
// KERANGKA: isi diganti paket kerja 7; tanda tangan tetap.
func NewGuard(d GuardDeps) http.Handler { return core.NotImplemented() }
