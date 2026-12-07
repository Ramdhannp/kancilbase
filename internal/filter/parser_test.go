package filter

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		src  string
		want Node
	}{
		{`status = 'published'`, Compare{Op: "=", Left: Field{Path: []string{"status"}}, Right: Literal{"published"}}},
		{`views >= 10`, Compare{Op: ">=", Left: Field{Path: []string{"views"}}, Right: Literal{10.0}}},
		{`featured != true`, Compare{Op: "!=", Left: Field{Path: []string{"featured"}}, Right: Literal{true}}},
		{`category = null`, Compare{Op: "=", Left: Field{Path: []string{"category"}}, Right: Literal{nil}}},
		{`title ~ "kan\"cil"`, Compare{Op: "~", Left: Field{Path: []string{"title"}}, Right: Literal{`kan"cil`}}},
		{`owner.name !~ 'x'`, Compare{Op: "!~", Left: Field{Path: []string{"owner", "name"}}, Right: Literal{"x"}}},
		{`tags ?= 'go'`, Compare{Op: "?=", Left: Field{Path: []string{"tags"}}, Right: Literal{"go"}}},
		{`@request.auth.id = owner`, Compare{Op: "=", Left: Var{Name: "request.auth.id"}, Right: Field{Path: []string{"owner"}}}},
		{`created_at >= @now-7d`, Compare{Op: ">=", Left: Field{Path: []string{"created_at"}}, Right: Var{Name: "now", Offset: -7 * 24 * time.Hour}}},
		{`@public`, Public{}},
		{`a = 1 && b = 2 || c = 3`, Or{
			And{Compare{Op: "=", Left: Field{Path: []string{"a"}}, Right: Literal{1.0}}, Compare{Op: "=", Left: Field{Path: []string{"b"}}, Right: Literal{2.0}}},
			Compare{Op: "=", Left: Field{Path: []string{"c"}}, Right: Literal{3.0}},
		}},
		{`a = 1 && (b = 2 || c = 3)`, And{
			Compare{Op: "=", Left: Field{Path: []string{"a"}}, Right: Literal{1.0}},
			Or{Compare{Op: "=", Left: Field{Path: []string{"b"}}, Right: Literal{2.0}}, Compare{Op: "=", Left: Field{Path: []string{"c"}}, Right: Literal{3.0}}},
		}},
		{`total > -1.5`, Compare{Op: ">", Left: Field{Path: []string{"total"}}, Right: Literal{-1.5}}},
		{`@request.body.title != ""`, Compare{Op: "!=", Left: Var{Name: "request.body.title"}, Right: Literal{""}}},
	}
	for _, c := range cases {
		got, err := Parse(c.src)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		if !reflect.DeepEqual(stripPos(got), c.want) {
			t.Errorf("%s:\n got %#v\nwant %#v", c.src, stripPos(got), c.want)
		}
	}
}

// stripPos membuang posisi supaya perbandingan fokus pada struktur.
func stripPos(n Node) Node {
	op := func(o Operand) Operand {
		switch v := o.(type) {
		case Field:
			v.Pos = 0
			return v
		case Var:
			v.Pos = 0
			return v
		}
		return o
	}
	switch v := n.(type) {
	case And:
		return And{stripPos(v.Left), stripPos(v.Right)}
	case Or:
		return Or{stripPos(v.Left), stripPos(v.Right)}
	case Compare:
		return Compare{Op: v.Op, Left: op(v.Left), Right: op(v.Right)}
	}
	return n
}

func TestParseEmpty(t *testing.T) {
	n, err := Parse("   ")
	if n != nil || err != nil {
		t.Fatalf("empty: %v %v", n, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		`status =`:                "berhenti di tengah",
		`status 'x'`:              "operator pembanding",
		`(a = 1`:                  "Kurung tutup",
		`a = 1)`:                  "tanpa pasangan",
		`a = 'x`:                  "kutip tidak ditutup",
		`a = 1 b = 2`:             "&& atau ||",
		`1 = 1`:                   "salah satu sisi",
		`@foo = 1`:                "tidak dikenal",
		`@request.auth = 1`:       "tidak dikenal",
		`a = 1 &&`:                "berhenti di tengah",
		`a # 1`:                   "tidak dikenal",
		`@request.auth.id-7d = x`: "Offset waktu hanya",
	}
	for src, want := range cases {
		_, err := Parse(src)
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("%s: want SyntaxError, got %v", src, err)
			continue
		}
		if !strings.Contains(se.Msg, want) {
			t.Errorf("%s: %q tidak memuat %q", src, se.Msg, want)
		}
	}
}

func TestParseLimits(t *testing.T) {
	if _, err := Parse(strings.Repeat("(", MaxDepth+1) + "a = 1" + strings.Repeat(")", MaxDepth+1)); err == nil {
		t.Error("depth limit not enforced")
	}
	parts := make([]string, MaxConditions+1)
	for i := range parts {
		parts[i] = "a = 1"
	}
	if _, err := Parse(strings.Join(parts, " && ")); err == nil {
		t.Error("condition limit not enforced")
	}
	if _, err := Parse("a = '" + strings.Repeat("x", MaxLength) + "'"); err == nil {
		t.Error("length limit not enforced")
	}
}

func TestErrorPosition(t *testing.T) {
	_, err := Parse(`status = 'x' && views >`)
	var se *SyntaxError
	if !errors.As(err, &se) || se.Pos != len(`status = 'x' && views >`) {
		t.Fatalf("pos: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{`a = 1`, `(a = 'x' && b != "y") || c ~ 'z'`, `@request.auth.id = owner`, `created >= @now-7d`, `@public`, `a ?= 1`, `((`, `'`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		n, err := Parse(src) // tidak boleh panic
		if err == nil && n == nil && strings.TrimSpace(src) != "" {
			t.Fatalf("nil node without error for %q", src)
		}
	})
}
