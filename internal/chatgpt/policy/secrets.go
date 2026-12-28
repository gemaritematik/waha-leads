// Package policy berisi pembuatan rahasia, PKCE, dan aturan redirect, scope,
// serta resource.
package policy

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"regexp"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// secretBytes: 256 bit acak, jadi hash-nya tidak butuh salt.
const secretBytes = 32

var (
	challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	verifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

type secrets struct{}

// NewSecrets mengembalikan core.Secrets.
func NewSecrets() core.Secrets { return secrets{} }

func (secrets) Generate(prefix string) (string, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func (secrets) Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (s secrets) Matches(secret, hash string) bool {
	return hash != "" && equal(s.Hash(secret), hash)
}

func (secrets) ValidChallenge(challenge string) bool { return challengePattern.MatchString(challenge) }

func (secrets) ValidVerifier(verifier string) bool { return verifierPattern.MatchString(verifier) }

func (secrets) VerifyPKCE(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	return equal(base64.RawURLEncoding.EncodeToString(sum[:]), challenge)
}

// equal membandingkan dalam waktu konstan (panjangnya bukan rahasia).
func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
