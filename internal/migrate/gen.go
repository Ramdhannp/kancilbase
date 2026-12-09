package migrate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Penanda di file migrasi buatan generator.
const (
	HeaderMarker   = "-- kancil:migration v1"
	MetadataMarker = "-- kancil:metadata"
)

// Operasi metadata per collection.
const (
	OpCreate = "create"
	OpUpdate = "update"
	OpDelete = "delete"
)

// CollectionState adalah bagian _collections yang ikut dimigrasikan.
type CollectionState struct {
	Name   string         `json:"name,omitempty"`
	Type   string         `json:"type,omitempty"`
	Fields []schema.Field `json:"fields,omitempty"`
	Rules  *schema.Rules  `json:"rules,omitempty"`
	// Indexes pointer supaya perubahan menjadi daftar kosong tetap tertulis.
	Indexes *[]string `json:"indexes,omitempty"`
}

// MetaChange adalah satu baris metadata: perubahan satu collection. Before/After hanya berisi
// kunci yang berubah (create: After lengkap; delete: Before lengkap). Nilai "before" dipakai
// saat migrasi dijalankan untuk mendeteksi database yang sudah berbeda dari dugaan file.
type MetaChange struct {
	Collection string           `json:"collection"`
	ID         string           `json:"id,omitempty"`
	Op         string           `json:"op"`
	Before     *CollectionState `json:"before,omitempty"`
	After      *CollectionState `json:"after,omitempty"`
}

// File adalah isi satu file migrasi.
type File struct {
	Summary     string
	Destructive bool
	DDL         []string
	// Down SQL pembatal DDL (ditulis sebagai komentar di bagian -- kancil:down); kosong bila
	// DDL tidak bisa dibalik otomatis.
	Down []string
	Meta []MetaChange
}

func stateOf(c *schema.Collection) *CollectionState {
	r := c.Rules
	idx := c.Indexes
	if idx == nil {
		idx = []string{}
	}
	return &CollectionState{Name: c.Name, Type: c.Type, Fields: c.Fields, Rules: &r, Indexes: &idx}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// DiffCollections membandingkan dua snapshot _collections (dicocokkan lewat id, sehingga
// rename terdeteksi) dan menghasilkan perubahan metadata terurut nama.
func DiffCollections(before, after []*schema.Collection) []MetaChange {
	byID := func(list []*schema.Collection) map[string]*schema.Collection {
		m := map[string]*schema.Collection{}
		for _, c := range list {
			m[c.ID] = c
		}
		return m
	}
	b, a := byID(before), byID(after)
	var out []MetaChange
	for id, ac := range a {
		bc, ok := b[id]
		if !ok {
			out = append(out, MetaChange{Collection: ac.Name, ID: id, Op: OpCreate, After: stateOf(ac)})
			continue
		}
		bs, as := &CollectionState{}, &CollectionState{}
		changed := false
		if bc.Name != ac.Name {
			bs.Name, as.Name, changed = bc.Name, ac.Name, true
		}
		if bc.Type != ac.Type {
			bs.Type, as.Type, changed = bc.Type, ac.Type, true
		}
		if !jsonEqual(bc.Fields, ac.Fields) {
			bs.Fields, as.Fields, changed = bc.Fields, ac.Fields, true
		}
		if !jsonEqual(bc.Rules, ac.Rules) {
			br, ar := bc.Rules, ac.Rules
			bs.Rules, as.Rules, changed = &br, &ar, true
		}
		if !jsonEqual(nonNil(bc.Indexes), nonNil(ac.Indexes)) {
			bi, ai := nonNil(bc.Indexes), nonNil(ac.Indexes)
			bs.Indexes, as.Indexes, changed = &bi, &ai, true
		}
		if changed {
			out = append(out, MetaChange{Collection: ac.Name, ID: id, Op: OpUpdate, Before: bs, After: as})
		}
	}
	for id, bc := range b {
		if _, ok := a[id]; !ok {
			out = append(out, MetaChange{Collection: bc.Name, ID: id, Op: OpDelete, Before: stateOf(bc)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Collection != out[j].Collection {
			return out[i].Collection < out[j].Collection
		}
		return out[i].Op < out[j].Op
	})
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

var destructiveDDL = regexp.MustCompile(`(?i)^\s*(DROP\s+TABLE|ALTER\s+TABLE\s+\S+\s+(DROP\s+COLUMN|ALTER\s+COLUMN\s+\S+\s+(SET\s+DATA\s+)?TYPE))`)

// IsDestructive: statement bisa menghapus atau mengubah data yang ada.
func IsDestructive(stmt string) bool { return destructiveDDL.MatchString(stmt) }

// NewFile menyusun file migrasi dari DDL yang dijalankan dan perubahan metadata.
func NewFile(ddl []string, meta []MetaChange) File {
	f := File{DDL: ddl, Meta: meta}
	for _, s := range ddl {
		if IsDestructive(s) {
			f.Destructive = true
		}
	}
	if down, ok := ReverseDDL(ddl); ok && len(ddl) > 0 {
		f.Down = down
	}
	f.Summary = summarize(meta)
	return f
}

func summarize(meta []MetaChange) string {
	var parts []string
	for _, m := range meta {
		switch m.Op {
		case OpCreate:
			parts = append(parts, "create "+m.Collection)
		case OpDelete:
			parts = append(parts, "delete "+m.Collection)
		default:
			var what []string
			if m.After.Name != "" {
				what = append(what, "rename "+m.Before.Name+" → "+m.After.Name)
			}
			if m.After.Fields != nil || m.Before.Fields != nil {
				what = append(what, fieldsSummary(m.Before.Fields, m.After.Fields))
			}
			if m.After.Rules != nil {
				what = append(what, "rules")
			}
			if m.After.Indexes != nil || m.Before.Indexes != nil {
				what = append(what, "indexes")
			}
			if m.After.Type != "" {
				what = append(what, "type")
			}
			parts = append(parts, m.Collection+": "+strings.Join(what, ", "))
		}
	}
	if len(parts) == 0 {
		return "tanpa perubahan"
	}
	return strings.Join(parts, "; ")
}

func fieldsSummary(before, after []schema.Field) string {
	bm, am := map[string]schema.Field{}, map[string]schema.Field{}
	for _, f := range before {
		bm[f.Name] = f
	}
	for _, f := range after {
		am[f.Name] = f
	}
	var added, removed, changed []string
	for _, f := range after {
		if old, ok := bm[f.Name]; !ok {
			added = append(added, f.Name)
		} else if !jsonEqual(old, f) {
			changed = append(changed, f.Name)
		}
	}
	for _, f := range before {
		if _, ok := am[f.Name]; !ok {
			removed = append(removed, f.Name)
		}
	}
	var out []string
	if len(added) > 0 {
		out = append(out, "+"+strings.Join(added, ",+"))
	}
	if len(removed) > 0 {
		out = append(out, "-"+strings.Join(removed, ",-"))
	}
	if len(changed) > 0 {
		out = append(out, "~"+strings.Join(changed, ",~"))
	}
	if len(out) == 0 {
		return "fields"
	}
	return "fields " + strings.Join(out, " ")
}

// Render menulis isi file: header, DDL (dieksekusi apa adanya), lalu blok metadata berupa
// komentar JSON satu baris per collection (diterapkan ke _collections oleh runner migrasi).
func (f File) Render() string {
	var b strings.Builder
	b.WriteString(HeaderMarker + "\n")
	b.WriteString("-- summary: " + oneLine(f.Summary) + "\n")
	fmt.Fprintf(&b, "-- destructive: %v\n", f.Destructive)
	if len(f.DDL) > 0 {
		b.WriteString("\n")
		for _, s := range f.DDL {
			b.WriteString(strings.TrimRight(strings.TrimSpace(s), ";") + ";\n")
		}
	}
	if len(f.Down) > 0 {
		b.WriteString("\n" + DownMarker + "\n")
		for _, s := range f.Down {
			b.WriteString("-- " + oneLine(strings.TrimRight(strings.TrimSpace(s), ";")) + ";\n")
		}
	}
	if len(f.Meta) > 0 {
		b.WriteString("\n" + MetadataMarker + "\n")
		for _, m := range f.Meta {
			line, _ := json.Marshal(m)
			b.WriteString("-- " + string(line) + "\n")
		}
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug membuat nama file pendek dari perubahan, mis. "create_posts" atau "posts_fields".
func Slug(meta []MetaChange) string {
	var parts []string
	for _, m := range meta {
		switch m.Op {
		case OpCreate, OpDelete:
			parts = append(parts, m.Op+"_"+m.Collection)
		default:
			p := m.Collection
			switch {
			case m.After.Name != "":
				p = "rename_" + m.Before.Name + "_" + m.After.Name
			case m.After.Fields != nil || m.Before.Fields != nil:
				p += "_fields"
			case m.After.Rules != nil:
				p += "_rules"
			case m.After.Indexes != nil || m.Before.Indexes != nil:
				p += "_indexes"
			}
			parts = append(parts, p)
		}
	}
	s := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(strings.Join(parts, "_")), "_"), "_")
	if s == "" {
		s = "change"
	}
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "_")
	}
	return s
}

// Generator menulis file migrasi ke folder (default ./migrations).
type Generator struct {
	Dir string
	Now func() time.Time

	mu       sync.Mutex
	reserved map[string]bool
}

// Pending adalah file yang sudah diberi nama tetapi belum ditulis ke disk.
type Pending struct {
	Name    string // nama file, mis. 1767225600_create_posts.sql (juga nama di _migrations)
	Content string
}

// Migration mengembalikan bentuk Migration dari file ini (untuk dicatat di _migrations).
func (p Pending) Migration() Migration { return Migration{Name: p.Name, SQL: p.Content} }

func (g *Generator) dir() string {
	if g.Dir == "" {
		return "migrations"
	}
	return g.Dir
}

// Prepare memberi nama "<unix>_<slug>.sql" yang unik dan berurutan (tidak pernah lebih kecil
// dari file terakhir di folder) lalu merender isinya, tanpa menulis apa pun. ok=false bila
// file kosong. Pemanggil mencatat Pending di _migrations dalam transaksi perubahan, lalu
// memanggil Commit setelah COMMIT: database yang membuat file tidak akan menjalankannya lagi.
func (g *Generator) Prepare(f File) (Pending, bool) {
	if len(f.DDL) == 0 && len(f.Meta) == 0 {
		return Pending{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reserved == nil {
		g.reserved = map[string]bool{}
	}
	now := time.Now
	if g.Now != nil {
		now = g.Now
	}
	ts := now().Unix()
	if last := lastTimestamp(g.dir()); last >= ts {
		ts = last + 1
	}
	for name := range g.reserved {
		if m := tsPrefix.FindStringSubmatch(name); m != nil {
			var n int64
			if _, err := fmt.Sscan(m[1], &n); err != nil {
				continue
			}
			if n >= ts {
				ts = n + 1
			}
		}
	}
	slug := Slug(f.Meta)
	var name string
	for {
		name = fmt.Sprintf("%d_%s.sql", ts, slug)
		// Lanjut hanya bila file sudah ada; error lain (mis. folder tidak valid) dilaporkan Commit.
		if _, err := os.Stat(filepath.Join(g.dir(), name)); err != nil && !g.reserved[name] {
			break
		}
		ts++
	}
	g.reserved[name] = true
	return Pending{Name: name, Content: f.Render()}, true
}

// Commit menulis file secara atomik (tmp lalu rename) dan mengembalikan path-nya.
func (g *Generator) Commit(p Pending) (string, error) {
	defer func() {
		g.mu.Lock()
		delete(g.reserved, p.Name)
		g.mu.Unlock()
	}()
	if err := os.MkdirAll(g.dir(), 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(g.dir(), p.Name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(p.Content), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// Release membatalkan nama yang dipesan Prepare tanpa menulis file (transaksi gagal atau
// hanya pratinjau).
func (g *Generator) Release(p Pending) {
	g.mu.Lock()
	delete(g.reserved, p.Name)
	g.mu.Unlock()
}

// Directory adalah folder tujuan file migrasi.
func (g *Generator) Directory() string { return g.dir() }

// Write = Prepare + Commit, untuk file yang tidak perlu dicatat di _migrations.
func (g *Generator) Write(f File) (string, error) {
	p, ok := g.Prepare(f)
	if !ok {
		return "", nil
	}
	return g.Commit(p)
}

var tsPrefix = regexp.MustCompile(`^(\d+)_.*\.sql$`)

func lastTimestamp(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var last int64
	for _, e := range entries {
		m := tsPrefix.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		var n int64
		if _, err := fmt.Sscan(m[1], &n); err != nil {
			continue
		}
		if n > last {
			last = n
		}
	}
	return last
}
