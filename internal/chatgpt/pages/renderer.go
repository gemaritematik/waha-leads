package pages

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type renderer struct{ cfg core.Config }

// NewRenderer mengembalikan core.PageRenderer.
//
// KERANGKA: isi diganti paket kerja 5; tanda tangan tetap.
func NewRenderer(cfg core.Config) core.PageRenderer { return renderer{cfg} }

func (renderer) Authorize(w http.ResponseWriter, status int, p core.AuthorizePage) {
	core.NotImplemented().ServeHTTP(w, nil)
}

func (renderer) Error(w http.ResponseWriter, status int, message string) {
	core.NotImplemented().ServeHTTP(w, nil)
}
