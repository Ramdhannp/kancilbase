#!/usr/bin/env bash
# Mikrobenchmark SQL biaya outbox realtime (#247): meniru satu tulis record (BEGIN; INSERT record; INSERT outbox; COMMIT)
# dengan pgbench, varian bergantian dalam beberapa putaran, tanpa lapisan HTTP/aplikasi (noise jauh lebih kecil daripada
# benchmark e2e). Hasil: median tps per varian dan overhead terhadap tulis tanpa outbox.
#
#   MICRO_DATABASE_URL='postgres://user:pass@localhost:5432/kbmicro?sslmode=disable' bench/realtime/outbox/pgbench.sh ./kancil
#
# Database harus KOSONG dan khusus: schema public dihapus, migrasi sistem dijalankan lewat `<binary> migrate up --yes`.
# Env opsional: ROUNDS=6 SECONDS_PER_RUN=8 CLIENTS=16
set -euo pipefail
bin="$(cd "$(dirname "${1:?pemakaian: pgbench.sh <binary kancil>}")" && pwd)/$(basename "$1")"
: "${MICRO_DATABASE_URL:?isi MICRO_DATABASE_URL dengan Postgres KOSONG khusus uji}"
export PGOPTIONS='-c client_min_messages=warning'
rounds="${ROUNDS:-6}"; secs="${SECONDS_PER_RUN:-8}"; clients="${CLIENTS:-16}"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
P=(psql "$MICRO_DATABASE_URL" -v ON_ERROR_STOP=1 -q)

PGOPTIONS='-c client_min_messages=warning' "${P[@]}" -c 'DROP SCHEMA public CASCADE; CREATE SCHEMA public' >/dev/null
(cd "$work" && DATABASE_URL="$MICRO_DATABASE_URL" "$bin" migrate up --yes >/dev/null)
"${P[@]}" -c "CREATE TABLE rt_items (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), title text, seq double precision, sent_us double precision, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now())" \
  -c "ALTER TABLE _realtime_outbox ADD COLUMN notified boolean NOT NULL DEFAULT false" >/dev/null

ins='INSERT INTO _realtime_outbox (collection, record_id, action, data'
val="'rt_items', gen_random_uuid(), 'create', jsonb_build_object('id', gen_random_uuid(), 'title', 'w', 'seq', :seq, 'sent_us', 0, 'created_at', now(), 'updated_at', now())"
head='\set seq random(1,1000000)
BEGIN;
INSERT INTO rt_items (title, seq, sent_us) VALUES ('"'w'"', :seq, 0);'
printf '%s\n%s) VALUES (%s);\nEND;\n' "$head" "$ins" "$val" > "$work/write.sql"
printf '%s\nEND;\n' "$head" > "$work/noout.sql"
printf '%s\nWITH ins AS (%s, notified) VALUES (%s, true) RETURNING id) SELECT pg_notify('"'kancil_events'"', id::text) FROM ins;\nEND;\n' "$head" "$ins" "$val" > "$work/cte.sql"

reset() {
  "${P[@]}" -c "TRUNCATE rt_items, _realtime_outbox RESTART IDENTITY" \
    -c "DROP TRIGGER IF EXISTS _realtime_outbox_notify ON _realtime_outbox" \
    -c "DROP TRIGGER IF EXISTS _realtime_outbox_notify_stmt ON _realtime_outbox" \
    -c "DROP INDEX IF EXISTS _realtime_outbox_created_idx" -c "DROP INDEX IF EXISTS _realtime_outbox_record_idx" \
    -c "CREATE INDEX _realtime_outbox_created_idx ON _realtime_outbox (created_at)" \
    -c "CREATE INDEX _realtime_outbox_record_idx ON _realtime_outbox (collection, record_id, id)" \
    -c "CREATE OR REPLACE FUNCTION _noop() RETURNS trigger LANGUAGE plpgsql AS \$\$ BEGIN RETURN NULL; END \$\$" \
    -c "CREATE OR REPLACE FUNCTION _realtime_outbox_notify_stmt() RETURNS trigger LANGUAGE plpgsql AS \$\$ BEGIN PERFORM pg_notify('kancil_events', id::text) FROM newrows; RETURN NULL; END \$\$" \
    -c "CREATE TRIGGER _realtime_outbox_notify AFTER INSERT ON _realtime_outbox FOR EACH ROW EXECUTE FUNCTION _realtime_outbox_notify()" >/dev/null
}
variant() { # nama: skrip yang dipakai
  reset
  case $1 in
    noout|base) ;;
    notrig) "${P[@]}" -c "DROP TRIGGER _realtime_outbox_notify ON _realtime_outbox" ;;
    noop) "${P[@]}" -c "DROP TRIGGER _realtime_outbox_notify ON _realtime_outbox" -c "CREATE TRIGGER _realtime_outbox_notify AFTER INSERT ON _realtime_outbox FOR EACH ROW EXECUTE FUNCTION _noop()" ;;
    stmt) "${P[@]}" -c "DROP TRIGGER _realtime_outbox_notify ON _realtime_outbox" -c "CREATE TRIGGER _realtime_outbox_notify_stmt AFTER INSERT ON _realtime_outbox REFERENCING NEW TABLE AS newrows FOR EACH STATEMENT EXECUTE FUNCTION _realtime_outbox_notify_stmt()" ;;
    cte) "${P[@]}" -c "DROP TRIGGER _realtime_outbox_notify ON _realtime_outbox" -c "CREATE TRIGGER _realtime_outbox_notify AFTER INSERT ON _realtime_outbox FOR EACH ROW WHEN (NOT NEW.notified) EXECUTE FUNCTION _realtime_outbox_notify()" ;;
    noidx_created) "${P[@]}" -c "DROP INDEX _realtime_outbox_created_idx" ;;
    noidx_both) "${P[@]}" -c "DROP INDEX _realtime_outbox_created_idx" -c "DROP INDEX _realtime_outbox_record_idx" ;;
  esac
}
VARIANTS=(noout base notrig noop stmt cte noidx_created noidx_both)
: > "$work/results"
for r in $(seq 1 "$rounds"); do
  for v in "${VARIANTS[@]}"; do
    variant "$v"
    f=write.sql; [ "$v" = noout ] && f=noout.sql; [ "$v" = cte ] && f=cte.sql
    tps="$(pgbench "$MICRO_DATABASE_URL" -n -c "$clients" -j 4 -T "$secs" -f "$work/$f" 2>&1 | awk '/^tps/ {print $3}')"
    echo "$v $r $tps" >> "$work/results"
  done
done
python3 - "$work/results" <<'PY'
import collections, statistics, sys
d = collections.defaultdict(list)
for line in open(sys.argv[1]):
    v, _, t = line.split(); d[v].append(float(t))
no, base = statistics.median(d["noout"]), statistics.median(d["base"])
desc = {"noout": "tanpa outbox", "base": "baseline (trigger per baris + 2 indeks)", "notrig": "tanpa trigger (tanpa NOTIFY)",
        "noop": "trigger plpgsql kosong (tanpa NOTIFY)", "stmt": "trigger per statement (transition table)",
        "cte": "NOTIFY dari statement INSERT yang sama, trigger dilewati", "noidx_created": "tanpa indeks created_at",
        "noidx_both": "tanpa kedua indeks"}
print("| Varian | median tps | vs baseline | overhead vs tanpa outbox | semua putaran |\n|---|---|---|---|---|")
for v in ["noout", "base", "notrig", "noop", "stmt", "cte", "noidx_created", "noidx_both"]:
    m = statistics.median(d[v])
    print(f"| {desc[v]} | {m:.0f} | {100*(m-base)/base:+.1f}% | {100*(no-m)/no:.1f}% | {', '.join(str(round(x)) for x in d[v])} |")
PY
