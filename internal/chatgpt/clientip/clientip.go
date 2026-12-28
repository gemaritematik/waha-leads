// Package clientip menentukan IP klien di belakang reverse proxy.
package clientip

import (
	"net/http"
	"net/netip"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type resolver struct{ trusted []netip.Prefix }

// New mengembalikan core.ClientIPResolver.
//
// KERANGKA: isi diganti paket kerja 8; tanda tangan tetap.
func New(trusted []netip.Prefix) core.ClientIPResolver { return resolver{trusted} }

func (resolver) ClientIP(r *http.Request) string { return "0.0.0.0" }
