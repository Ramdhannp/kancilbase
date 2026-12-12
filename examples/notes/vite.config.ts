import { defineConfig, loadEnv } from "vite";

// Server KancilBase (kancil dev) bawaannya di :8090. Dev server Vite meneruskan /api ke sana,
// jadi aplikasi dan API satu origin: tanpa CORS dan EventSource realtime langsung jalan.
// Ganti tujuan dengan KANCIL_URL=http://host:port (variabel lingkungan atau berkas .env).
export default defineConfig(({ mode }) => {
  const target = loadEnv(mode, ".", "KANCIL_").KANCIL_URL || "http://localhost:8090";
  return {
    server: {
      port: 5173,
      // SDK dipasang lewat `file:../../sdk/js` (symlink); Vite perlu izin membaca dist/-nya.
      fs: { allow: ["../.."] },
      proxy: { "/api": { target, changeOrigin: true } },
    },
  };
});
