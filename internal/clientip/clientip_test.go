package clientip

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func req(remote string, hdr ...string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	return r
}

func TestParse(t *testing.T) {
	for _, ok := range []string{"", "  ", "10.0.0.0/8", "10.0.0.0/8, 127.0.0.1/32", "127.0.0.1", "::1", "fd00::/8", "2001:db8::/32,192.168.0.0/16", "::ffff:10.0.0.0/104"} {
		if _, err := Parse(ok); err != nil {
			t.Errorf("Parse(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"10.0.0.0/33", "load-balancer", "10.0.0.0/8, nope", "300.1.1.1", "10.0.0.0/"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) diterima", bad)
		}
	}
	if r, _ := Parse(""); r.Enabled() {
		t.Error("daftar kosong harus nonaktif")
	}
	var nilResolver *Resolver
	if nilResolver.Enabled() {
		t.Error("Resolver nil harus nonaktif")
	}
}

func TestIP(t *testing.T) {
	cases := []struct {
		name    string
		trusted string
		remote  string
		hdr     []string
		want    string
	}{
		// Tanpa setelan: perilaku lama, header diabaikan.
		{"tanpa setelan, tanpa header", "", "203.0.113.9:5000", nil, "203.0.113.9"},
		{"tanpa setelan, header palsu diabaikan", "", "203.0.113.9:5000", []string{"X-Forwarded-For", "1.2.3.4"}, "203.0.113.9"},
		{"tanpa setelan, IPv6", "", "[2001:db8::7]:5000", []string{"X-Forwarded-For", "1.2.3.4"}, "2001:db8::7"},

		// Header palsu dari klien yang bukan proxy tepercaya.
		{"klien tidak tepercaya memalsukan XFF", "10.0.0.0/8", "203.0.113.9:5000", []string{"X-Forwarded-For", "1.2.3.4"}, "203.0.113.9"},
		{"klien tidak tepercaya memalsukan IP internal", "10.0.0.0/8", "203.0.113.9:5000", []string{"X-Forwarded-For", "10.1.1.1"}, "203.0.113.9"},
		{"proxy lain di luar daftar", "10.0.0.0/8", "172.16.0.1:5000", []string{"X-Forwarded-For", "1.2.3.4"}, "172.16.0.1"},

		// Dari proxy tepercaya.
		{"proxy tepercaya, satu klien", "10.0.0.0/8", "10.0.0.5:443", []string{"X-Forwarded-For", "198.51.100.7"}, "198.51.100.7"},
		{"proxy tepercaya tanpa XFF", "10.0.0.0/8", "10.0.0.5:443", nil, "10.0.0.5"},
		{"klien memalsukan entri kiri, proxy menambah kanan", "10.0.0.0/8", "10.0.0.5:443", []string{"X-Forwarded-For", "1.2.3.4, 198.51.100.7"}, "198.51.100.7"},
		{"alamat host tunggal tanpa prefix", "10.0.0.5", "10.0.0.5:443", []string{"X-Forwarded-For", "198.51.100.7"}, "198.51.100.7"},

		// Rantai proxy berlapis.
		{"rantai: klien, lb1, lb2", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "198.51.100.7, 10.0.0.9"}, "198.51.100.7"},
		{"rantai tiga lapis", "10.0.0.0/8,192.168.0.0/16", "10.0.0.2:443", []string{"X-Forwarded-For", "9.9.9.9, 198.51.100.7, 192.168.1.1, 10.0.0.8"}, "198.51.100.7"},
		{"rantai dengan klien palsu di kiri", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "6.6.6.6, 198.51.100.7, 10.0.0.8"}, "198.51.100.7"},
		{"beberapa baris header digabung", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "6.6.6.6", "X-Forwarded-For", "198.51.100.7, 10.0.0.8"}, "198.51.100.7"},
		{"semua entri tepercaya: yang paling kiri", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "10.9.9.9, 10.0.0.8"}, "10.9.9.9"},
		{"entri sampah menghentikan penelusuran", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "1.2.3.4, bukan-ip, 10.0.0.8"}, "10.0.0.8"},
		{"entri sampah di kanan", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "1.2.3.4, bukan-ip"}, "10.0.0.2"},
		{"entri dengan port", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "198.51.100.7:51234"}, "198.51.100.7"},

		// IPv6.
		{"IPv6 klien lewat proxy IPv4", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "2001:db8::1"}, "2001:db8::1"},
		{"IPv6 klien dengan port dan kurung", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "[2001:db8::1]:4000"}, "2001:db8::1"},
		{"IPv6 klien dalam kurung tanpa port", "10.0.0.0/8", "10.0.0.2:443", []string{"X-Forwarded-For", "[2001:db8::1]"}, "2001:db8::1"},
		{"IPv6 proxy tepercaya", "fd00::/8", "[fd00::5]:443", []string{"X-Forwarded-For", "2001:db8::abcd"}, "2001:db8::abcd"},
		{"IPv6 ditulis tidak kanonik", "fd00::/8", "[fd00::5]:443", []string{"X-Forwarded-For", "2001:0DB8:0:0:0:0:0:1"}, "2001:db8::1"},
		{"IPv6 proxy di rantai", "fd00::/8,10.0.0.0/8", "[fd00::5]:443", []string{"X-Forwarded-For", "2001:db8::1, fd00::9"}, "2001:db8::1"},
		{"IPv6 klien tidak tepercaya memalsukan", "fd00::/8", "[2001:db8::99]:443", []string{"X-Forwarded-For", "1.2.3.4"}, "2001:db8::99"},
		{"IPv4 dipetakan ke IPv6 cocok dengan CIDR IPv4", "10.0.0.0/8", "[::ffff:10.0.0.5]:443", []string{"X-Forwarded-For", "198.51.100.7"}, "198.51.100.7"},
		{"entri IPv4-mapped dinormalkan", "10.0.0.0/8", "10.0.0.5:443", []string{"X-Forwarded-For", "::ffff:198.51.100.7"}, "198.51.100.7"},
	}
	for _, c := range cases {
		res, err := Parse(c.trusted)
		if err != nil {
			t.Fatalf("%s: Parse: %v", c.name, err)
		}
		if got := res.IP(req(c.remote, c.hdr...)); got != c.want {
			t.Errorf("%s: IP = %q, mau %q", c.name, got, c.want)
		}
	}
}

func TestScheme(t *testing.T) {
	res, _ := Parse("10.0.0.0/8")
	tlsReq := func(remote string, hdr ...string) *http.Request {
		r := req(remote, hdr...)
		r.TLS = &tls.ConnectionState{}
		return r
	}
	cases := []struct {
		name string
		res  *Resolver
		r    *http.Request
		want string
	}{
		{"polos", nil, req("203.0.113.9:1"), "http"},
		{"TLS langsung", nil, tlsReq("203.0.113.9:1"), "https"},
		{"tanpa setelan, header diabaikan", nil, req("203.0.113.9:1", "X-Forwarded-Proto", "https"), "http"},
		{"klien tidak tepercaya, header palsu", res, req("203.0.113.9:1", "X-Forwarded-Proto", "https"), "http"},
		{"proxy tepercaya https", res, req("10.0.0.2:1", "X-Forwarded-Proto", "https"), "https"},
		{"proxy tepercaya http walau koneksi TLS", res, tlsReq("10.0.0.2:1", "X-Forwarded-Proto", "http"), "http"},
		{"proxy tepercaya tanpa header", res, req("10.0.0.2:1"), "http"},
		{"huruf besar", res, req("10.0.0.2:1", "X-Forwarded-Proto", "HTTPS"), "https"},
		{"daftar: entri paling kanan", res, req("10.0.0.2:1", "X-Forwarded-Proto", "https, http"), "http"},
		{"daftar: klien memalsukan, proxy menambah", res, req("10.0.0.2:1", "X-Forwarded-Proto", "http, https"), "https"},
		{"nilai aneh diabaikan", res, req("10.0.0.2:1", "X-Forwarded-Proto", "javascript"), "http"},
		{"nilai aneh, koneksi TLS", res, tlsReq("10.0.0.2:1", "X-Forwarded-Proto", "ftp"), "https"},
	}
	for _, c := range cases {
		if got := c.res.Scheme(c.r); got != c.want {
			t.Errorf("%s: Scheme = %q, mau %q", c.name, got, c.want)
		}
	}
}

func TestMiddlewareAndFrom(t *testing.T) {
	res, _ := Parse("10.0.0.0/8")
	var got Info
	h := res.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = From(r) }))
	h.ServeHTTP(httptest.NewRecorder(), req("10.0.0.2:1", "X-Forwarded-For", "198.51.100.7", "X-Forwarded-Proto", "https"))
	if got.IP != "198.51.100.7" || got.Scheme != "https" {
		t.Errorf("lewat middleware: %+v", got)
	}
	// Tanpa middleware: alamat koneksi langsung, header diabaikan.
	if info := From(req("10.0.0.2:1", "X-Forwarded-For", "198.51.100.7")); info.IP != "10.0.0.2" || info.Scheme != "http" {
		t.Errorf("tanpa middleware: %+v", info)
	}
}
