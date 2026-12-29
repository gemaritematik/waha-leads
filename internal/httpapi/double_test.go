package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

// NOWEB menjawab sendText dengan "key", bukan "id". Pesannya tetap harus
// tampil sekali di ruang chat, juga yang sudah telanjur tercatat dua kali.
func TestPesanTidakTampilDobel(t *testing.T) {
	re := setupReply(t, true)
	re.waha.noweb = true
	re.now = time.Now() // riwayat WAHA tiruan memakai jam asli
	chat := re.lead.Phone + "@c.us"
	count := func(body string) (n int) {
		t.Helper()
		var out struct{ Messages []app.InboxMessage }
		if code := re.call("GET", "/api/inbox/messages?server=vps1&session=nomor1&chat="+chat, nil, &out); code != 200 {
			t.Fatalf("ruang chat: %d", code)
		}
		for _, m := range out.Messages {
			if m.Body == body {
				n++
			}
		}
		return n
	}
	re.in(t, "A", "Halo")
	re.tick(30 * time.Second)
	if len(re.kiriman()) != 1 {
		t.Fatalf("terkirim: %v", re.kiriman())
	}
	re.out(t, "sent-1", "Baik Bu, kami bantu ya.") // gema webhook-nya
	if n := count("Baik Bu, kami bantu ya."); n != 1 {
		t.Errorf("balasan AI tampil %d kali", n)
	}

	// Catatan lama dengan ID buatan sendiri: pasangannya di WAHA yang tampil.
	old := func(key string) {
		t.Helper()
		if _, err := re.app.Store.RecordMessage(context.Background(), key, re.lead.Phone, store.Message{Server: "vps1", Session: "nomor1", ChatID: chat, FromMe: true, Body: "pesan lama", TS: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	old("lokal-1")
	if n := count("pesan lama"); n != 1 {
		t.Errorf("tanpa pasangan harus tetap tampil: %d", n)
	}
	re.waha.mu.Lock()
	re.waha.history[chat] = append(re.waha.history[chat], map[string]any{"id": "true_" + chat + "_ASLI", "timestamp": time.Now().Unix() - 3, "to": chat, "fromMe": true, "body": "pesan lama"})
	re.waha.mu.Unlock()
	if n := count("pesan lama"); n != 1 {
		t.Errorf("pesan lama tampil %d kali", n)
	}
	old("lokal-2") // dikirim dua kali sungguhan: dua-duanya tampil
	if n := count("pesan lama"); n != 2 {
		t.Errorf("dua kiriman sungguhan tampil %d kali", n)
	}
}
