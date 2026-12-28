package ratelimit

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTest(limits map[core.Bucket]core.Limit, keys int) (*limiter, *fakeClock) {
	c := &fakeClock{time.Unix(1_700_000_000, 0)}
	return newLimiter(limits, c.now, keys), c
}

func want(t *testing.T, l core.RateLimiter, b core.Bucket, key string, ok bool, retry time.Duration) {
	t.Helper()
	gotOK, gotRetry := l.Allow(b, key)
	if gotOK != ok || gotRetry != retry {
		t.Fatalf("Allow(%s, %q) = %v, %v; mau %v, %v", b, key, gotOK, gotRetry, ok, retry)
	}
}

func TestBatasDanPemulihan(t *testing.T) {
	l, c := newTest(map[core.Bucket]core.Limit{"a": {Max: 2, Per: time.Minute}}, 10)
	want(t, l, "a", "x", true, 0)
	c.advance(20 * time.Second)
	want(t, l, "a", "x", true, 0)
	want(t, l, "a", "x", false, 40*time.Second)
	want(t, l, "a", "y", true, 0) // kunci lain tidak terpengaruh

	// Penolakan tidak memperpanjang waktu tunggu.
	c.advance(40*time.Second - 1)
	want(t, l, "a", "x", false, 1)
	c.advance(1)
	want(t, l, "a", "x", true, 0)
	// Jendela geser: permintaan kedua masih dihitung, jadi tidak ada lonjakan 2x.
	want(t, l, "a", "x", false, 20*time.Second)
}

func TestReset(t *testing.T) {
	limits := map[core.Bucket]core.Limit{"a": {Max: 1, Per: time.Minute}, "b": {Max: 1, Per: time.Minute}}
	l, _ := newTest(limits, 10)
	for _, b := range []core.Bucket{"a", "b"} {
		want(t, l, b, "x", true, 0)
		want(t, l, b, "y", true, 0)
	}
	l.Reset("a", "x")
	l.Reset("a", "tidak ada")
	l.Reset("bucket lain", "x")
	want(t, l, "a", "x", true, 0)
	want(t, l, "a", "y", false, time.Minute)
	want(t, l, "b", "x", false, time.Minute)
}

func TestBucketTanpaLimitDitolak(t *testing.T) {
	l, _ := newTest(map[core.Bucket]core.Limit{"nol": {Max: 0, Per: time.Minute}, "tanpa_waktu": {Max: 1}}, 10)
	for _, b := range []core.Bucket{"nol", "tanpa_waktu", "tidak ada"} {
		if ok, retry := l.Allow(b, "x"); ok || retry <= 0 {
			t.Errorf("%s: %v %v", b, ok, retry)
		}
	}
}

func TestDefaultLimits(t *testing.T) {
	l, _ := newTest(core.DefaultLimits(), maxKeys)
	for b, limit := range core.DefaultLimits() {
		for range limit.Max {
			want(t, l, b, "", true, 0)
		}
		want(t, l, b, "", false, limit.Per)
	}
}

func TestKunciIP(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", true},
		{"2001:db8:1:2::1", "2001:db8:1:3::1", false},
		{"::ffff:203.0.113.1", "203.0.113.1", true},
		{"203.0.113.1", "203.0.113.2", false},
		{"fe80::1%eth0", "fe80::2%eth1", true},
		{"wl_grant_a", "wl_grant_b", false},
	} {
		l, _ := newTest(map[core.Bucket]core.Limit{"a": {Max: 1, Per: time.Minute}}, 10)
		l.Allow("a", c.a)
		if ok, _ := l.Allow("a", c.b); ok == c.same {
			t.Errorf("%s dan %s: satu kunci = %v, mau %v", c.a, c.b, !ok, c.same)
		}
	}
}

func TestMemoriTerbatas(t *testing.T) {
	const keys = 50
	l, c := newTest(map[core.Bucket]core.Limit{
		core.BucketLogin:       {Max: 1, Per: time.Minute},
		core.BucketLoginGlobal: {Max: 1, Per: time.Minute},
	}, keys)
	want(t, l, core.BucketLoginGlobal, "", true, 0)
	want(t, l, core.BucketLogin, "penyerang", true, 0)
	for i := range 20 * keys {
		l.Allow(core.BucketLogin, fmt.Sprintf("ip-%d", i))
		// Kunci yang terus mencoba tidak ikut terbuang walaupun ditolak.
		want(t, l, core.BucketLogin, "penyerang", false, time.Minute)
	}
	b := l.buckets[core.BucketLogin]
	if len(b.entries) != keys || b.recent.Len() != keys {
		t.Errorf("kunci = %d, daftar = %d, mau %d", len(b.entries), b.recent.Len(), keys)
	}
	// Banjir kunci di bucket login tidak menghapus hitungan global.
	want(t, l, core.BucketLoginGlobal, "", false, time.Minute)

	// Kunci lama dibuang begitu waktunya lewat.
	c.advance(time.Minute)
	want(t, l, core.BucketLogin, "baru", true, 0)
	if len(b.entries) != 1 || b.recent.Len() != 1 {
		t.Errorf("setelah kedaluwarsa: kunci = %d, daftar = %d", len(b.entries), b.recent.Len())
	}
}

func TestBersamaan(t *testing.T) {
	l := New(map[core.Bucket]core.Limit{"a": {Max: 50, Per: time.Hour}, "b": {Max: 5, Per: time.Hour}}, time.Now)
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for g := range 20 {
		wg.Go(func() {
			for i := range 20 {
				if ok, _ := l.Allow("a", "sama"); ok {
					allowed.Add(1)
				}
				key := fmt.Sprint(g, i%3)
				l.Allow("b", key)
				l.Reset("b", key)
			}
		})
	}
	wg.Wait()
	if allowed.Load() != 50 {
		t.Errorf("diterima = %d, mau tepat 50", allowed.Load())
	}
}
