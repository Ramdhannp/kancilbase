// Konten statis halaman "Mulai cepat" (PRD 4.1 & 4.5). Contoh password di sini sengaja berupa
// placeholder yang wajib diganti.

export type QuickstartPath = "docker" | "dev";

export interface QuickstartStep {
  title: string;
  body: string;
  /** Perintah yang bisa disalin (opsional). */
  command?: string;
  /** Tautan ke halaman admin terkait (hash). */
  link?: { label: string; href: string };
}

export const PATHS: Record<QuickstartPath, { label: string; tagline: string; steps: QuickstartStep[] }> = {
  docker: {
    label: "Jalur A — Docker",
    tagline: "Satu perintah. Postgres ikut berjalan sebagai container; tidak perlu memasang apa pun selain Docker.",
    steps: [
      { title: "Jalankan", body: "Simpan docker-compose.yml (contoh di bawah) di folder proyek, lalu nyalakan KancilBase + Postgres.", command: "docker compose up" },
      { title: "Buka admin UI", body: "Halaman setup muncul selama belum ada superuser.", command: "http://localhost:8090" },
      { title: "Buat superuser", body: "Isi email + password (minimal 10 karakter) → langsung login. Bisa juga lewat CLI di dalam container.", command: "docker compose exec kancil kancil superuser create --email admin@contoh.id" },
    ],
  },
  dev: {
    label: "Jalur B — kancil dev",
    tagline: "Satu binary. Postgres lokal diunduh sekali ke cache global, data tetap milik proyek.",
    steps: [
      { title: "Jalankan", body: "Pemakaian pertama mengunduh binary Postgres (butuh internet sekali) ke ~/.kancilbase/postgres/, lalu menyalakannya dengan data di ./kb_data/.", command: "kancil dev" },
      { title: "Buka admin UI", body: "Alamatnya dicetak saat start (http://localhost:8090 diarahkan ke /_/). File migrasi yang tertunda dijalankan otomatis; yang destruktif menunggu konfirmasi lewat kancil migrate up. ./kb_data/ otomatis masuk .gitignore. Pemakaian berikutnya langsung start, tanpa internet pun jalan.", command: "http://localhost:8090" },
      { title: "Buat superuser", body: "Isi halaman setup di admin UI (email + password minimal 10 karakter). CLI kancil superuser create butuh DATABASE_URL, sedangkan kancil dev tidak mencetak alamat Postgres tertanamnya, jadi di jalur ini pakai halaman setup." },
    ],
  },
};

/**
 * Langkah yang sama untuk kedua jalur (langkah 2–4 di site/guide/quickstart.md). Urutan, nama
 * collection/field, dan rule HARUS sama dengan panduan situs (EN dan ID) dan dengan
 * ui/e2e-quickstart/quickstart.spec.ts.
 */
export const COMMON_STEPS: QuickstartStep[] = [
  {
    title: "Buat collection dan field",
    body: "Klik Collection baru → ketik posts → Buat collection. Di tab Fields klik Field baru → ketik title, biarkan tipenya text, centang Wajib diisi → Tambah field. Tabel Postgres asli dibuat beserta file migrasi (DDL + metadata) yang bisa langsung di-commit.",
    link: { label: "Buka Collections", href: "#/collections" },
  },
  {
    title: "Buka akses baca dengan rule",
    body: "Collection baru selalu terkunci (semua rule kosong, hanya superuser yang boleh membaca dan menulis). Di tab Rules, tampilan Ringkas, atur Baca (list dan view) ke Publik → Simpan rule → konfirmasi dengan Simpan. Sekarang siapa pun boleh membaca posts, sedangkan menulis tetap khusus superuser.",
    link: { label: "Atur rule di tab Rules", href: "#/collections" },
  },
  {
    title: "Tulis dan baca record",
    body: "Di tab Records klik Record baru → isi title dengan Hello KancilBase → Buat record. Lalu bacalah sebagai pemanggil anonim (tanpa token): daftar record terbaca, sedangkan menulis ditolak rule dengan 403. Tab API Preview berisi contoh curl siap salin.",
    command: "curl http://localhost:8090/api/collections/posts/records",
    link: { label: "Buka API Explorer", href: "#/api-explorer" },
  },
];

export const COMPOSE_FILE = `services:
  db:
    image: postgres:16-alpine
    environment:
      POSTGRES_PASSWORD: ganti-password-ini
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD", "pg_isready", "-U", "postgres"]
      interval: 2s
  kancil:
    image: ghcr.io/<username>/kancilbase:latest
    ports:
      - "8090:8090"
    environment:
      DATABASE_URL: postgres://postgres:ganti-password-ini@db:5432/postgres?sslmode=disable
      KANCIL_ENV: dev
    volumes:
      - ./migrations:/app/migrations
      - ./kb_hooks:/app/kb_hooks
    depends_on:
      db:
        condition: service_healthy
volumes:
  pgdata:
`;

export interface EnvVar {
  name: string;
  example: string;
  description: string;
}

export const ENV_VARS: EnvVar[] = [
  { name: "DATABASE_URL", example: "postgres://user:pass@host:5432/db", description: "Postgres 14+ (Neon, RDS, atau self-host). Wajib di production." },
  { name: "KANCIL_ENV", example: "production", description: "dev = skema boleh diubah dari admin UI (menulis file migrasi); production = skema hanya lewat migrasi." },
  { name: "--migrations-dir", example: "./migrations", description: "Folder file migrasi. Wajib ikut ter-deploy bersama binary/image." },
];

export const PRODUCTION_STEPS: QuickstartStep[] = [
  { title: "Set lingkungan", body: "Arahkan DATABASE_URL ke Postgres terkelola dan set KANCIL_ENV=production. Perubahan skema dari admin UI mati secara default." },
  { title: "Jalankan migrasi saat deploy", body: "Satu file membawa DDL dan diff metadata _collections. Advisory lock mencegah bentrok antar-instance; checksum dicocokkan dengan _migrations.", command: "kancil migrate up --migrations-dir ./migrations" },
  { title: "Skala horizontal", body: "Jalankan 2+ instance di belakang load balancer. Login, rule, OAuth, realtime (LISTEN/NOTIFY), dan cron (advisory lock) benar di instance mana pun. Rate limit login dihitung per instance." },
  { title: "Rule diubah di production?", body: "Boleh — rule bukan skema. Setiap perubahan tercatat; ekspor jadi file migrasi supaya ikut ter-commit.", command: "kancil migrate snapshot" },
  { title: "Mundur dengan hati-hati", body: "migrate down menampilkan dry-run dan peringatan: struktur kembali, data yang sudah terhapus tidak bisa dipulihkan. Backup dulu.", command: "kancil migrate down" },
];

export const CLI_COMMANDS: { command: string; description: string }[] = [
  { command: "kancil serve", description: "Menjalankan server (production). Butuh DATABASE_URL." },
  { command: "kancil dev", description: "Server + Postgres lokal otomatis untuk development (--data-dir)." },
  { command: "kancil migrate up", description: "Menjalankan migrasi yang belum ada di _migrations." },
  { command: "kancil migrate down", description: "Mundur satu migrasi (dry-run + konfirmasi)." },
  { command: "kancil migrate snapshot", description: "Mengekspor metadata terkini (mis. rule yang diubah di production) jadi file migrasi." },
  { command: "kancil superuser create", description: "Membuat superuser; password diminta interaktif." },
  { command: "kancil version", description: "Versi binary." },
];
