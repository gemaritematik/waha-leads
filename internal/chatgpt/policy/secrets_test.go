package policy

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Vektor RFC 7636 lampiran B.
const (
	rfcVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	rfcChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func TestGenerate(t *testing.T) {
	s, seen := NewSecrets(), map[string]bool{}
	for range 100 {
		got, err := s.Generate(core.PrefixAccess)
		if err != nil {
			t.Fatal(err)
		}
		raw, ok := strings.CutPrefix(got, core.PrefixAccess)
		if b, err := hex.DecodeString(raw); !ok || err != nil || len(b) != 32 || raw != strings.ToLower(raw) {
			t.Fatalf("format salah: %q", got)
		}
		if seen[got] {
			t.Fatal("nilai berulang")
		}
		seen[got] = true
	}
	// Nilai buatan sendiri harus muat di batas input.
	if id, _ := s.Generate(core.PrefixClient); len(id) > core.MaxClientIDLen {
		t.Errorf("client_id %d byte", len(id))
	}
}

func TestHashDanMatches(t *testing.T) {
	s := NewSecrets()
	hash := s.Hash("abc")
	if hash != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("hash = %s", hash)
	}
	if !s.Matches("abc", hash) {
		t.Error("rahasia benar harus cocok")
	}
	for name, c := range map[string][2]string{
		"rahasia lain":            {"abd", hash},
		"rahasia kosong":          {"", hash},
		"hash kosong":             {"abc", ""},
		"keduanya kosong":         {"", ""},
		"hash terpotong":          {"abc", hash[:63]},
		"hash dikirim langsung":   {hash, hash},
		"rahasia polos tersimpan": {"abc", "abc"},
	} {
		if s.Matches(c[0], c[1]) {
			t.Errorf("%s: harus ditolak", name)
		}
	}
}

func TestVerifyPKCE(t *testing.T) {
	s := NewSecrets()
	if !s.ValidVerifier(rfcVerifier) || !s.ValidChallenge(rfcChallenge) || !s.VerifyPKCE(rfcVerifier, rfcChallenge) {
		t.Fatal("vektor RFC 7636 harus lolos")
	}
	for name, c := range map[string][2]string{
		"verifier lain":    {rfcVerifier[:42] + "l", rfcChallenge},
		"challenge lain":   {rfcVerifier, rfcChallenge[:42] + "N"},
		"plain":            {rfcVerifier, rfcVerifier},
		"challenge kosong": {rfcVerifier, ""},
		"verifier kosong":  {"", rfcChallenge},
		"keduanya kosong":  {"", ""},
		"memakai padding":  {rfcVerifier, rfcChallenge + "="},
	} {
		if s.VerifyPKCE(c[0], c[1]) {
			t.Errorf("%s: harus ditolak", name)
		}
	}
}

func TestValidVerifier(t *testing.T) {
	s, a42 := NewSecrets(), strings.Repeat("a", 42)
	for n, want := range map[int]bool{0: false, 42: false, 43: true, 128: true, 129: false} {
		if got := s.ValidVerifier(strings.Repeat("a", n)); got != want {
			t.Errorf("panjang %d: %v", n, got)
		}
	}
	for _, c := range "AZaz09-._~" {
		if !s.ValidVerifier(a42 + string(c)) {
			t.Errorf("%q harus diterima", c)
		}
	}
	for _, c := range []string{"+", "/", "=", " ", "%", "\n", "\x00", "é"} {
		if s.ValidVerifier(a42+c) || s.ValidVerifier(a42+"a"+c) {
			t.Errorf("%q harus ditolak", c)
		}
	}
}

func TestValidChallenge(t *testing.T) {
	s, a42 := NewSecrets(), strings.Repeat("a", 42)
	for n, want := range map[int]bool{0: false, 42: false, 43: true, 44: false, 128: false} {
		if got := s.ValidChallenge(strings.Repeat("a", n)); got != want {
			t.Errorf("panjang %d: %v", n, got)
		}
	}
	for _, c := range "AZaz09-_" {
		if !s.ValidChallenge(a42 + string(c)) {
			t.Errorf("%q harus diterima", c)
		}
	}
	for _, c := range []string{"+", "/", "=", ".", "~", " ", "\n"} {
		if s.ValidChallenge(a42+c) || s.ValidChallenge(a42+"a"+c) {
			t.Errorf("%q harus ditolak", c)
		}
	}
}
