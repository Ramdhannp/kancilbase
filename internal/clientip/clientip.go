// Package clientip menentukan alamat IP klien dan skema (http/https) sebuah request, dengan memercayai
// header proxy (X-Forwarded-For, X-Forwarded-Proto) HANYA bila koneksi langsung berasal dari proxy
// yang didaftarkan (KANCIL_TRUSTED_PROXIES). Selain itu header tersebut diabaikan karena bisa diisi klien
// mana pun, yang berarti pembatas laju bisa dilewati dan log bisa dipalsukan.
package clientip

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Resolver memuat daftar proxy tepercaya. Nilai nil (atau daftar kosong) = tidak ada proxy tepercaya:
// alamat klien adalah alamat koneksi langsung dan skema ditentukan oleh TLS.
type Resolver struct {
	trusted []netip.Prefix
}

// Parse membaca daftar CIDR dipisah koma, mis. "10.0.0.0/8, 127.0.0.1/32, fd00::/8". Alamat tanpa
// panjang prefix dianggap satu host (/32 atau /128). String kosong menghasilkan Resolver nil.
func Parse(list string) (*Resolver, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, err := parsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("proxy tepercaya %q tidak valid: pakai CIDR seperti 10.0.0.0/8 atau alamat IP", item)
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return &Resolver{trusted: out}, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		// IPv4 yang ditulis sebagai ::ffff:a.b.c.d/n dicocokkan sebagai IPv4.
		if a := p.Addr(); a.Is4In6() && p.Bits() >= 96 {
			return netip.PrefixFrom(a.Unmap(), p.Bits()-96), nil
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap().WithZone("")
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Enabled melaporkan apakah ada proxy tepercaya.
func (r *Resolver) Enabled() bool { return r != nil && len(r.trusted) > 0 }

func (r *Resolver) isTrusted(a netip.Addr) bool {
	if !r.Enabled() {
		return false
	}
	a = a.Unmap().WithZone("")
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// peer: alamat koneksi langsung. raw adalah teks aslinya tanpa port (dipakai apa adanya bila bukan IP).
func peer(req *http.Request) (raw string, addr netip.Addr, ok bool) {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	host = strings.Trim(host, "[]")
	a, err := netip.ParseAddr(host)
	if err != nil {
		return host, netip.Addr{}, false
	}
	return host, a, true
}

// IP mengembalikan alamat klien. Bila koneksi langsung berasal dari proxy tepercaya, alamat itu adalah
// entri paling kanan di X-Forwarded-For yang bukan proxy tepercaya (entri di sebelah kirinya bisa
// dipalsukan klien, jadi tidak pernah dipakai selama masih ada entri di kanannya yang bukan proxy kita).
// Bila semua entri adalah proxy tepercaya, entri paling kiri yang dipakai. Entri yang bukan alamat IP
// menghentikan penelusuran: hasilnya alamat terakhir yang sah. Tanpa header atau tanpa proxy tepercaya,
// hasilnya alamat koneksi langsung.
func (r *Resolver) IP(req *http.Request) string {
	raw, direct, ok := peer(req)
	if !ok || !r.isTrusted(direct) {
		return raw
	}
	entries := forwardedFor(req)
	current := direct.Unmap().WithZone("")
	for i := len(entries) - 1; i >= 0; i-- {
		a, ok := parseEntry(entries[i])
		if !ok {
			return current.String()
		}
		current = a
		if !r.isTrusted(a) {
			return a.String()
		}
	}
	return current.String()
}

// forwardedFor menggabungkan semua baris header X-Forwarded-For menjadi daftar entri berurutan (kiri → kanan).
func forwardedFor(req *http.Request) []string {
	var out []string
	for _, line := range req.Header.Values("X-Forwarded-For") {
		for _, e := range strings.Split(line, ",") {
			if e = strings.TrimSpace(e); e != "" {
				out = append(out, e)
			}
		}
	}
	return out
}

// parseEntry membaca satu entri X-Forwarded-For: IPv4, IPv6, "ip:port", atau "[ip6]:port".
func parseEntry(s string) (netip.Addr, bool) {
	s = strings.Trim(s, `"`)
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap().WithZone(""), true
}

// Scheme mengembalikan "https" atau "http". Dari proxy tepercaya dipakai entri paling kanan
// X-Forwarded-Proto (ditulis proxy terdekat, yang kita percaya); nilai selain http/https diabaikan.
// Selain itu skema ditentukan oleh TLS koneksi langsung.
func (r *Resolver) Scheme(req *http.Request) string {
	if _, direct, ok := peer(req); ok && r.isTrusted(direct) {
		if s := forwardedProto(req); s != "" {
			return s
		}
	}
	if req.TLS != nil {
		return "https"
	}
	return "http"
}

// forwardedProto: entri paling kanan X-Forwarded-Proto bila http atau https, selain itu "".
func forwardedProto(req *http.Request) string {
	vals := req.Header.Values("X-Forwarded-Proto")
	for i := len(vals) - 1; i >= 0; i-- {
		parts := strings.Split(vals[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			switch s := strings.ToLower(strings.TrimSpace(parts[j])); s {
			case "http", "https":
				return s
			case "":
				continue
			default:
				return ""
			}
		}
	}
	return ""
}

// Info adalah hasil penentuan untuk satu request.
type Info struct {
	IP     string
	Scheme string
}

type ctxKey struct{}

// Middleware menghitung Info sekali per request dan menyimpannya di context, supaya pembatas laju, log,
// realtime, dan pembangun URL memakai satu jawaban yang sama (lihat From).
func (r *Resolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		info := Info{IP: r.IP(req), Scheme: r.Scheme(req)}
		next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), ctxKey{}, info)))
	})
}

// From membaca Info dari context request. Tanpa Middleware (mis. handler dipanggil langsung) hasilnya dihitung
// seperti tanpa proxy tepercaya: alamat koneksi langsung dan skema dari TLS.
func From(req *http.Request) Info {
	if info, ok := req.Context().Value(ctxKey{}).(Info); ok {
		return info
	}
	var none *Resolver
	return Info{IP: none.IP(req), Scheme: none.Scheme(req)}
}
