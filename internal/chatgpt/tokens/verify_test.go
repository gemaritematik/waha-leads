package tokens

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func (e *env) wantInvalid(token string) {
	e.t.Helper()
	p, err := e.svc.VerifyAccess(e.t.Context(), token)
	if !errors.Is(err, core.ErrInvalidToken) || p != (core.Principal{}) {
		e.t.Errorf("dapat %+v %v, mau ErrInvalidToken", p, err)
	}
}

func TestVerifyAccess(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	e.now = e.now.Add(time.Hour - time.Second)
	p, err := e.svc.VerifyAccess(t.Context(), tok.AccessToken)
	if want := (core.Principal{GrantID: "g1", ClientID: "klien-a", UserID: "admin", Scope: "leads"}); err != nil || p != want {
		t.Fatalf("%+v %v", p, err)
	}
	if !e.store.grants["g1"].LastUsedAt.Equal(e.now) {
		t.Error("pemakaian grant tidak dicatat")
	}
	e.wantInvalid(tok.RefreshToken) // refresh token bukan access token
	e.wantInvalid("wl_at_salah")
	e.now = e.now.Add(time.Second)
	e.wantInvalid(tok.AccessToken) // kedaluwarsa
}

func TestVerifyAccessFormatDitolakTanpaStore(t *testing.T) {
	e := newEnv(t)
	e.wantInvalid("")
	e.wantInvalid(strings.Repeat("a", core.MaxSecretLen+1))
	if len(e.store.calls) != 0 {
		t.Errorf("store terpanggil: %v", e.store.calls)
	}
}

func TestVerifyAccessAkunBerubah(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	e.users.version = "v2"
	e.wantInvalid(tok.AccessToken)
	e.wantRevoked(core.RevokedUserInvalid)
	e.users.version = "v1" // password lama dikembalikan
	e.wantInvalid(tok.AccessToken)

	e = newEnv(t)
	tok = e.issue()
	e.users.version = "v2"
	e.breakAt("RevokeGrant")
	e.wantInvalid(tok.AccessToken) // gagal mencabut tetap ditolak
}

func TestVerifyAccessIssuerBerubah(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	e.deps.Config.Issuer = "https://baru.example.com"
	e.svc = New(e.deps)
	e.wantInvalid(tok.AccessToken)
	e.wantRevoked("")
	if slices.Contains(e.store.calls, "TouchGrant") {
		t.Error("token yang ditolak tidak boleh dicatat sebagai pemakaian")
	}
}

func TestVerifyAccessGangguan(t *testing.T) {
	for _, m := range []string{"FindAccess", "CheckUser"} {
		t.Run(m, func(t *testing.T) {
			e := newEnv(t)
			tok := e.issue()
			e.breakAt(m)
			_, err := e.svc.VerifyAccess(t.Context(), tok.AccessToken)
			if !errors.Is(err, errStore) || errors.Is(err, core.ErrInvalidToken) {
				t.Errorf("gangguan harus dibedakan dari penolakan: %v", err)
			}
			e.wantRevoked("")
		})
	}
	t.Run("TouchGrant", func(t *testing.T) {
		e := newEnv(t)
		tok := e.issue()
		e.breakAt("TouchGrant")
		if _, err := e.svc.VerifyAccess(t.Context(), tok.AccessToken); err != nil {
			t.Errorf("gagal mencatat tidak boleh menggagalkan request: %v", err)
		}
		if !strings.Contains(e.log.String(), "disk rusak") {
			t.Error("kegagalan harus dicatat")
		}
	})
}
