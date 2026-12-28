// Package ratelimit membatasi laju permintaan di memori proses.
package ratelimit

import (
	"container/list"
	"net/netip"
	"sync"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// maxKeys membatasi jumlah kunci per bucket. Setiap bucket punya tabel sendiri,
// jadi banjir di satu bucket tidak bisa membuang hitungan bucket lain (penting
// untuk BucketLoginGlobal yang hanya punya satu kunci).
const maxKeys = 10_000

// limiter memakai jendela geser yang tepat: tiap kunci menyimpan waktu
// permintaan yang diterima, paling banyak Limit.Max buah.
type limiter struct {
	mu      sync.Mutex
	now     core.Clock
	start   time.Time
	maxKeys int
	buckets map[core.Bucket]*bucket
}

type bucket struct {
	limit   core.Limit
	entries map[string]*list.Element
	recent  *list.List // *entry; depan = paling baru dicoba
}

type entry struct {
	key  string
	last time.Duration   // percobaan terakhir, termasuk yang ditolak
	hits []time.Duration // permintaan yang diterima, urut dari yang terlama
}

// New mengembalikan core.RateLimiter.
func New(limits map[core.Bucket]core.Limit, now core.Clock) core.RateLimiter {
	return newLimiter(limits, now, maxKeys)
}

func newLimiter(limits map[core.Bucket]core.Limit, now core.Clock, maxKeys int) *limiter {
	l := &limiter{now: now, start: now(), maxKeys: maxKeys, buckets: map[core.Bucket]*bucket{}}
	for name, limit := range limits {
		if limit.Max > 0 && limit.Per > 0 {
			l.buckets[name] = &bucket{limit: limit, entries: map[string]*list.Element{}, recent: list.New()}
		}
	}
	return l
}

func (l *limiter) Allow(name core.Bucket, key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[name]
	if b == nil {
		return false, time.Minute
	}
	// Selisih dari start memakai jam monotonik bila tersedia, jadi perubahan
	// jam sistem tidak melonggarkan batas.
	now := l.now().Sub(l.start)
	b.dropExpired(now)

	key = normalizeKey(key)
	el := b.entries[key]
	if el == nil {
		// Penuh: buang yang paling lama tidak mencoba. Kunci yang terus mencoba
		// selalu di depan, jadi menghapus hitungannya butuh maxKeys alamat lain.
		if len(b.entries) >= l.maxKeys {
			b.remove(b.recent.Back())
		}
		el = b.recent.PushFront(&entry{key: key})
		b.entries[key] = el
	}
	b.recent.MoveToFront(el)
	e := el.Value.(*entry)
	e.last = now

	old := 0
	for old < len(e.hits) && now-e.hits[old] >= b.limit.Per {
		old++
	}
	e.hits = append(e.hits[:0], e.hits[old:]...)
	if len(e.hits) >= b.limit.Max {
		// Yang ditolak tidak dihitung: mencoba terus tidak memperpanjang tunggu.
		return false, e.hits[0] + b.limit.Per - now
	}
	e.hits = append(e.hits, now)
	return true, 0
}

func (l *limiter) Reset(name core.Bucket, key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.buckets[name]; b != nil {
		if el := b.entries[normalizeKey(key)]; el != nil {
			b.remove(el)
		}
	}
}

// dropExpired membuang kunci yang semua hitungannya sudah lewat. Daftar urut
// menurut percobaan terakhir, jadi cukup diperiksa dari belakang.
func (b *bucket) dropExpired(now time.Duration) {
	for el := b.recent.Back(); el != nil && now-el.Value.(*entry).last >= b.limit.Per; el = b.recent.Back() {
		b.remove(el)
	}
}

func (b *bucket) remove(el *list.Element) {
	delete(b.entries, el.Value.(*entry).key)
	b.recent.Remove(el)
}

// normalizeKey menggabungkan IPv6 per /64, karena satu pelanggan biasanya
// menguasai seluruh /64. Kunci yang bukan IP dipakai apa adanya.
func normalizeKey(key string) string {
	addr, err := netip.ParseAddr(key)
	if err != nil {
		return key
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}
