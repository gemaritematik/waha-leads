package policy

import "github.com/sodikinnaa/waha-leads/internal/chatgpt/core"

type rules struct{ cfg core.Config }

// New mengembalikan core.Policy.
//
// KERANGKA: isi diganti paket kerja 2; tanda tangan tetap.
func New(cfg core.Config) core.Policy { return rules{cfg} }

func (rules) AllowsRedirect(uri string) bool                           { return false }
func (rules) RedirectOrigin(uri string) (origin, host string, ok bool) { return "", "", false }
func (rules) ResolveScope(requested string) (string, bool)             { return "", false }
func (rules) ResolveResource(requested string) (string, bool)          { return "", false }
