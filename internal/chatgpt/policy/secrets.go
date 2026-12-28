// Package policy berisi pembuatan rahasia, PKCE, dan aturan redirect, scope,
// serta resource.
package policy

import "github.com/sodikinnaa/waha-leads/internal/chatgpt/core"

type secrets struct{}

// NewSecrets mengembalikan core.Secrets.
//
// KERANGKA: isi diganti paket kerja 2; tanda tangan tetap.
func NewSecrets() core.Secrets { return secrets{} }

func (secrets) Generate(prefix string) (string, error)     { return "", core.ErrNotImplemented }
func (secrets) Hash(secret string) string                  { return "" }
func (secrets) Matches(secret, hash string) bool           { return false }
func (secrets) ValidChallenge(challenge string) bool       { return false }
func (secrets) ValidVerifier(verifier string) bool         { return false }
func (secrets) VerifyPKCE(verifier, challenge string) bool { return false }
