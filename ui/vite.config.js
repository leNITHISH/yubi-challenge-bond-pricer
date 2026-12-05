// vite.config.js: tells Vite (the build tool) how to build the page.
// - the Svelte plugin compiles .svelte files into plain JavaScript;
// - `npm run build` writes the finished page into the Go server's static
//   folder, where go:embed packs it into the bondpricer binary;
// - `npm run dev` serves the page with live reload and forwards /api calls
//   to the Go server running on 127.0.0.1:8080.
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: '../src/server/static/app',
    emptyOutDir: true,
  },
  server: {
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
});
