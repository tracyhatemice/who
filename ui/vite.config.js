import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

const rootDir = dirname(fileURLToPath(import.meta.url));

function preserveDistKeep() {
  return {
    name: "preserve-dist-keep",
    closeBundle() {
      const distDir = resolve(rootDir, "dist");
      mkdirSync(distDir, { recursive: true });
      writeFileSync(resolve(distDir, ".keep"), "");
    },
  };
}

export default defineConfig({
  base: "./",
  plugins: [tailwindcss(), svelte(), preserveDistKeep()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
  },
  server: {
    proxy: {
      "/api": "http://localhost:8080",
      "/auth": "http://localhost:8080",
      "/whoami": "http://localhost:8080",
      "/iam": "http://localhost:8080",
      "/whois": "http://localhost:8080",
      "/healthz": "http://localhost:8080",
    },
  },
});
