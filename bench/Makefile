# Benchmark KancilBase (P3-D1). Dijalankan dari mana saja: make -C bench <target>
#
#   make -C bench all BENCH_DATABASE_URL='postgres://user:pass@localhost:5432/kbbench?sslmode=disable'
#
# BENCH_DATABASE_URL harus menunjuk database KOSONG milik benchmark: isinya dihapus (DROP SCHEMA public)
# saat dijalankan. Jangan arahkan ke database yang berisi data.
#
# Variabel (semua opsional):
#   IDLE=5m           jeda sebelum RSS idle dibaca (angka resmi PRD: 5m; CI release-gate memakai 60s)
#   ITEMS=1000        jumlah record seed
#   UPLOADS=20        jumlah unggahan 5 MB berulang
#   OUT=out           folder hasil (results.json, results.md, log server)
#   SKIP_UI=1         lewati build UI (binary tanpa UI lebih kecil, JANGAN dipakai untuk angka resmi)
#   ARGS=...          flag tambahan untuk kancilbench (mis. ARGS='-skip idle,upload')

ROOT := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))/..)
BINARY ?= $(ROOT)/kancil
IDLE ?= 5m
ITEMS ?= 1000
UPLOADS ?= 20
OUT ?= $(ROOT)/bench/out

.PHONY: all build ui run size clean realtime

all: build run

# Binary yang diukur = binary yang dirilis: scripts/build.sh dengan UI tertanam.
build: $(if $(SKIP_UI),,ui)
	cd $(ROOT) && OUT=$(BINARY) scripts/build.sh

ui:
	cd $(ROOT)/ui && npm ci --no-audit --no-fund && npm run build:embed

run:
	@test -n "$(BENCH_DATABASE_URL)" || { echo "Isi BENCH_DATABASE_URL dengan Postgres KOSONG milik benchmark (isinya dihapus)."; exit 2; }
	cd $(ROOT) && go run ./bench/cmd/kancilbench -binary $(BINARY) -database-url '$(BENCH_DATABASE_URL)' \
		-reset -out $(OUT) -idle $(IDLE) -items $(ITEMS) -uploads $(UPLOADS) $(ARGS)

size:
	@stat -c '%s byte' $(BINARY)

clean:
	rm -rf $(OUT)

# Uji beban realtime (P3-D2). NOUTBOX=0 melewatkan pengukuran overhead outbox (tanpa binary tambahan).
RT_DURATION ?= 5m
RT_SUBSCRIBERS ?= 1000
RT_RATE ?= 50
NOUTBOX ?= 1
RT_TMP ?= $(OUT)/rt-bin

realtime:
	@test -n "$(BENCH_DATABASE_URL)" || { echo "Isi BENCH_DATABASE_URL dengan Postgres KOSONG milik benchmark (isinya dihapus)."; exit 2; }
	mkdir -p $(RT_TMP)
	cd $(ROOT) && OUT=$(RT_TMP)/kancil scripts/build.sh
	@if [ "$(NOUTBOX)" = "1" ]; then \
		rm -rf $(RT_TMP)/src && git -C $(ROOT) worktree add --detach $(RT_TMP)/src HEAD >/dev/null && \
		cp -r $(ROOT)/internal/webui/dist/. $(RT_TMP)/src/internal/webui/dist/ 2>/dev/null; \
		cd $(RT_TMP)/src && git apply $(ROOT)/bench/realtime/noutbox.patch && OUT=$(RT_TMP)/kancil-noutbox scripts/build.sh; \
		rc=$$?; git -C $(ROOT) worktree remove --force $(RT_TMP)/src; exit $$rc; \
	fi
	cd $(ROOT) && go run ./bench/cmd/kancilbench -scenario realtime -binary $(RT_TMP)/kancil \
		$(if $(filter 1,$(NOUTBOX)),-binary-noutbox $(RT_TMP)/kancil-noutbox,) \
		-database-url '$(BENCH_DATABASE_URL)' -reset -out $(OUT) \
		-rt-duration $(RT_DURATION) -rt-subscribers $(RT_SUBSCRIBERS) -rt-rate $(RT_RATE) $(ARGS)
