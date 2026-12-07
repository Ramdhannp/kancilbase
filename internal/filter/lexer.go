// Package filter mengurai kondisi berformat rule KancilBase (PRD 2.3), dipakai untuk
// parameter ?filter= dan untuk rule akses. Hasilnya AST yang nanti dikompilasi ke SQL berparameter.
package filter

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Batas supaya input jahat tidak menghabiskan CPU/memori.
const (
	MaxLength     = 4096
	MaxDepth      = 32
	MaxConditions = 64
)

// SyntaxError menunjuk posisi (byte, mulai 0) tempat kesalahan ditemukan.
type SyntaxError struct {
	Pos int
	Msg string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("%s (posisi %d)", e.Msg, e.Pos+1) }

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIdent
	tokVar
	tokString
	tokNumber
	tokOp
	tokAnd
	tokOr
	tokLParen
	tokRParen
)

type token struct {
	kind tokenKind
	val  string
	pos  int
}

// Operator pembanding, urut dari yang terpanjang supaya "!=" tidak terbaca "!".
var compareOps = []string{"?!=", "?>=", "?<=", "?!~", "!=", ">=", "<=", "!~", "?=", "?>", "?<", "?~", "=", ">", "<", "~"}

func lex(src string) ([]token, error) {
	if len(src) > MaxLength {
		return nil, &SyntaxError{MaxLength, fmt.Sprintf("Filter terlalu panjang (maks. %d karakter).", MaxLength)}
	}
	var out []token
	i := 0
	for i < len(src) {
		r, size := utf8.DecodeRuneInString(src[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case r == '(':
			out = append(out, token{tokLParen, "(", i})
			i++
		case r == ')':
			out = append(out, token{tokRParen, ")", i})
			i++
		case strings.HasPrefix(src[i:], "&&"):
			out = append(out, token{tokAnd, "&&", i})
			i += 2
		case strings.HasPrefix(src[i:], "||"):
			out = append(out, token{tokOr, "||", i})
			i += 2
		case r == '"' || r == '\'':
			s, n, err := lexString(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, token{tokString, s, i})
			i += n
		case r == '-' || (r >= '0' && r <= '9'):
			n := lexNumber(src[i:])
			if n == 0 {
				return nil, &SyntaxError{i, "Angka tidak valid."}
			}
			out = append(out, token{tokNumber, src[i : i+n], i})
			i += n
		case r == '@' || r == '_' || unicode.IsLetter(r):
			n := lexIdent(src[i:])
			if n == 0 || (r == '@' && n == 1) {
				return nil, &SyntaxError{i, "Nama variabel tidak valid."}
			}
			kind := tokIdent
			if r == '@' {
				kind = tokVar
			}
			out = append(out, token{kind, src[i : i+n], i})
			i += n
		default:
			op := ""
			for _, o := range compareOps {
				if strings.HasPrefix(src[i:], o) {
					op = o
					break
				}
			}
			if op == "" {
				return nil, &SyntaxError{i, fmt.Sprintf("Karakter %q tidak dikenal.", r)}
			}
			out = append(out, token{tokOp, op, i})
			i += len(op)
		}
	}
	return append(out, token{tokEOF, "", len(src)}), nil
}

// lexString membaca '...' atau "..." dengan escape \' \" \\.
func lexString(src string, start int) (string, int, error) {
	quote := src[start]
	var b strings.Builder
	for i := start + 1; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\\' && i+1 < len(src):
			i++
			b.WriteByte(src[i])
		case c == quote:
			return b.String(), i - start + 1, nil
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, &SyntaxError{start, "Tanda kutip tidak ditutup."}
}

func lexNumber(s string) int {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	return i
}

// lexIdent membaca nama[.nama...] dengan @ di depan untuk variabel, plus offset waktu
// opsional pada variabel tanggal (@now-7d).
func lexIdent(s string) int {
	i := 0
	if s[0] == '@' {
		i = 1
	}
	part := func() bool {
		start := i
		for i < len(s) {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == '_' || unicode.IsLetter(r) || (i > start && unicode.IsDigit(r)) {
				i += size
				continue
			}
			break
		}
		return i > start
	}
	if !part() {
		return 0
	}
	for i < len(s) && s[i] == '.' {
		i++
		if !part() {
			return i - 1
		}
	}
	// Offset tanggal: @now-7d, @todayStart+1h.
	if s[0] == '@' && i < len(s) && (s[i] == '-' || s[i] == '+') {
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(s) && strings.IndexByte("smhdwy", s[j]) >= 0 {
			return j + 1
		}
	}
	return i
}
