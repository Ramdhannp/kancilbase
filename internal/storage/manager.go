package storage

import (
	"fmt"
	"sort"
)

// Manager memegang semua driver yang terkonfigurasi dan driver bawaan untuk upload baru.
//
// Berkas lama tetap dilayani oleh driver yang tercatat di _files.storage_driver walau bawaan diganti;
// itu sebabnya driver non-bawaan tetap didaftarkan selama masih ada berkas yang memakainya.
type Manager struct {
	def     string
	drivers map[string]Driver
}

// NewManager mendaftarkan driver; def harus salah satunya.
func NewManager(def string, drivers ...Driver) (*Manager, error) {
	m := &Manager{def: def, drivers: map[string]Driver{}}
	for _, d := range drivers {
		if d == nil {
			continue
		}
		if _, dup := m.drivers[d.Name()]; dup {
			return nil, fmt.Errorf("storage: driver %s didaftarkan dua kali", d.Name())
		}
		m.drivers[d.Name()] = d
	}
	if _, ok := m.drivers[def]; !ok {
		return nil, fmt.Errorf("%w: driver bawaan %q tidak terkonfigurasi", ErrUnavailable, def)
	}
	return m, nil
}

// Default adalah driver untuk upload baru.
func (m *Manager) Default() Driver { return m.drivers[m.def] }

// For mengembalikan driver menurut nama yang tercatat di berkas. ErrUnavailable bila instance ini
// tidak mengonfigurasinya (mis. berkas ber-driver s3 tetapi kredensial S3 belum diatur).
func (m *Manager) For(name string) (Driver, error) {
	d, ok := m.drivers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnavailable, name)
	}
	return d, nil
}

// Names daftar driver terkonfigurasi, terurut.
func (m *Manager) Names() []string {
	out := make([]string, 0, len(m.drivers))
	for n := range m.drivers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
