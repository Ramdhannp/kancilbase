package filter

import (
	"errors"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// ErrUnsupported rule memakai sesuatu yang tidak dihitung di memori; pemanggil harus memakai
// compiler SQL (Compile) sebagai gantinya.
var ErrUnsupported = errors.New("filter: tidak bisa dievaluasi di memori")

// Eval menilai AST terhadap snapshot record di memori, dengan semantik yang SAMA dengan Compile
// (dijaga oleh differential test). Cakupan: field langsung (tanpa penelusuran relasi), field
// non-json yang tidak hidden, operator = != > >= < <= ~ !~, literal dan variabel @request.* / @now.
// Di luar itu (relasi, json, varian ?, field hidden, urutan teks yang bergantung collation
// database, kolom ~ kolom) hasilnya ErrUnsupported.
//
// rec berbentuk seperti hasil JSON record: tanggal berupa string RFC 3339, angka float64.
func Eval(n Node, c *schema.Collection, rec map[string]any, ctx Context) (bool, error) {
	if n == nil {
		return true, nil
	}
	if ctx.Now.IsZero() {
		ctx.Now = time.Now()
	}
	ev := &evaluator{c: c, rec: rec, cp: &compiler{root: c, ctx: ctx}}
	// Periksa dukungan untuk seluruh pohon dulu: hasil parsial (mis. OR yang sudah benar di kiri)
	// tidak boleh menyembunyikan bagian yang tidak didukung — compiler SQL tetap memeriksanya.
	if err := ev.check(n); err != nil {
		return false, err
	}
	return ev.node(n)
}

type evaluator struct {
	c   *schema.Collection
	rec map[string]any
	cp  *compiler
}

func (ev *evaluator) check(n Node) error {
	switch v := n.(type) {
	case And:
		if err := ev.check(v.Left); err != nil {
			return err
		}
		return ev.check(v.Right)
	case Or:
		if err := ev.check(v.Left); err != nil {
			return err
		}
		return ev.check(v.Right)
	case Compare:
		_, err := ev.compare(v)
		return err
	case Public:
		return nil
	}
	return ErrUnsupported
}

func (ev *evaluator) node(n Node) (bool, error) {
	switch v := n.(type) {
	case Public:
		return true, nil
	case And:
		l, err := ev.node(v.Left)
		if err != nil || !l {
			return false, err
		}
		return ev.node(v.Right)
	case Or:
		l, err := ev.node(v.Left)
		if err != nil || l {
			return l, err
		}
		return ev.node(v.Right)
	case Compare:
		return ev.compare(v)
	}
	return false, ErrUnsupported
}

// operand di memori: nilai konstan, atau nilai field dari snapshot beserta jenisnya.
type memSide struct {
	value any
	kind  kind
	known bool // konstan (literal/variabel), bukan field
}

func (ev *evaluator) operand(o Operand) (memSide, error) {
	switch v := o.(type) {
	case Literal:
		return memSide{value: v.Value, known: true, kind: literalKind(v.Value)}, nil
	case Var:
		val, err := ev.cp.varValue(v)
		if err != nil {
			return memSide{}, ErrUnsupported
		}
		return memSide{value: val, known: true, kind: literalKind(val)}, nil
	case Field:
		if len(v.Path) != 1 {
			return memSide{}, ErrUnsupported // penelusuran relasi → SQL
		}
		def, ok := findField(ev.c, v.Path[0])
		if !ok || def.Hidden || def.Multi() {
			return memSide{}, ErrUnsupported // field hidden tidak ada di snapshot; berkas banyak tidak bisa difilter
		}
		k := fieldKind(def)
		if k == kJSON {
			return memSide{}, ErrUnsupported
		}
		val, err := fieldValue(k, ev.rec[def.Name])
		if err != nil {
			return memSide{}, err
		}
		return memSide{value: val, kind: k}, nil
	}
	return memSide{}, ErrUnsupported
}

// fieldValue menormalkan nilai snapshot ke tipe pembanding (nil = NULL di database).
func fieldValue(k kind, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch k {
	case kNumber:
		switch x := normalize(v).(type) {
		case float64:
			return x, nil
		}
	case kBool:
		if b, ok := v.(bool); ok {
			return b, nil
		}
	case kDate:
		switch x := v.(type) {
		case time.Time:
			return x, nil
		case string:
			if t, ok := parseDate(x); ok {
				return t, nil
			}
		}
	case kUUID:
		if s, ok := v.(string); ok && uuidPattern.MatchString(s) {
			return uuidKey(s), nil
		}
	case kText:
		if s, ok := v.(string); ok {
			return s, nil
		}
	}
	return nil, ErrUnsupported // bentuk tak terduga: biar SQL yang menilai
}

func uuidKey(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }

func (ev *evaluator) compare(c Compare) (bool, error) {
	op := c.Op
	if strings.HasPrefix(op, "?") {
		return false, ErrUnsupported
	}
	if res, fixed := anonAuthCompare(c, ev.cp.ctx); fixed {
		return res, nil
	}
	l, err := ev.operand(c.Left)
	if err != nil {
		return false, err
	}
	r, err := ev.operand(c.Right)
	if err != nil {
		return false, err
	}
	if l.known && r.known {
		return evalConst(op, l.value, r.value), nil
	}
	if l.known {
		l, r = r, l
		op = flip(op)
	}
	colKind := l.kind

	if op == "~" || op == "!~" {
		if colKind != kText || !r.known {
			return false, ErrUnsupported // kolom ~ kolom: pola SQL tidak di-escape
		}
		s, _, _ := coerce(kText, r.value, c.Pos)
		pat, _ := s.(string)
		col, _ := l.value.(string)
		isNull := l.value == nil
		match := !isNull && strings.Contains(strings.ToLower(col), strings.ToLower(pat))
		if op == "~" {
			return match, nil
		}
		return isNull || !match, nil
	}
	if _, ok := opSQL[op]; !ok {
		return false, ErrUnsupported
	}

	if !r.known { // kolom vs kolom: IS [NOT] DISTINCT FROM untuk = / != ("" dan NULL berbeda)
		if l.kind != r.kind {
			return false, ErrUnsupported
		}
		switch op {
		case "=":
			return distinctEqual(l.value, r.value), nil
		case "!=":
			return !distinctEqual(l.value, r.value), nil
		}
		if l.value == nil || r.value == nil || colKind == kText || colKind == kBool || colKind == kUUID {
			// NULL → tidak diketahui (= tidak lolos); urutan teks bergantung collation → SQL.
			if l.value == nil || r.value == nil {
				return false, nil
			}
			return false, ErrUnsupported
		}
		return ordered(op, compareValues(l.value, r.value)), nil
	}

	if (colKind == kBool || colKind == kUUID) && op != "=" && op != "!=" {
		return false, ErrUnsupported // compiler SQL menolak; biar jalur yang sama melapor
	}
	val, possible, err := coerce(colKind, r.value, c.Pos)
	if err != nil {
		return false, ErrUnsupported
	}
	if !possible {
		return op == "!=", nil
	}
	if colKind == kUUID && val != nil {
		val = uuidKey(val.(string))
	}
	if t, ok := val.(time.Time); ok {
		val = t.Truncate(time.Microsecond) // presisi timestamptz, sama seperti saat dikirim pgx
	}
	if val == nil || (colKind == kText && val == "") {
		empty := l.value == nil || (colKind == kText && l.value == "")
		switch op {
		case "=":
			return empty, nil
		case "!=":
			return !empty, nil
		}
		return false, nil
	}
	if colKind == kText && op != "=" && op != "!=" {
		return false, ErrUnsupported // urutan teks mengikuti collation database
	}
	if l.value == nil {
		return op == "!=", nil // SQL: col IS NULL OR col <> v
	}
	cmp := compareValues(l.value, val)
	switch op {
	case "=":
		return cmp == 0, nil
	case "!=":
		return cmp != 0, nil
	}
	return ordered(op, cmp), nil
}

func distinctEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return compareValues(a, b) == 0
}

// compareValues membandingkan dua nilai berjenis sama (angka, tanggal, bool, teks/uuid).
func compareValues(a, b any) int {
	switch x := a.(type) {
	case float64:
		return cmpFloat(x, b.(float64))
	case time.Time:
		return x.Compare(b.(time.Time))
	case bool:
		y := b.(bool)
		switch {
		case x == y:
			return 0
		case !x:
			return -1
		}
		return 1
	case string:
		return strings.Compare(x, b.(string))
	}
	return 2 // tidak sebanding: tidak sama dan tidak berurutan
}

func ordered(op string, c int) bool {
	if c == 2 {
		return false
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
