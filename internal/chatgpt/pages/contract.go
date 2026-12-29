// Package pages merender halaman login/persetujuan dan melindungi form-nya.
package pages

import "github.com/sodikinnaa/waha-leads/internal/chatgpt/core"

// CSRFDeps adalah kebutuhan NewCSRF. File ini milik fondasi; jangan diubah.
type CSRFDeps struct {
	Config core.Config
	Key    []byte // kunci HMAC, minimal 32 byte, dibuat acak saat proses mulai
	Now    core.Clock
}
