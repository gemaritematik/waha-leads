package app

import (
	"strings"
	"testing"
)

func TestDraftWarningLink(t *testing.T) {
	const held = "Ada link yang tidak ada di daftar fakta."
	for _, c := range []struct {
		text, known string
		held        bool
	}{
		// Berbagai bentuk link yang tidak dikenal.
		{"Daftar di https://palsu.example/x", "", true},
		{"Daftar di www.palsu.example", "", true},
		{"Cek bit.ly/promo ya kak", "", true},
		{"Chat ke wa.me/628123456789", "", true},
		{"Lihat tokokita.com", "", true},
		{"Lihat promo.co.id.", "", true},
		{"(tokokita.com)", "", true},
		{"*tokokita.com*", "", true},
		{"_tokokita.com_", "", true},
		{"Link:Tokokita.COM/Promo", "", true},
		{"TOKOKITA.ID ya", "", true},
		{"tokokita.com.Nanti kami kabari", "", true},
		{"tokokita.com-murah", "", true},
		{"tokokita.com:8080", "", true},
		{"tokokita.shop?ref=a", "", true},
		{"tokó.рф", "", true},
		{"xn--tko-0na.com", "", true},
		{"whatsapp://send?text=halo", "", true},
		{"Email ke cs@tokokita.com", "", true},

		// Bukan link.
		{"Buku, pensil, dll. Boleh dicek", "", false},
		{"Buku dll.boleh dibawa", "", false},
		{"Mulai jam 08.00 ya", "jam 08.00", false},
		{"Biaya Rp150.000/bulan", "Rp150.000", false},
		{"Nilainya 3.5 dari 4.0", "3.5 4.0", false},
		{"Halo Bu.Rina, apa kabar?", "", false},
		{"Siap kak.Boleh dicek dulu", "", false},
		{"Dengan Rina, S.Pd., M.Pd.", "", false},
		{"Dengan Dr.Ir.Budi S.Si, M.Sc dan Ani S.Ag. M.Si.", "", false},
		{"Untuk a.n. Rina, s.d. besok...ya", "", false},
		{"Filenya brosur.pdf", "", false},
		{"Lihat T.Me/promo", "", true}, // mirip gelar, tapi ada alamatnya

		// Link yang sama, ditulis berbeda.
		{"Lihat toko.com/harga.", "https://toko.com/harga", false},
		{"Lihat https://www.toko.com/harga/", "Daftar harga: toko.com/harga", false},
		{"Lihat http://Toko.com!", "www.toko.com", false},
		{"Lihat (toko.com)", "https://toko.com/", false},
		{"toko.com.Nanti kami kabari", "toko.com", false},
		{"cs@toko.com", "Email: cs@toko.com", false},

		// Mirip link yang dikenal, tapi bukan yang itu.
		{"toko.com/hargapalsu", "https://toko.com/harga", true},
		{"toko.com/harga/lain", "https://toko.com/harga", true},
		{"https://toko.com/harg", "https://toko.com/harga", true},
		{"toko.com", "https://toko.com/harga", true},
		{"toko.com/harga?ke=jahat", "https://toko.com/harga", true},
		{"toko.com.jahat.id", "toko.com", true},
		{"https://toko.com.jahat.id/harga", "https://toko.com/harga", true},
		{"toko.com-jahat.id", "toko.com", true},
		{"jahattoko.com", "toko.com", true},
		{"jahat.toko.com", "toko.com", true},
		{"toko.co", "toko.com", true},
		{"toko.com@jahat.id", "toko.com", true},
		{"https://toko.com@jahat.id", "https://toko.com", true},
		{`toko.com\@jahat.id`, "toko.com", true},
		{"toko.com,jahat.id", "toko.com", true},
		{"cs@toko.com", "toko.com", true},
		{"bit.ly/PROMO", "bit.ly/promo", true},
		{"ftp://toko.com", "toko.com", true},
	} {
		if got := draftWarning(c.text, c.known); (got == held) != c.held || (!c.held && got != "") {
			t.Errorf("%q (dikenal %q): %q, harusnya ditahan=%v", c.text, c.known, got, c.held)
		}
	}
	if got := findLinks("https://www.Toko.com/Harga/, bit.ly/a"); strings.Join(got, " ") != "toko.com/Harga bit.ly/a" {
		t.Errorf("bentuk baku: %q", got)
	}
}
