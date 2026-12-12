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

.PHONY: all build ui run size clean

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
