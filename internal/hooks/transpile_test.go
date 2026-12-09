//go:build !noesbuild

package hooks

import (
	"context"
	"strings"
	"testing"
)

const tsHooks = `import type { Thing } from "./types";

interface Order {
  total: number;
  note?: string;
}

const minimum: number = 1000;

function check(o: Order): void {
  if (o.total < minimum) throw new BadRequestError("Total minimal " + minimum);
}

onRecordBeforeCreate((e) => {
  const order = e.record.toJSON() as Order;
  check(order);
  e.record.set("note", order.note ?? "tanpa catatan");
  e.next();
}, "orders");

routerAdd("GET", "/api/ts", (e) => ({ ok: e.request.query?.q ?? "kosong" }));
`

// File .ts dimuat lewat esbuild bawaan: baris pendaftaran & stack trace menunjuk ke sumber .ts.
func TestEsbuildDefault(t *testing.T) {
	dir := writeHooks(t, map[string]string{"orders.ts": tsHooks})
	store, err := NewStore(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	f := fileByPath(t, store.Current(), "orders.ts")
	if f.Status != "loaded" || len(f.Registrations) != 2 {
		t.Fatalf("%+v", f)
	}
	if f.Registrations[0].Line != 14 || f.Registrations[1].Line != 21 || f.Registrations[0].Collection != "orders" {
		t.Fatalf("baris harus dari .ts: %+v", f.Registrations)
	}

	rt := &Runtime{Store: store}
	rec := map[string]any{"total": 5000}
	ev := event(rec)
	ev.Collection.Name = "orders"
	if err := rt.RunBefore(context.Background(), ev); err != nil || rec["note"] != "tanpa catatan" {
		t.Fatalf("run: %v %v", err, rec)
	}
	ev = event(map[string]any{"total": 10})
	ev.Collection.Name = "orders"
	he := hookErr(t, rt.RunBefore(context.Background(), ev))
	if he.Status != 400 || he.File != "orders.ts" || he.Line != 11 {
		t.Fatalf("error harus menunjuk orders.ts:11: %+v", he)
	}
}

func TestEsbuildErrors(t *testing.T) {
	cases := map[string]struct {
		src          string
		want         string
		line, column int
	}{
		"syntax": {"const a: number = 1;\nconst b: number = ;\n", "TypeScript: Unexpected \";\"", 2, 19},
		"import": {"// komentar\nimport { x } from \"./lain\";\nrouterAdd(\"GET\", \"/x\", () => x);\n", "import/export belum didukung", 2, 1},
		"export": {"export const a = 1;\n", "import/export belum didukung", 1, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r, _ := Load(Options{Dir: writeHooks(t, map[string]string{"x.ts": c.src})})
			f := fileByPath(t, r, "x.ts")
			if f.Status != "error" || !strings.Contains(f.Error.Message, c.want) || f.Error.Line != c.line || f.Error.Column != c.column {
				t.Fatalf("%+v", f.Error)
			}
		})
	}
}
