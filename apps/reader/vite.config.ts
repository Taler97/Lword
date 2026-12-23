import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const readTarget = process.env.READER_DEV_READ_TARGET ?? 'http://127.0.0.1:3003';
const authTarget = process.env.READER_DEV_AUTH_TARGET ?? 'http://127.0.0.1:8001';
const srsTarget = process.env.READER_DEV_SRS_TARGET ?? 'http://127.0.0.1:8003';

export default defineConfig({
  base: '/reader/',
  plugins: [react()],
  server: {
    port: 5174,
    // Development only: /read and /auth stay same-origin paths in the browser.
    proxy: {
      // Trailing slashes are intentional: a bare "/read" prefix also matches
      // the reader's own "/reader/" page and sends the SPA HTML to the API.
      '/read/': { target: readTarget, changeOrigin: false },
      '/auth/': { target: authTarget, changeOrigin: false },
      '/srs/': { target: srsTarget, changeOrigin: false },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
