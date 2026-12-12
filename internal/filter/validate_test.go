package filter

import (
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func TestValidateRule(t *testing.T) {
	cases := []struct {
		src, op string
		valid   bool
		errPos  int
		warn    string // potongan pesan peringatan yang diharapkan ("" = tanpa peringatan)
	}{
		{"", "list", true, 0, ""},
		{"@public", "list", true, 0, ""},
		{`owner = @request.auth.id`, "view", true, 0, ""},
		{`@request.auth.id != "" && @request.body.title != ""`, "create", true, 0, ""},
		{`views > `, "list", false, 8, ""},
		{`nope = 1`, "list", false, 0, ""},
		{`owner.nope = 1`, "list", false, 0, ""},
		{`views = "x"`, "list", false, 0, ""},
		{`@request.body.title != ""`, "list", true, 0, "selalu kosong pada operasi list"},
		{`@request.body.judul != ""`, "update", true, 0, "tidak ada di posts"},
		{`@request.auth.role = "admin"`, "view", true, 0, "tidak ada di users"},
		{`@request.auth.id = "" && @request.auth.id != ""`, "view", true, 0, "tidak pernah lolos"},
		{`@request.auth.id = @request.auth.id`, "view", true, 0, "selalu lolos"},
		{`views > 1 || @request.auth.id = @request.auth.id`, "view", true, 0, "selalu lolos"},
	}
	for _, c := range cases {
		got := ValidateRule(c.src, postsCol, resolveTest, RuleOptions{Op: c.op, AuthCollection: usersCol})
		if got.Valid != c.valid {
			t.Errorf("%q: valid=%v want %v (%+v)", c.src, got.Valid, c.valid, got.Error)
			continue
		}
		if !c.valid {
			if got.Error == nil || got.Error.Message == "" {
				t.Errorf("%q: missing error", c.src)
			} else if c.errPos != 0 && got.Error.Pos != c.errPos {
				t.Errorf("%q: error pos %d want %d", c.src, got.Error.Pos, c.errPos)
			}
			continue
		}
		joined := ""
		for _, w := range got.Warnings {
			joined += w.Message + "\n"
		}
		if c.warn == "" && joined != "" {
			t.Errorf("%q: unexpected warnings %q", c.src, joined)
		}
		if c.warn != "" && !strings.Contains(joined, c.warn) {
			t.Errorf("%q: warnings %q, want %q", c.src, joined, c.warn)
		}
	}
	// Posisi peringatan menunjuk variabelnya.
	got := ValidateRule(`views > 1 && @request.body.title != ""`, postsCol, resolveTest, RuleOptions{Op: "delete"})
	// (delete tidak punya body, jadi rule ini juga dilaporkan tidak pernah lolos.)
	if len(got.Warnings) != 2 || got.Warnings[0].Pos != 13 || !strings.Contains(got.Warnings[1].Message, "tidak pernah lolos") {
		t.Errorf("warning pos: %+v", got.Warnings)
	}
}

func TestValidateRulePublicAuthWrite(t *testing.T) {
	has := func(op, src string, col *schema.Collection) bool {
		for _, w := range ValidateRule(src, col, resolveTest, RuleOptions{Op: op, AuthCollection: usersCol}).Warnings {
			if strings.Contains(w.Message, "email dan password") {
				return true
			}
		}
		return false
	}
	for _, op := range []string{"update", "delete"} {
		if !has(op, "@public", usersCol) {
			t.Errorf("%s @public di collection auth harus diperingatkan", op)
		}
		if has(op, `@request.auth.id = id`, usersCol) {
			t.Errorf("%s dengan rule pemilik tidak boleh diperingatkan", op)
		}
		if has(op, "@public", postsCol) {
			t.Errorf("%s @public di collection biasa tidak diperingatkan", op)
		}
	}
	if has("view", "@public", usersCol) {
		t.Error("view tidak diperingatkan")
	}
}
