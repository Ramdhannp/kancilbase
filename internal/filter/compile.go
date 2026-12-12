package filter

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// MaxTraversal membatasi kedalaman penelusuran relasi (a.b.c...).
const MaxTraversal = 6

// Resolver mencari definisi collection tujuan relasi.
type Resolver func(name string) (*schema.Collection, bool)

// Context berisi nilai variabel @request.* dan @now saat kompilasi. Nilainya masuk sebagai
// parameter SQL, tidak pernah disisipkan ke teks query.
type Context struct {
	// Auth adalah record pengguna yang login (nil = anonim). Field hidden boleh ada di sini,
	// tetapi hanya dipakai untuk perbandingan di server.
	Auth  map[string]any
	Body  map[string]any
	Query map[string]string
	Now   time.Time
}

// Options mengatur apa yang boleh dipakai. Filter dari client tidak boleh menyentuh field
// hidden; rule akses (ditulis superuser) boleh.
type Options struct {
	AllowHidden bool
	// TraversalCond (opsional) menambah syarat pada record tujuan saat filter menelusuri
	// relasi (owner.email). Dipakai untuk filter dari client: hanya record relasi yang boleh
	// dilihat pemanggil (rule view collection tujuan) yang ikut dibandingkan, sehingga filter
	// tidak bisa dipakai menebak isi collection yang tertutup. Hasil "FALSE" berarti relasi
	// itu dianggap kosong.
	TraversalCond func(target *schema.Collection, alias string, args *Args) string
}

// Args menampung parameter $1, $2, ... secara berurutan; bisa dipakai bersama potongan
// query lain dengan memulai dari Args yang sudah berisi.
type Args struct{ Values []any }

func (a *Args) add(v any) string {
	a.Values = append(a.Values, v)
	return fmt.Sprintf("$%d", len(a.Values))
}

// CompileError adalah kondisi yang sintaksnya benar tapi tidak cocok dengan skema.
type CompileError struct {
	Pos int
	Msg string
}

func (e *CompileError) Error() string { return e.Msg }

// Compile mengubah AST menjadi ekspresi WHERE berparameter untuk tabel c yang diberi alias.
// n nil menghasilkan "TRUE".
func Compile(n Node, c *schema.Collection, alias string, resolve Resolver, ctx Context, opts Options, args *Args) (string, error) {
	if n == nil {
		return "TRUE", nil
	}
	cp := &compiler{root: c, alias: alias, resolve: resolve, ctx: ctx, opts: opts, args: args}
	if cp.ctx.Now.IsZero() {
		cp.ctx.Now = time.Now()
	}
	return cp.node(n)
}

type compiler struct {
	root    *schema.Collection
	alias   string
	resolve Resolver
	ctx     Context
	opts    Options
	args    *Args
	sub     int
}

func (cp *compiler) node(n Node) (string, error) {
	switch v := n.(type) {
	case Public:
		return "TRUE", nil
	case And:
		mark := len(cp.args.Values)
		l, err := cp.node(v.Left)
		if err != nil {
			return "", err
		}
		r, err := cp.node(v.Right)
		if err != nil {
			return "", err
		}
		switch {
		case l == "FALSE" || r == "FALSE":
			cp.args.Values = cp.args.Values[:mark] // hasil konstan tidak memakai parameter
			return "FALSE", nil
		case l == "TRUE":
			return r, nil
		case r == "TRUE":
			return l, nil
		}
		return "(" + l + " AND " + r + ")", nil
	case Or:
		mark := len(cp.args.Values)
		l, err := cp.node(v.Left)
		if err != nil {
			return "", err
		}
		r, err := cp.node(v.Right)
		if err != nil {
			return "", err
		}
		switch {
		case l == "TRUE" || r == "TRUE":
			cp.args.Values = cp.args.Values[:mark]
			return "TRUE", nil
		case l == "FALSE":
			return r, nil
		case r == "FALSE":
			return l, nil
		}
		return "(" + l + " OR " + r + ")", nil
	case Compare:
		return cp.compare(v)
	}
	return "", fmt.Errorf("simpul tidak dikenal %T", n)
}

// kind adalah kategori tipe SQL operand.
type kind int

const (
	kText kind = iota
	kNumber
	kBool
	kDate
	kUUID
	kJSON
	kNull
)

var kindName = map[kind]string{kText: "teks", kNumber: "angka", kBool: "boolean", kDate: "tanggal", kUUID: "id", kJSON: "json", kNull: "null"}

func fieldKind(f schema.Field) kind {
	if f.Name == "id" {
		return kUUID
	}
	switch f.Type {
	case schema.FieldNumber:
		return kNumber
	case schema.FieldBool:
		return kBool
	case schema.FieldDate:
		return kDate
	case schema.FieldRelation:
		return kUUID
	case schema.FieldJSON:
		return kJSON
	}
	return kText
}

// side adalah operand yang sudah diterjemahkan: kolom SQL, atau nilai yang diketahui saat kompilasi.
type side struct {
	sql   string // ekspresi kolom; kosong bila nilai konstan
	kind  kind
	value any  // nilai konstan (literal atau variabel)
	known bool // true bila value terisi (bukan kolom)
}

func (cp *compiler) operand(o Operand) (side, error) {
	switch v := o.(type) {
	case Literal:
		return side{value: v.Value, known: true, kind: literalKind(v.Value)}, nil
	case Var:
		val, err := cp.varValue(v)
		if err != nil {
			return side{}, err
		}
		return side{value: val, known: true, kind: literalKind(val)}, nil
	case Field:
		return cp.field(v)
	}
	return side{}, fmt.Errorf("operand tidak dikenal %T", o)
}

func literalKind(v any) kind {
	switch v.(type) {
	case nil:
		return kNull
	case float64, int, int64:
		return kNumber
	case bool:
		return kBool
	case time.Time:
		return kDate
	}
	return kText
}

func (cp *compiler) varValue(v Var) (any, error) {
	now := cp.ctx.Now.UTC()
	switch v.Name {
	case "now":
		return now.Add(v.Offset), nil
	case "todayStart":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(v.Offset), nil
	case "todayEnd":
		return time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 999999999, time.UTC).Add(v.Offset), nil
	case "year":
		return float64(now.Year()), nil
	case "month":
		return float64(now.Month()), nil
	}
	parts := strings.SplitN(v.Name, ".", 3) // request, scope, field
	if len(parts) < 3 {
		return nil, &CompileError{v.Pos, fmt.Sprintf("Variabel @%s tidak lengkap.", v.Name)}
	}
	key := parts[2]
	if strings.Contains(key, ".") {
		return nil, &CompileError{v.Pos, fmt.Sprintf("@%s: penelusuran relasi di variabel belum didukung.", v.Name)}
	}
	switch parts[1] {
	case "auth":
		if cp.ctx.Auth == nil {
			// Anonim: semua @request.auth.* bernilai string kosong (PRD 2.3).
			return "", nil
		}
		return normalize(cp.ctx.Auth[key]), nil
	case "body":
		return normalize(cp.ctx.Body[key]), nil
	case "query":
		if val, ok := cp.ctx.Query[key]; ok {
			return val, nil
		}
		return nil, nil
	}
	return nil, &CompileError{v.Pos, fmt.Sprintf("Variabel @%s tidak dikenal.", v.Name)}
}

func normalize(v any) any {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case float32:
		return float64(x)
	case []byte:
		return string(x)
	}
	return v
}

// field menerjemahkan path field menjadi ekspresi SQL; relasi ditelusuri lewat subquery
// berkorelasi sehingga tidak ada JOIN yang menggandakan baris.
func (cp *compiler) field(f Field) (side, error) {
	if len(f.Path) > MaxTraversal+1 {
		return side{}, &CompileError{f.Pos, fmt.Sprintf("Penelusuran relasi maksimal %d tingkat.", MaxTraversal)}
	}
	col := cp.root
	alias := cp.alias
	var wrap []string // subquery dari luar ke dalam
	for i, name := range f.Path {
		def, ok := findField(col, name)
		if !ok {
			return side{}, &CompileError{f.Pos, fmt.Sprintf("Field “%s” tidak ada di %s.", name, col.Name)}
		}
		if def.Hidden && !cp.opts.AllowHidden {
			return side{}, &CompileError{f.Pos, fmt.Sprintf("Field “%s” tidak bisa dipakai di filter.", name)}
		}
		if def.Multi() {
			return side{}, &CompileError{f.Pos, fmt.Sprintf("Field “%s” menyimpan banyak berkas (maxFiles > 1) dan tidak bisa dipakai di filter.", name)}
		}
		ref := alias + "." + schema.Ident(name)
		if i == len(f.Path)-1 {
			expr := ref
			for j := len(wrap) - 1; j >= 0; j-- {
				expr = fmt.Sprintf(wrap[j], expr)
			}
			return side{sql: expr, kind: fieldKind(def)}, nil
		}
		if def.Type != schema.FieldRelation {
			return side{}, &CompileError{f.Pos, fmt.Sprintf("“%s” bukan relation, tidak bisa ditelusuri.", name)}
		}
		target, ok := cp.resolve(def.RelationTo)
		if !ok {
			return side{}, &CompileError{f.Pos, fmt.Sprintf("Collection relasi “%s” tidak ditemukan.", def.RelationTo)}
		}
		cp.sub++
		// Alias diturunkan dari alias induk agar subquery bertingkat (mis. rule view tujuan
		// yang punya traversal sendiri) tidak pernah memakai nama yang sama.
		next := fmt.Sprintf("%s_r%d", cp.alias, cp.sub)
		// %%s akan diisi ekspresi bagian dalam.
		where := next + "." + schema.Ident("id") + " = " + ref
		if cp.opts.TraversalCond != nil {
			if cond := cp.opts.TraversalCond(target, next, cp.args); cond != "TRUE" {
				where += " AND " + strings.ReplaceAll(cond, "%", "%%")
			}
		}
		wrap = append(wrap, "(SELECT %s FROM "+schema.Ident(target.Name)+" "+next+" WHERE "+where+")")
		col, alias = target, next
	}
	return side{}, &CompileError{f.Pos, "Field kosong."}
}

func findField(c *schema.Collection, name string) (schema.Field, bool) {
	for _, f := range c.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return schema.Field{}, false
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}$`)

var dateLayouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"}

func parseDate(s string) (time.Time, bool) {
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// coerce menyesuaikan nilai konstan dengan tipe kolom pembandingnya.
// ok=false berarti nilai tidak mungkin cocok (mis. teks bukan UUID untuk kolom id).
func coerce(k kind, v any, pos int) (any, bool, error) {
	if v == nil {
		return nil, true, nil
	}
	switch k {
	case kNumber:
		switch x := v.(type) {
		case float64:
			return x, true, nil
		case string:
			var f float64
			if _, err := fmt.Sscan(x, &f); err == nil {
				return f, true, nil
			}
			if x == "" {
				return nil, true, nil
			}
		}
		return nil, false, &CompileError{pos, fmt.Sprintf("Nilai %v harus berupa angka.", v)}
	case kBool:
		if b, ok := v.(bool); ok {
			return b, true, nil
		}
		if v == "" {
			return nil, true, nil
		}
		return nil, false, &CompileError{pos, fmt.Sprintf("Nilai %v harus true atau false.", v)}
	case kDate:
		switch x := v.(type) {
		case time.Time:
			return x, true, nil
		case string:
			if x == "" {
				return nil, true, nil
			}
			if t, ok := parseDate(x); ok {
				return t, true, nil
			}
		}
		return nil, false, &CompileError{pos, fmt.Sprintf("Nilai %v bukan tanggal yang valid (contoh: 2026-01-31 atau 2026-01-31T08:00:00Z).", v)}
	case kUUID:
		s, isStr := v.(string)
		if !isStr {
			return nil, false, &CompileError{pos, fmt.Sprintf("Nilai %v harus berupa id (teks).", v)}
		}
		if s == "" {
			return nil, true, nil
		}
		if !uuidPattern.MatchString(s) {
			return nil, false, nil // id yang tidak valid tidak cocok dengan baris mana pun
		}
		return s, true, nil
	case kText, kJSON:
		switch x := v.(type) {
		case string:
			return x, true, nil
		case time.Time:
			return x.UTC().Format(time.RFC3339Nano), true, nil
		}
		return fmt.Sprint(v), true, nil
	}
	return v, true, nil
}

func cast(k kind) string {
	switch k {
	case kNumber:
		return "::double precision"
	case kBool:
		return "::boolean"
	case kDate:
		return "::timestamptz"
	case kUUID:
		return "::uuid"
	}
	return "::text"
}

// anonAuthCompare: pemanggil anonim membandingkan @request.auth.* dengan field atau variabel lain
// (mis. owner = @request.auth.id, @request.auth.id = @request.body.owner). Walau @request.auth.*
// bernilai "" untuk anonim (PRD 2.3), perbandingan seperti ini tidak boleh cocok dengan nilai kosong;
// tanpa aturan ini rule "owner = @request.auth.id" meloloskan anonim ke semua record tanpa pemilik.
// Hasilnya tetap: operator positif (=, ~, >, ... dan varian ?) salah, negatif (!=, !~) benar.
// Perbandingan dengan literal (@request.auth.id != "", @request.auth.role = "admin") tidak berubah.
// Dipakai compiler SQL dan evaluator memori supaya hasil keduanya identik.
func anonAuthCompare(c Compare, ctx Context) (result, fixed bool) {
	if ctx.Auth != nil {
		return false, false
	}
	isAuth := func(o Operand) bool {
		v, ok := o.(Var)
		return ok && strings.HasPrefix(v.Name, "request.auth.")
	}
	// Sisi lain literal atau sesama @request.auth.* → tetap dihitung sebagai konstanta.
	_, lLit := c.Left.(Literal)
	_, rLit := c.Right.(Literal)
	if isAuth(c.Left) == isAuth(c.Right) || (isAuth(c.Left) && rLit) || (isAuth(c.Right) && lLit) {
		return false, false
	}
	op := strings.TrimPrefix(c.Op, "?")
	return op == "!=" || op == "!~", true
}

var opSQL = map[string]string{"=": "=", "!=": "<>", ">": ">", ">=": ">=", "<": "<", "<=": "<="}

func (cp *compiler) compare(c Compare) (string, error) {
	op := c.Op
	anyOp := strings.HasPrefix(op, "?")
	if anyOp {
		op = op[1:]
	}
	l, err := cp.operand(c.Left)
	if err != nil {
		return "", err
	}
	r, err := cp.operand(c.Right)
	if err != nil {
		return "", err
	}

	if res, fixed := anonAuthCompare(c, cp.ctx); fixed {
		return boolSQL(res), nil
	}
	// Kedua sisi diketahui (mis. @request.auth.id != ""): hasil dihitung sekarang.
	if l.known && r.known {
		return boolSQL(evalConst(op, l.value, r.value)), nil
	}
	// Nilai konstan selalu di kanan.
	if l.known {
		l, r = r, l
		op = flip(op)
	}

	colKind := l.kind
	if anyOp && colKind == kJSON && r.known {
		return cp.anyJSON(op, l.sql, r.value, c.Pos)
	}
	if colKind == kJSON && op != "=" && op != "!=" && op != "~" && op != "!~" {
		return "", &CompileError{c.Pos, "Field json hanya mendukung =, !=, ~, !~ dan varian ?."}
	}

	if op == "~" || op == "!~" {
		if colKind != kText && colKind != kJSON {
			return "", &CompileError{c.Pos, fmt.Sprintf("Operator %s hanya untuk teks.", c.Op)}
		}
		var pattern string
		if r.known {
			s, _, _ := coerce(kText, r.value, c.Pos)
			str, _ := s.(string)
			pattern = cp.args.add("%" + escapeLike(str) + "%")
		} else {
			pattern = "('%' || " + r.sql + "::text || '%')"
		}
		expr := l.sql + "::text ILIKE " + pattern + ` ESCAPE '\'`
		if op == "!~" {
			return "(" + l.sql + " IS NULL OR NOT (" + expr + "))", nil
		}
		return "(" + expr + ")", nil
	}

	sqlOp, ok := opSQL[op]
	if !ok {
		return "", &CompileError{c.Pos, fmt.Sprintf("Operator %s tidak dikenal.", c.Op)}
	}
	if !r.known { // kolom vs kolom
		if l.kind != r.kind && !(l.kind == kText && r.kind == kText) {
			return "", &CompileError{c.Pos, fmt.Sprintf("Tidak bisa membandingkan %s dengan %s.", kindName[l.kind], kindName[r.kind])}
		}
		switch op {
		case "=":
			return "(" + l.sql + " IS NOT DISTINCT FROM " + r.sql + ")", nil
		case "!=":
			return "(" + l.sql + " IS DISTINCT FROM " + r.sql + ")", nil
		}
		return "(" + l.sql + " " + sqlOp + " " + r.sql + ")", nil
	}

	if colKind == kBool || colKind == kUUID || colKind == kJSON {
		if op != "=" && op != "!=" {
			return "", &CompileError{c.Pos, fmt.Sprintf("Operator %s tidak berlaku untuk %s.", c.Op, kindName[colKind])}
		}
	}
	val, possible, err := coerce(colKind, r.value, c.Pos)
	if err != nil {
		return "", err
	}
	if !possible {
		// Contoh: id = 'bukan-uuid' tidak cocok dengan baris mana pun.
		return boolSQL(op == "!="), nil
	}
	emptyText := colKind == kText && val == ""
	switch {
	case val == nil || emptyText:
		// null dan "" dianggap sama: field kosong.
		empty := "(" + l.sql + " IS NULL"
		if colKind == kText {
			empty += " OR " + l.sql + " = ''"
		}
		empty += ")"
		switch op {
		case "=":
			return empty, nil
		case "!=":
			return "(NOT " + empty + ")", nil
		}
		return "FALSE", nil // >, < terhadap kosong tidak pernah benar
	case colKind == kJSON:
		p := cp.args.add(val)
		if op == "=" {
			return "(" + l.sql + "::text = " + p + ")", nil
		}
		return "(" + l.sql + " IS NULL OR " + l.sql + "::text <> " + p + ")", nil
	}
	p := cp.args.add(val) + cast(colKind)
	if op == "!=" {
		return "(" + l.sql + " IS NULL OR " + l.sql + " <> " + p + ")", nil
	}
	return "(" + l.sql + " " + sqlOp + " " + p + ")", nil
}

// anyJSON: field json berisi array, cocok bila ada elemen yang memenuhi.
func (cp *compiler) anyJSON(op, col string, v any, pos int) (string, error) {
	elem := "e.value"
	var cond string
	switch op {
	case "~", "!~":
		s, _, _ := coerce(kText, v, pos)
		str, _ := s.(string)
		p := cp.args.add("%" + escapeLike(str) + "%")
		cond = elem + " ILIKE " + p + ` ESCAPE '\'`
		if op == "!~" {
			cond = "NOT (" + cond + ")"
		}
	default:
		sqlOp, ok := opSQL[op]
		if !ok {
			return "", &CompileError{pos, "Operator tidak dikenal."}
		}
		if f, isNum := v.(float64); isNum {
			// hanya elemen numerik yang dibandingkan sebagai angka (CASE menjamin urutan evaluasi)
			cond = "(CASE WHEN " + elem + " ~ '^-?[0-9]+(\\.[0-9]+)?([eE][-+]?[0-9]+)?$' THEN " + elem + "::double precision " + sqlOp + " " + cp.args.add(f) + " ELSE FALSE END)"
		} else {
			s, _, _ := coerce(kText, v, pos)
			cond = elem + " " + sqlOp + " " + cp.args.add(s)
		}
	}
	return "(jsonb_typeof(" + col + ") = 'array' AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(" + col + ") e WHERE " + cond + "))", nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func boolSQL(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func flip(op string) string {
	switch op {
	case ">":
		return "<"
	case "<":
		return ">"
	case ">=":
		return "<="
	case "<=":
		return ">="
	}
	return op // =, !=, ~ tetap (~ dengan konstan di kiri jarang; dianggap simetris)
}

// text: null dianggap string kosong.
func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func isEmpty(v any) bool { return v == nil || v == "" }

// evalConst menilai perbandingan dua nilai yang sudah diketahui (null dan "" setara).
func evalConst(op string, a, b any) bool {
	a, b = normalize(a), normalize(b)
	eq := (isEmpty(a) && isEmpty(b)) || (!isEmpty(a) && !isEmpty(b) && fmt.Sprint(a) == fmt.Sprint(b))
	switch op {
	case "=":
		return eq
	case "!=":
		return !eq
	case "~":
		return strings.Contains(strings.ToLower(text(a)), strings.ToLower(text(b)))
	case "!~":
		return !strings.Contains(strings.ToLower(text(a)), strings.ToLower(text(b)))
	}
	if isEmpty(a) || isEmpty(b) {
		return false
	}
	fa, aNum := a.(float64)
	fb, bNum := b.(float64)
	var c int
	switch {
	case aNum && bNum:
		c = cmpFloat(fa, fb)
	default:
		ta, aT := a.(time.Time)
		tb, bT := b.(time.Time)
		if aT && bT {
			c = ta.Compare(tb)
		} else {
			c = strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
		}
	}
	switch op {
	case ">":
		return c > 0
	case ">=":
		return c >= 0
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	}
	return false
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
