package clientip

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func prefixes(list ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range list {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func TestClientIP(t *testing.T) {
	private := prefixes("127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "fc00::/7")
	for _, c := range []struct {
		name    string
		trusted []netip.Prefix
		remote  string
		xff     []string
		want    string
	}{
		{"langsung tanpa header", private, "203.0.113.9:1234", nil, "203.0.113.9"},
		{"XFF palsu dari internet", private, "203.0.113.9:1234", []string{"1.1.1.1"}, "203.0.113.9"},
		{"lewat proxy", private, "172.18.0.1:1234", []string{"203.0.113.9"}, "203.0.113.9"},
		{"XFF palsu lewat proxy", private, "172.18.0.1:1234", []string{"1.1.1.1, 127.0.0.1, 203.0.113.9"}, "203.0.113.9"},
		{"rantai proxy", private, "172.18.0.1:1234", []string{"1.1.1.1, 203.0.113.9, 10.0.0.2,10.0.0.3"}, "203.0.113.9"},
		{"beberapa header", private, "172.18.0.1:1234", []string{"1.1.1.1", "203.0.113.9, 10.0.0.2", "10.0.0.3"}, "203.0.113.9"},
		{"header palsu terpisah", private, "172.18.0.1:1234", []string{"1.1.1.1", "203.0.113.9"}, "203.0.113.9"},
		{"semua tepercaya", private, "127.0.0.1:1", []string{"10.0.0.8, 10.0.0.9"}, "10.0.0.8"},
		{"proxy tanpa header", private, "127.0.0.1:1", nil, "127.0.0.1"},
		{"none", nil, "127.0.0.1:1", []string{"203.0.113.9"}, "127.0.0.1"},
		{"entri rusak paling kanan", private, "127.0.0.1:1", []string{"203.0.113.9, rusak"}, "127.0.0.1"},
		{"entri rusak di tengah", private, "127.0.0.1:1", []string{"203.0.113.9, unknown, 10.0.0.2"}, "10.0.0.2"},
		{"entri kosong", private, "127.0.0.1:1", []string{"203.0.113.9,,10.0.0.2"}, "10.0.0.2"},
		{"header kosong", private, "127.0.0.1:1", []string{"203.0.113.9", ""}, "127.0.0.1"},
		{"entri dengan port", private, "127.0.0.1:1", []string{"203.0.113.9:5555, [fd00::1]:80"}, "203.0.113.9"},
		{"IPv6", private, "[::1]:1", []string{"2001:DB8::5"}, "2001:db8::5"},
		{"IPv6 langsung", private, "[2001:db8::9]:1", []string{"1.1.1.1"}, "2001:db8::9"},
		{"IPv4-mapped remote", private, "[::ffff:172.18.0.1]:1", []string{"203.0.113.9"}, "203.0.113.9"},
		{"IPv4-mapped di XFF", private, "127.0.0.1:1", []string{"::ffff:203.0.113.9, ::ffff:10.0.0.1"}, "203.0.113.9"},
		{"zona IPv6", prefixes("fe80::/10"), "[fe80::1%eth0]:1", []string{"203.0.113.9"}, "203.0.113.9"},
		{"remote tanpa port", private, "203.0.113.9", nil, "203.0.113.9"},
		{"remote bukan IP", private, "@", []string{"203.0.113.9"}, unknown},
		{"remote kosong", private, "", nil, unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			r.Header["X-Forwarded-For"] = c.xff
			r.Header.Set("X-Real-IP", "8.8.8.8")
			r.Header.Set("Forwarded", "for=8.8.4.4")
			if got := New(c.trusted).ClientIP(r); got != c.want {
				t.Errorf("ClientIP = %q, mau %q", got, c.want)
			}
		})
	}
}
