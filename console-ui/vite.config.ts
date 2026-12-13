import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The build goes into ../web/static, which the Go console embeds: the console
// needs no CDN and no network. CI rebuilds it and checks that it matches.
export default defineConfig({
  plugins: [react()],
  base: "./",
  build: {
    outDir: "../web/static",
    emptyOutDir: true,
    assetsDir: "assets",
    sourcemap: false,
    chunkSizeWarningLimit: 4096,
    // Third-party licenses of everything in the bundle, served with it.
    license: { fileName: "licenses.md" },
  },
  server: {
    // npm run dev: proxy the console API to a running console (SK8S_CONSOLE_URL).
    proxy: process.env.SK8S_CONSOLE_URL
      ? Object.fromEntries(["/api", "/auth"].map((p) => [p, { target: process.env.SK8S_CONSOLE_URL, changeOrigin: true, secure: false }]))
      : undefined,
  },
});
