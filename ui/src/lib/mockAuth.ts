// Data akun tiruan yang masih dipakai halaman akun publik (C3), Akses Admin (C13), dan Mulai cepat (C14).
// Dihapus bersama lapisan tiruan lainnya di C18; alur masuk admin (C2) sudah memakai API nyata.

/** Akun collection `users` tiruan (bukan superuser); di server: record `users` dengan password_hash argon2id. */
export interface MockUser {
  id: string;
  name: string;
  email: string;
  password: string;
  createdAt: string;
}

export const USERS_KEY = "kb_mock_users";
const SEED_USERS: MockUser[] = [
  { id: "usr_rani", name: "Rani Putri", email: "rani@contoh.id", password: "passwordRani1", createdAt: "2026-11-02T08:00:00.000Z" },
  { id: "usr_marco", name: "Marco Santoso", email: "marco@contoh.id", password: "passwordMarco1", createdAt: "2026-11-05T08:00:00.000Z" },
];

export function readUsers(): MockUser[] {
  try {
    const raw = localStorage.getItem(USERS_KEY);
    return raw ? (JSON.parse(raw) as MockUser[]) : SEED_USERS;
  } catch {
    return SEED_USERS;
  }
}

export interface MockSuperuser {
  id: string;
  email: string;
  password: string;
  createdAt?: string;
}

const DEFAULT_SUPERUSER: MockSuperuser = { id: "su_01", email: "admin@contoh.id", password: "kancil123", createdAt: "2026-01-12T08:30:00.000Z" };
export const SUPERUSERS_KEY = "kb_mock_superusers";

/** Superuser tiruan (disimpan di localStorage agar instalasi baru bisa disimulasikan); di server password berupa hash argon2id. */
export function readSuperusers(): MockSuperuser[] {
  try {
    const raw = localStorage.getItem(SUPERUSERS_KEY);
    return raw ? (JSON.parse(raw) as MockSuperuser[]) : [DEFAULT_SUPERUSER];
  } catch {
    return [DEFAULT_SUPERUSER];
  }
}

export function writeSuperusers(list: MockSuperuser[]) {
  try {
    localStorage.setItem(SUPERUSERS_KEY, JSON.stringify(list));
  } catch {
    // diabaikan: data tiruan
  }
}

/** Email superuser yang terdaftar (untuk alur reset password tiruan). */
export function superuserEmails(): string[] {
  return readSuperusers().map((u) => u.email);
}

/** Ganti password superuser tiruan setelah reset; di server: hash argon2id baru + semua sesi dicabut. */
export function setSuperuserPassword(email: string, password: string): boolean {
  const list = readSuperusers();
  const user = list.find((u) => u.email === email.trim().toLowerCase());
  if (!user) return false;
  user.password = password;
  writeSuperusers(list);
  return true;
}
