import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// `make dev` runs the Go server on :8080 and Vite on :5173 with /api proxied.
export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
  build: {
    outDir: '../server/ui/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1500,
  },
});
