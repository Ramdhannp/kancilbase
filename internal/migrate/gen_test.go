package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func coll(id, name string, fields ...schema.Field) *schema.Collection {
	return &schema.Collection{ID: id, Name: name, Type: "base", Fields: append(schema.DefaultFields("base"), fields...), Indexes: []string{}}
}

func TestDiffCollections(t *testing.T) {
	pub := "@public"
	posts := coll("1", "posts", schema.Field{Name: "title", Type: "text"})
	renamed := coll("1", "articles", schema.Field{Name: "title", Type: "text"}, schema.Field{Name: "views", Type: "number"})
	renamed.Rules.List = &pub
	gone := coll("2", "old")
	created := coll("3", "tags")

	meta := DiffCollections([]*schema.Collection{posts, gone}, []*schema.Collection{renamed, created})
	if len(meta) != 3 {
		t.Fatalf("meta: %+v", meta)
	}
	byName := map[string]MetaChange{}
	for _, m := range meta {
		byName[m.Collection] = m
	}
	up := byName["articles"]
	if up.Op != OpUpdate || up.Before.Name != "posts" || up.After.Name != "articles" || up.After.Rules == nil || up.After.Fields == nil || up.After.Type != "" {
		t.Errorf("update: %+v %+v", up.Before, up.After)
	}
	if byName["old"].Op != OpDelete || byName["old"].Before == nil || byName["old"].After != nil {
		t.Errorf("delete: %+v", byName["old"])
	}
	if byName["tags"].Op != OpCreate || byName["tags"].After.Rules == nil {
		t.Errorf("create: %+v", byName["tags"])
	}
	if len(DiffCollections([]*schema.Collection{posts}, []*schema.Collection{posts})) != 0 {
		t.Error("no-op diff should be empty")
	}
	if s := Slug(meta); s != "rename_posts_articles_delete_old_create_tags" {
		t.Errorf("slug: %s", s)
	}
	f := NewFile([]string{`ALTER TABLE "posts" RENAME TO "articles"`, `DROP TABLE "old"`}, meta)
	if !f.Destructive || !strings.Contains(f.Summary, "rename posts → articles") || !strings.Contains(f.Summary, "fields +views") {
		t.Errorf("file: %+v", f)
	}
	out := f.Render()
	for _, want := range []string{HeaderMarker, "-- destructive: true", `ALTER TABLE "posts" RENAME TO "articles";`, MetadataMarker, `-- {"collection":"articles"`} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
	// Setiap baris metadata satu baris JSON, berawalan komentar SQL.
	after := strings.SplitN(out, MetadataMarker+"\n", 2)[1]
	for _, line := range strings.Split(strings.TrimSpace(after), "\n") {
		if !strings.HasPrefix(line, "-- {") || !strings.HasSuffix(line, "}") {
			t.Errorf("metadata line: %q", line)
		}
	}
}

func TestIsDestructive(t *testing.T) {
	for stmt, want := range map[string]bool{
		`DROP TABLE "posts"`:                                          true,
		`ALTER TABLE "posts" DROP COLUMN "views"`:                     true,
		`ALTER TABLE "posts" ALTER COLUMN "views" TYPE text`:          true,
		`ALTER TABLE "posts" ALTER COLUMN "views" SET DATA TYPE text`: true,
		`ALTER TABLE "posts" ADD COLUMN "views" double precision`:     false,
		`ALTER TABLE "posts" RENAME COLUMN "a" TO "b"`:                false,
		`CREATE TABLE "x" ()`:                                         false,
		`ALTER TABLE "posts" ALTER COLUMN "title" SET NOT NULL`:       false,
	} {
		if got := IsDestructive(stmt); got != want {
			t.Errorf("%s: %v want %v", stmt, got, want)
		}
	}
}

func TestGeneratorWrite(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1767225600, 0)
	g := &Generator{Dir: dir, Now: func() time.Time { return now }}
	meta := []MetaChange{{Collection: "posts", ID: "1", Op: OpCreate, After: &CollectionState{Name: "posts"}}}
	p1, err := g.Write(NewFile([]string{`CREATE TABLE "posts" ()`}, meta))
	if err != nil || filepath.Base(p1) != "1767225600_create_posts.sql" {
		t.Fatalf("first: %s %v", p1, err)
	}
	// Waktu sama (atau mundur): nama tetap unik dan berurutan.
	p2, _ := g.Write(NewFile(nil, meta))
	now = now.Add(-time.Hour)
	p3, _ := g.Write(NewFile(nil, meta))
	if filepath.Base(p2) != "1767225601_create_posts.sql" || filepath.Base(p3) != "1767225602_create_posts.sql" {
		t.Errorf("ordering: %s %s", p2, p3)
	}
	if p, err := g.Write(File{}); p != "" || err != nil {
		t.Errorf("empty file should not be written: %q %v", p, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Errorf("files: %d (no tmp leftovers expected)", len(entries))
	}
	// File yang ditulis bisa dibaca sebagai migrasi biasa.
	migs, err := FromFS(os.DirFS(dir), ".", "")
	if err != nil || len(migs) != 3 || !strings.HasPrefix(migs[0].SQL, HeaderMarker) {
		t.Errorf("FromFS: %v %d", err, len(migs))
	}
}
