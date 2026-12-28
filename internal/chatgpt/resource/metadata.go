package resource

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// NewResourceMetadata melayani metadata protected resource (RFC 9728).
//
// KERANGKA: isi diganti paket kerja 7; tanda tangan tetap.
func NewResourceMetadata(cfg core.Config) http.Handler { return core.NotImplemented() }

// NewServerMetadata melayani metadata authorization server (RFC 8414).
func NewServerMetadata(cfg core.Config) http.Handler { return core.NotImplemented() }
