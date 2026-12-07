package filter

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Node adalah simpul AST: And, Or, Compare, atau Public.
type Node interface{ node() }

// And / Or menggabungkan dua kondisi.
type And struct{ Left, Right Node }
type Or struct{ Left, Right Node }

// Public adalah @public (selalu benar).
type Public struct{}

// Compare membandingkan dua operand. Op salah satu dari =, !=, >, >=, <, <=, ~, !~, ?= dan
// varian "?" lainnya (cocok bila ada elemen yang memenuhi, untuk relasi/array).
type Compare struct {
	Op    string
	Left  Operand
	Right Operand
	Pos   int
}

func (And) node()     {}
func (Or) node()      {}
func (Public) node()  {}
func (Compare) node() {}

// Operand: Field, Var, atau Literal.
type Operand interface{ operand() }

// Field merujuk kolom collection; Path lebih dari satu berarti menelusuri relasi (owner.name).
type Field struct {
	Path []string
	Pos  int
}

// Var adalah variabel @request.*, @now, @todayStart, @year, @month.
// Name tanpa @, mis. "request.auth.id"; Offset untuk @now-7d.
type Var struct {
	Name   string
	Offset time.Duration
	Pos    int
}

// Literal: string, float64, bool, atau nil.
type Literal struct{ Value any }

func (Field) operand()   {}
func (Var) operand()     {}
func (Literal) operand() {}

// Variabel yang dikenal. @request.auth.*, @request.body.*, @request.query.* menerima nama apa pun.
var knownVars = map[string]bool{"now": true, "todayStart": true, "todayEnd": true, "year": true, "month": true}
var varScopes = []string{"request.auth", "request.body", "request.query"}

type parser struct {
	toks  []token
	i     int
	depth int
	conds int
}

// Parse mengurai satu kondisi. String kosong menghasilkan (nil, nil): tanpa filter.
func Parse(src string) (Node, error) {
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	n, err := p.or()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tokEOF {
		if t.kind == tokRParen {
			return nil, &SyntaxError{t.pos, "Kurung tutup ')' tanpa pasangan."}
		}
		return nil, &SyntaxError{t.pos, fmt.Sprintf("Diharapkan && atau ||, ditemukan %q.", t.val)}
	}
	return n, nil
}

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tokEOF {
		p.i++
	}
	return t
}

func (p *parser) or() (Node, error) {
	left, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.and()
		if err != nil {
			return nil, err
		}
		left = Or{left, right}
	}
	return left, nil
}

func (p *parser) and() (Node, error) {
	left, err := p.primary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.primary()
		if err != nil {
			return nil, err
		}
		left = And{left, right}
	}
	return left, nil
}

func (p *parser) primary() (Node, error) {
	t := p.peek()
	switch {
	case t.kind == tokLParen:
		p.next()
		p.depth++
		if p.depth > MaxDepth {
			return nil, &SyntaxError{t.pos, fmt.Sprintf("Kurung terlalu dalam (maks. %d).", MaxDepth)}
		}
		n, err := p.or()
		if err != nil {
			return nil, err
		}
		if c := p.next(); c.kind != tokRParen {
			return nil, &SyntaxError{c.pos, "Kurung tutup ')' kurang."}
		}
		p.depth--
		return n, nil
	case t.kind == tokVar && t.val == "@public":
		p.next()
		return Public{}, nil
	case t.kind == tokEOF:
		return nil, &SyntaxError{t.pos, "Kondisi berhenti di tengah."}
	}
	p.conds++
	if p.conds > MaxConditions {
		return nil, &SyntaxError{t.pos, fmt.Sprintf("Terlalu banyak kondisi (maks. %d).", MaxConditions)}
	}
	left, err := p.operand()
	if err != nil {
		return nil, err
	}
	op := p.next()
	if op.kind != tokOp {
		return nil, &SyntaxError{op.pos, "Diharapkan operator pembanding (=, !=, >, >=, <, <=, ~, !~, ?=)."}
	}
	right, err := p.operand()
	if err != nil {
		return nil, err
	}
	if _, ok := left.(Literal); ok {
		if _, ok := right.(Literal); ok {
			return nil, &SyntaxError{t.pos, "Minimal salah satu sisi harus field atau variabel."}
		}
	}
	return Compare{Op: op.val, Left: left, Right: right, Pos: t.pos}, nil
}

func (p *parser) operand() (Operand, error) {
	t := p.next()
	switch t.kind {
	case tokString:
		return Literal{t.val}, nil
	case tokNumber:
		f, err := strconv.ParseFloat(t.val, 64)
		if err != nil {
			return nil, &SyntaxError{t.pos, "Angka tidak valid."}
		}
		return Literal{f}, nil
	case tokIdent:
		switch t.val {
		case "true", "false":
			return Literal{t.val == "true"}, nil
		case "null":
			return Literal{nil}, nil
		}
		return Field{Path: strings.Split(t.val, "."), Pos: t.pos}, nil
	case tokVar:
		return parseVar(t)
	case tokEOF:
		return nil, &SyntaxError{t.pos, "Kondisi berhenti di tengah; nilai pembanding belum ada."}
	}
	return nil, &SyntaxError{t.pos, fmt.Sprintf("Diharapkan field, variabel, atau nilai; ditemukan %q.", t.val)}
}

var units = map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour, 'y': 365 * 24 * time.Hour}

func parseVar(t token) (Operand, error) {
	name := t.val[1:]
	var offset time.Duration
	if i := strings.IndexAny(name, "+-"); i > 0 {
		raw := name[i:]
		name = name[:i]
		n, err := strconv.Atoi(raw[1 : len(raw)-1])
		if err != nil {
			return nil, &SyntaxError{t.pos, "Offset waktu tidak valid."}
		}
		offset = time.Duration(n) * units[raw[len(raw)-1]]
		if raw[0] == '-' {
			offset = -offset
		}
		if name != "now" && name != "todayStart" && name != "todayEnd" {
			return nil, &SyntaxError{t.pos, "Offset waktu hanya untuk @now, @todayStart, @todayEnd."}
		}
	}
	if knownVars[name] {
		return Var{Name: name, Offset: offset, Pos: t.pos}, nil
	}
	for _, scope := range varScopes {
		if name == scope && scope == "request.auth" {
			// @request.auth sendiri tidak berarti apa-apa; pakai @request.auth.id.
			break
		}
		if strings.HasPrefix(name, scope+".") {
			return Var{Name: name, Pos: t.pos}, nil
		}
	}
	return nil, &SyntaxError{t.pos, fmt.Sprintf("Variabel %q tidak dikenal.", t.val)}
}

// Walk memanggil fn untuk setiap Compare di AST.
func Walk(n Node, fn func(Compare)) {
	switch v := n.(type) {
	case And:
		Walk(v.Left, fn)
		Walk(v.Right, fn)
	case Or:
		Walk(v.Left, fn)
		Walk(v.Right, fn)
	case Compare:
		fn(v)
	}
}
