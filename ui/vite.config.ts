import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  base: './',
  build: {
    outDir: '../internal/uiassets/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      '/0key': 'http://127.0.0.1:4100',
    },
  },
})
