// Perintah CLI untuk halaman setup/lupa password (tanpa data instance: itu dari GET /api/admin/overview).

/** Cara server dijalankan: Docker Compose (jalur A), `kancil dev` (jalur B), atau `kancil serve`. */
export type Runner = "docker" | "dev" | "serve";

/** Perintah CLI membuat superuser, sesuai cara server dijalankan. */
export function superuserCommand(runner: Runner, email = "admin@contoh.id"): string {
  const cmd = `kancil superuser create --email ${email}`;
  return runner === "docker" ? `docker compose exec kancil ${cmd}` : cmd;
}
