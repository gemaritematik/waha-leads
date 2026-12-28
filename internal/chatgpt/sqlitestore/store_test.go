package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

// newStore membuka database seperti host: satu koneksi.
func newStore(t *testing.T) *store {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "tes.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return s.(*store)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("error = %v, harusnya %v", got, want)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hasil:\n%+v\nharusnya:\n%+v", got, want)
	}
}

func client(id string) core.Client {
	return core.Client{ID: id, RedirectURIs: []string{"https://chatgpt.com/cb"}, AuthMethod: core.AuthMethodNone, CreatedAt: t0}
}

func grant(id string) core.Grant {
	return core.Grant{ID: id, ClientID: "klien", UserID: "admin", UserVersion: "v1", Scope: "leads",
		Resource: "https://a.example/mcp/chatgpt", CreatedAt: t0}
}

func code(grantID string) core.AuthCode {
	return core.AuthCode{Hash: "kode-" + grantID, GrantID: grantID, RedirectURI: "https://chatgpt.com/cb",
		CodeChallenge: "challenge", CreatedAt: t0, ExpiresAt: t0.Add(5 * time.Minute)}
}

func pair(grantID, n string) core.TokenPair {
	return core.TokenPair{GrantID: grantID, AccessHash: "at-" + n, RefreshHash: "rt-" + n, CreatedAt: t0,
		AccessExpiresAt: t0.Add(time.Hour), RefreshExpiresAt: t0.Add(30 * 24 * time.Hour)}
}

// withGrant menyiapkan grant "g" beserta kodenya.
func withGrant(t *testing.T) *store {
	t.Helper()
	s := newStore(t)
	must(t, s.CreateGrant(ctx, grant("g"), code("g")))
	return s
}

// withTokens menyiapkan grant "g" dengan pasangan token "1".
func withTokens(t *testing.T) *store {
	t.Helper()
	s := withGrant(t)
	must(t, s.CreateTokens(ctx, pair("g", "1")))
	return s
}

func readGrant(t *testing.T, s *store, id string) core.Grant {
	t.Helper()
	g, err := scanGrant(s.db.QueryRow(`SELECT `+grantColumns+` FROM chatgpt_oauth_grants g WHERE g.id = ?`, id))
	must(t, err)
	return g
}

func wantRevoked(t *testing.T, s *store, reason string, at time.Time) {
	t.Helper()
	g := readGrant(t, s, "g")
	if g.RevokedReason != reason || !g.RevokedAt.Equal(at) {
		t.Fatalf("pencabutan = %q %v, harusnya %q %v", g.RevokedReason, g.RevokedAt, reason, at)
	}
}

func count(t *testing.T, s *store, table string) int {
	t.Helper()
	var n int
	must(t, s.db.QueryRow(`SELECT COUNT(*) FROM chatgpt_oauth_`+table).Scan(&n))
	return n
}

func TestNewBerulangTidakMenghapusData(t *testing.T) {
	s := newStore(t)
	must(t, s.CreateClient(ctx, client("a"), 10))
	again, err := New(ctx, s.db)
	must(t, err)
	_, err = again.GetClient(ctx, "a")
	must(t, err)
}

func TestNewGagal(t *testing.T) {
	s := newStore(t)
	s.db.Close()
	if st, err := New(ctx, s.db); err == nil || st != nil {
		t.Fatalf("New pada db tertutup = %v, %v", st, err)
	}
}

func TestKlienSimpanBaca(t *testing.T) {
	s := newStore(t)
	full := core.Client{ID: "penuh", SecretHash: "hash", Name: `Chat "GPT" é`, AuthMethod: core.AuthMethodPost,
		RedirectURIs: []string{"https://chatgpt.com/a?x=1&y=2", "https://chatgpt.com/b"}, RegisteredIP: "2001:db8::1",
		CreatedAt: t0, LastUsedAt: t0.Add(time.Hour)}
	for _, c := range []core.Client{full, client("minim")} {
		must(t, s.CreateClient(ctx, c, 10))
		got, err := s.GetClient(ctx, c.ID)
		must(t, err)
		equal(t, got, c)
	}
	_, err := s.GetClient(ctx, "tidak-ada")
	wantErr(t, err, core.ErrNotFound)

	must(t, s.TouchClient(ctx, "minim", t0.Add(time.Minute)))
	must(t, s.TouchClient(ctx, "tidak-ada", t0))
	got, err := s.GetClient(ctx, "minim")
	must(t, err)
	if !got.LastUsedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("LastUsedAt = %v", got.LastUsedAt)
	}
}

func TestBatasKlien(t *testing.T) {
	s := newStore(t)
	const limit = 3
	errs := parallel(20, func(i int) error {
		c := client(fmt.Sprint("k", i))
		c.LastUsedAt = t0 // terpakai, jadi tidak bisa digusur
		return s.CreateClient(ctx, c, limit)
	})
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantErr(t, err, core.ErrClientLimit)
	}
	if ok != limit || count(t, s, "clients") != limit {
		t.Fatalf("berhasil %d, tersimpan %d", ok, count(t, s, "clients"))
	}
	// ID yang sama adalah error biasa, bukan batas klien.
	s2 := newStore(t)
	must(t, s2.CreateClient(ctx, client("a"), 10))
	if err := s2.CreateClient(ctx, client("a"), 10); err == nil || errors.Is(err, core.ErrClientLimit) {
		t.Errorf("ID dobel: %v", err)
	}
}

func TestKlienPenuhMenggusurYangTakTerpakai(t *testing.T) {
	s := newStore(t)
	const limit = 6
	from := func(id, ip string, age time.Duration) core.Client {
		c := client(id)
		c.RegisteredIP, c.CreatedAt = ip, t0.Add(-age)
		return c
	}
	used := from("terpakai", "2001:db8::9", 9*time.Hour)
	used.LastUsedAt = t0
	for _, c := range []core.Client{
		used,
		from("klien", "2001:db8::8", 8*time.Hour),
		from("pemilik", "203.0.113.1", time.Hour), // lebih tua dari banjir, tetap aman
		from("banjir1", "2001:db8::1", 3*time.Minute),
		from("banjir2", "2001:db8::2", 2*time.Minute),
		from("banjir3", "2001:db8::3", time.Minute),
	} {
		must(t, s.CreateClient(ctx, c, limit))
	}
	must(t, s.CreateGrant(ctx, grant("g"), code("g"))) // grant milik "klien"
	if n := count(t, s, "clients"); n != limit {
		t.Fatalf("menggusur sebelum penuh: %d klien", n)
	}

	must(t, s.CreateClient(ctx, from("baru", "198.51.100.1", 0), limit))
	for id, want := range map[string]error{"terpakai": nil, "klien": nil, "pemilik": nil, "banjir1": core.ErrNotFound,
		"banjir2": nil, "banjir3": nil, "baru": nil} {
		if _, err := s.GetClient(ctx, id); !errors.Is(err, want) {
			t.Errorf("klien %s: %v", id, err)
		}
	}

	// Yang terpakai atau punya grant tidak pernah digusur.
	wantErr(t, s.CreateClient(ctx, from("lagi", "198.51.100.2", 0), 2), core.ErrClientLimit)
	for _, id := range []string{"terpakai", "klien"} {
		if _, err := s.GetClient(ctx, id); err != nil {
			t.Errorf("klien %s: %v", id, err)
		}
	}
}

func TestCreateGrantAtomik(t *testing.T) {
	s := withGrant(t)
	// Kode bentrok: grant-nya ikut batal.
	c := code("g2")
	c.Hash = "kode-g"
	if s.CreateGrant(ctx, grant("g2"), c) == nil {
		t.Fatal("hash kode dobel harus ditolak")
	}
	if s.CreateGrant(ctx, grant("g3"), code("lain")) == nil {
		t.Fatal("kode milik grant lain harus ditolak")
	}
	if n := count(t, s, "grants"); n != 1 {
		t.Fatalf("grant tersimpan = %d", n)
	}
}

func TestGrantSimpanBacaSemuaKolom(t *testing.T) {
	s := newStore(t)
	g := grant("g")
	g.LastUsedAt, g.RevokedAt, g.RevokedReason = t0.Add(1*time.Second), t0.Add(2*time.Second), "alasan"
	must(t, s.CreateGrant(ctx, g, code("g")))
	equal(t, readGrant(t, s, "g"), g)
}

func TestConsumeCode(t *testing.T) {
	s := withGrant(t)
	now := t0.Add(time.Hour) // sudah kedaluwarsa: bukan urusan Store

	_, _, err := s.ConsumeCode(ctx, "tidak-ada", "klien", now)
	wantErr(t, err, core.ErrNotFound)
	_, _, err = s.ConsumeCode(ctx, "kode-g", "klien-lain", now)
	wantErr(t, err, core.ErrNotFound)

	// Percobaan di atas tidak menghanguskan kode.
	g, c, err := s.ConsumeCode(ctx, "kode-g", "klien", now)
	must(t, err)
	equal(t, g, grant("g"))
	equal(t, c, code("g"))

	// Klien lain tidak bisa memicu pencabutan dengan kode terpakai.
	_, _, err = s.ConsumeCode(ctx, "kode-g", "klien-lain", now)
	wantErr(t, err, core.ErrNotFound)
	equal(t, readGrant(t, s, "g"), grant("g"))

	must(t, s.CreateTokens(ctx, pair("g", "1")))
	for i := 1; i <= 2; i++ { // yang kedua tidak menimpa waktu pencabutan
		g, c, err = s.ConsumeCode(ctx, "kode-g", "klien", now.Add(time.Duration(i)*time.Second))
		wantErr(t, err, core.ErrReused)
		equal(t, g, core.Grant{})
		equal(t, c, core.AuthCode{})
		wantRevoked(t, s, core.RevokedCodeReused, now.Add(time.Second))
	}
	_, err = s.FindAccess(ctx, "at-1", t0)
	wantErr(t, err, core.ErrNotFound)
}

func TestConsumeCodeGrantDicabut(t *testing.T) {
	s := withGrant(t)
	must(t, s.RevokeGrant(ctx, "g", core.RevokedUserInvalid, t0))
	for range 2 { // tetap ErrRevoked: kode tidak ditandai terpakai
		_, _, err := s.ConsumeCode(ctx, "kode-g", "klien", t0)
		wantErr(t, err, core.ErrRevoked)
	}
	wantRevoked(t, s, core.RevokedUserInvalid, t0)
}

func TestCreateTokens(t *testing.T) {
	s := withGrant(t)
	p := pair("g", "1")
	must(t, s.CreateTokens(ctx, p))
	g, got, err := s.FindRefresh(ctx, "rt-1")
	must(t, err)
	equal(t, g, grant("g"))
	equal(t, got, p)

	rotated := pair("g", "2")
	rotated.RotatedAt = t0.Add(time.Second)
	must(t, s.CreateTokens(ctx, rotated))
	_, got, err = s.FindRefresh(ctx, "rt-2")
	must(t, err)
	equal(t, got, rotated)

	wantErr(t, s.CreateTokens(ctx, pair("tidak-ada", "3")), core.ErrNotFound)
	must(t, s.RevokeGrant(ctx, "g", core.RevokedCodeReused, t0))
	wantErr(t, s.CreateTokens(ctx, pair("g", "3")), core.ErrRevoked)
	if n := count(t, s, "tokens"); n != 2 {
		t.Fatalf("token tersimpan = %d", n)
	}
}

func TestFindRefreshApaAdanya(t *testing.T) {
	s := withTokens(t)
	_, _, err := s.FindRefresh(ctx, "at-1") // access token bukan refresh token
	wantErr(t, err, core.ErrNotFound)

	at := t0.Add(time.Minute)
	must(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "2"), at))
	must(t, s.RevokeGrant(ctx, "g", core.RevokedByClient, at))
	g, p, err := s.FindRefresh(ctx, "rt-1")
	must(t, err)
	want := pair("g", "1")
	want.RotatedAt = at
	equal(t, p, want)
	if !g.RevokedAt.Equal(at) || g.RevokedReason != core.RevokedByClient {
		t.Errorf("grant = %+v", g)
	}
}

func TestRotateRefresh(t *testing.T) {
	s := withTokens(t)
	now := t0.Add(time.Minute)
	wantErr(t, s.RotateRefresh(ctx, "tidak-ada", "klien", pair("g", "2"), now), core.ErrNotFound)
	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien-lain", pair("g", "2"), now), core.ErrNotFound)
	for _, next := range []core.TokenPair{pair("lain", "2"), pair("g", "1")} { // grant lain; hash dobel
		err := s.RotateRefresh(ctx, "rt-1", "klien", next, now)
		if err == nil || errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrReused) {
			t.Fatalf("next %+v: %v", next, err)
		}
	}
	// Semua kegagalan di atas tidak mengubah token lama.
	g, p, err := s.FindRefresh(ctx, "rt-1")
	must(t, err)
	equal(t, g, grant("g"))
	equal(t, p, pair("g", "1"))

	must(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "2"), now))
	_, err = s.FindAccess(ctx, "at-1", now) // access token lama ikut mati
	wantErr(t, err, core.ErrNotFound)
	_, err = s.FindAccess(ctx, "at-2", now)
	must(t, err)

	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien-lain", pair("g", "3"), now), core.ErrNotFound)
	// Refresh ganda yang hampir bersamaan ditolak tanpa mencabut grant.
	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "3"), now.Add(core.RefreshReuseGrace-time.Second)), core.ErrJustRotated)
	equal(t, readGrant(t, s, "g"), grant("g"))

	// Pemakaian ulang terdeteksi juga setelah token lama kedaluwarsa.
	late := t0.Add(31 * 24 * time.Hour)
	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "3"), late), core.ErrReused)
	wantRevoked(t, s, core.RevokedRefreshReused, late)
	_, err = s.FindAccess(ctx, "at-2", now)
	wantErr(t, err, core.ErrNotFound)
	// Setelah dicabut, dicabut diperiksa lebih dulu.
	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "3"), now), core.ErrRevoked)
	wantErr(t, s.RotateRefresh(ctx, "rt-2", "klien", pair("g", "3"), now), core.ErrRevoked)
	if n := count(t, s, "tokens"); n != 2 {
		t.Fatalf("token tersimpan = %d", n)
	}
}

func TestRotateRefreshKedaluwarsa(t *testing.T) {
	s := withTokens(t)
	exp := pair("g", "1").RefreshExpiresAt
	wantErr(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "2"), exp), core.ErrExpired)
	equal(t, readGrant(t, s, "g"), grant("g"))
	must(t, s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "2"), exp.Add(-time.Second)))
}

func TestFindAccess(t *testing.T) {
	s := withTokens(t)
	exp := t0.Add(time.Hour)
	g, err := s.FindAccess(ctx, "at-1", exp.Add(-time.Second))
	must(t, err)
	equal(t, g, grant("g"))
	for hash, now := range map[string]time.Time{"at-1": exp, "rt-1": t0, "": t0} {
		_, err := s.FindAccess(ctx, hash, now)
		wantErr(t, err, core.ErrNotFound)
	}
	must(t, s.RevokeGrant(ctx, "g", core.RevokedByClient, t0))
	_, err = s.FindAccess(ctx, "at-1", t0)
	wantErr(t, err, core.ErrNotFound)
}

func TestRevokeToken(t *testing.T) {
	for _, hash := range []string{"at-1", "rt-1"} {
		t.Run(hash, func(t *testing.T) {
			s := withTokens(t)
			must(t, s.CreateGrant(ctx, grant("lain"), code("lain")))
			must(t, s.RevokeToken(ctx, hash, "klien-lain", t0))
			must(t, s.RevokeToken(ctx, "tidak-ada", "klien", t0))
			equal(t, readGrant(t, s, "g"), grant("g"))

			must(t, s.RevokeToken(ctx, hash, "klien", t0))
			must(t, s.RevokeToken(ctx, hash, "klien", t0.Add(time.Hour)))
			wantRevoked(t, s, core.RevokedByClient, t0)
			equal(t, readGrant(t, s, "lain"), grant("lain"))
		})
	}
}

func TestRevokeGrantTidakMenimpa(t *testing.T) {
	s := withGrant(t)
	must(t, s.RevokeGrant(ctx, "tidak-ada", "x", t0))
	must(t, s.RevokeGrant(ctx, "g", core.RevokedUserInvalid, t0))
	must(t, s.RevokeGrant(ctx, "g", core.RevokedByClient, t0.Add(time.Hour)))
	wantRevoked(t, s, core.RevokedUserInvalid, t0)
}

func TestTouchGrantSekaliPerMenit(t *testing.T) {
	s := withGrant(t)
	must(t, s.TouchGrant(ctx, "tidak-ada", t0))
	for _, step := range []struct{ at, want time.Duration }{
		{0, 0}, {59 * time.Second, 0}, {60 * time.Second, 60 * time.Second}, {90 * time.Second, 60 * time.Second},
	} {
		must(t, s.TouchGrant(ctx, "g", t0.Add(step.at)))
		if got := readGrant(t, s, "g").LastUsedAt; !got.Equal(t0.Add(step.want)) {
			t.Fatalf("setelah %v: LastUsedAt = %v", step.at, got)
		}
	}
}

// parallel menjalankan fn(0..n-1) serentak dan mengumpulkan error-nya.
func parallel(n int, fn func(int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = fn(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

func TestBersamaanTepatSatuBerhasil(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		fn           func(s *store, i int) error
	}{
		{"kode", core.RevokedCodeReused, func(s *store, i int) error {
			_, _, err := s.ConsumeCode(ctx, "kode-g", "klien", t0)
			return err
		}},
		{"refresh", "", func(s *store, i int) error {
			return s.RotateRefresh(ctx, "rt-1", "klien", pair("g", fmt.Sprint("baru", i)), t0)
		}},
	} {
		// Banyak koneksi menguji bahwa keamanannya tidak bergantung pada
		// MaxOpenConns(1) milik host.
		for _, conns := range []int{1, 8} {
			t.Run(fmt.Sprint(tc.name, "/", conns), func(t *testing.T) {
				s := withTokens(t)
				s.db.SetMaxOpenConns(conns)
				ok := 0
				for _, err := range parallel(20, func(i int) error { return tc.fn(s, i) }) {
					switch {
					case err == nil:
						ok++
					case !errors.Is(err, core.ErrReused) && !errors.Is(err, core.ErrRevoked) && !errors.Is(err, core.ErrJustRotated):
						t.Errorf("error tak terduga: %v", err)
					}
				}
				if ok != 1 {
					t.Errorf("berhasil %d kali", ok)
				}
				if tc.reason == "" {
					equal(t, readGrant(t, s, "g"), grant("g"))
				} else {
					wantRevoked(t, s, tc.reason, t0)
				}
			})
		}
	}
}

func TestCleanup(t *testing.T) {
	s := newStore(t)
	now := t0.Add(100 * 24 * time.Hour)

	add := func(id string, codeExp time.Time, tokens ...core.TokenPair) {
		t.Helper()
		g, c := grant(id), code(id)
		g.ClientID, c.ExpiresAt = "klien-"+id, codeExp
		must(t, s.CreateClient(ctx, client(g.ClientID), 100))
		must(t, s.CreateGrant(ctx, g, c))
		for _, p := range tokens {
			must(t, s.CreateTokens(ctx, p))
		}
	}
	old := now.Add(-codeRetention - time.Second)
	expiring := func(id, n string, exp time.Time) core.TokenPair {
		p := pair(id, n)
		p.RefreshExpiresAt = exp
		return p
	}

	// Kode terpakai yang kedaluwarsa tepat 24 jam lalu masih disimpan.
	add("kode", now.Add(-codeRetention))
	_, _, err := s.ConsumeCode(ctx, "kode-kode", "klien-kode", now)
	must(t, err)
	// Refresh token lama yang sudah diputar tapi belum kedaluwarsa disimpan.
	add("putar", old, expiring("putar", "p1", now.Add(time.Second)))
	must(t, s.RotateRefresh(ctx, "rt-p1", "klien-putar", expiring("putar", "p2", now), now.Add(-time.Hour)))
	// Semua turunannya habis: grant dan klien ikut terhapus.
	add("habis", old, expiring("habis", "h", now))

	used := client("pernah-dipakai")
	used.LastUsedAt = t0
	must(t, s.CreateClient(ctx, used, 100))
	fresh := client("baru")
	fresh.CreatedAt = now.Add(-24 * time.Hour)
	must(t, s.CreateClient(ctx, fresh, 100))
	must(t, s.CreateClient(ctx, client("menganggur"), 100))

	got, err := s.Cleanup(ctx, now, now.Add(-24*time.Hour))
	must(t, err)
	equal(t, got, core.CleanupResult{Codes: 2, Tokens: 2, Grants: 1, Clients: 2})

	for id, want := range map[string]error{"klien-kode": nil, "klien-putar": nil, "pernah-dipakai": nil, "baru": nil,
		"klien-habis": core.ErrNotFound, "menganggur": core.ErrNotFound} {
		if _, err := s.GetClient(ctx, id); !errors.Is(err, want) {
			t.Errorf("klien %s: %v", id, err)
		}
	}
	// Deteksi pemakaian ulang tetap bekerja setelah pembersihan.
	_, _, err = s.ConsumeCode(ctx, "kode-kode", "klien-kode", now)
	wantErr(t, err, core.ErrReused)
	wantErr(t, s.RotateRefresh(ctx, "rt-p1", "klien-putar", pair("putar", "p3"), now), core.ErrReused)

	got, err = s.Cleanup(ctx, now, now.Add(-24*time.Hour))
	must(t, err)
	equal(t, got, core.CleanupResult{})
}

func TestGangguanDatabaseBukanPenolakan(t *testing.T) {
	s := withTokens(t)
	s.db.Close()
	_, _, consumeErr := s.ConsumeCode(ctx, "kode-g", "klien", t0)
	_, _, refreshErr := s.FindRefresh(ctx, "rt-1")
	_, accessErr := s.FindAccess(ctx, "at-1", t0)
	_, clientErr := s.GetClient(ctx, "klien")
	_, cleanupErr := s.Cleanup(ctx, t0, t0)
	for i, err := range []error{consumeErr, refreshErr, accessErr, clientErr, cleanupErr,
		s.CreateTokens(ctx, pair("g", "2")), s.RotateRefresh(ctx, "rt-1", "klien", pair("g", "2"), t0)} {
		if err == nil || errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrRevoked) || errors.Is(err, core.ErrReused) {
			t.Errorf("kasus %d: %v", i, err)
		}
	}
}

func TestListConnections(t *testing.T) {
	s := newStore(t)
	must(t, s.CreateClient(ctx, client("klien"), 10))
	for i, id := range []string{"lama", "baru", "dicabut", "habis", "belum-ditukar"} {
		g := grant(id)
		g.CreatedAt = t0.Add(time.Duration(i) * time.Minute)
		must(t, s.CreateGrant(ctx, g, code(id)))
		if id != "belum-ditukar" {
			p := pair(id, id)
			if id == "habis" {
				p.RefreshExpiresAt = t0
			}
			must(t, s.CreateTokens(ctx, p))
		}
	}
	must(t, s.RevokeGrant(ctx, "dicabut", core.RevokedByOwner, t0))
	// Token yang sudah diputar tidak membuat sambungan muncul dua kali.
	must(t, s.RotateRefresh(ctx, "rt-lama", "klien", pair("lama", "lama2"), t0))
	must(t, s.TouchGrant(ctx, "lama", t0.Add(time.Hour)))

	got, err := s.ListConnections(ctx, t0)
	must(t, err)
	if len(got) != 2 || got[0].GrantID != "baru" || got[1].GrantID != "lama" {
		t.Fatalf("sambungan = %+v", got)
	}
	g := grant("lama")
	equal(t, got[1], core.Connection{GrantID: "lama", ClientName: client("klien").Name, UserID: g.UserID, UserVersion: g.UserVersion,
		CreatedAt: t0, LastUsedAt: t0.Add(time.Hour)})
}
