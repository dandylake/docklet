import { defineConfig } from 'vitest/config';
import preact from '@preact/preset-vite';
import { writeFileSync } from 'node:fs';

// web/embed.go embeds dist/, which must exist even before a build: keep its placeholder.
const keepDist = { name: 'keep-dist', closeBundle() { writeFileSync('dist/.keep', ''); } };

// In dev, Vite serves the UI on :5173 and forwards /api (SSE included) to the Go server.
const target = process.env.DOCKLET_DEV_API ?? 'http://127.0.0.1:9000';

export default defineConfig({
  plugins: [preact(), keepDist],
  build: { outDir: 'dist', emptyOutDir: true, assetsInlineLimit: 0 },
  server: {
    port: 5173,
    proxy: {
      '/api': { target, changeOrigin: false, ws: false },
    },
  },
  test: { environment: 'jsdom', setupFiles: ['src/test-setup.ts'] },
});
