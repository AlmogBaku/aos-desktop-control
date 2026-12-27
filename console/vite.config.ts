import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { viteSingleFile } from "vite-plugin-singlefile";
import path from "node:path";

// Single-file MCP App build: all assets inlined into dist/index.html.
// No base path (served by the host as ui://desktop/console, opaque origin).
// No dev proxy (all network is via the MCP Apps host bridge).
export default defineConfig({
  plugins: [react(), tailwindcss(), viteSingleFile()],
  // Do not copy public/ assets — the console is a single-file MCP App; no
  // external resources are served or loaded (favicon, tokens.css are unused
  // in production; the host provides theming via the host context).
  publicDir: false,
  resolve: {
    alias: { "@": path.resolve(__dirname, "./src") },
  },
  build: {
    modulePreload: { polyfill: false }, // single file: nothing to preload, and no fetch in the page
    target: "es2022",
    outDir: "dist",
    assetsInlineLimit: Infinity, // inline all assets
    emptyOutDir: true,
    // vite-plugin-singlefile handles script/style inlining
  },
  esbuild: { target: "es2022" },
  optimizeDeps: { esbuildOptions: { target: "es2022" } },
  test: {
    globals: true,
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
