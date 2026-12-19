/// <reference types="vitest/config" />
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import { themeStylesheet } from './src/themes'

function themeCss(): Plugin {
  const id = 'virtual:wheretoken-themes.css'
  const resolved = '\0' + id
  return {
    name: 'wheretoken-themes-css',
    resolveId(source) {
      if (source === id) return resolved
    },
    load(source) {
      if (source === resolved) return themeStylesheet()
    },
  }
}

export default defineConfig({
  // The embedded dashboard is served at root by `wheretoken serve`; the
  // public demo build (VITE_DEMO=1) lives at /whereToken/demo/ on the
  // GitHub Pages project site.
  base: process.env.VITE_DEMO === '1' ? '/whereToken/demo/' : '/',
  // public/ contains only the fabricated ledger for the static demo.
  build: { copyPublicDir: process.env.VITE_DEMO === '1' },
  plugins: [vue(), themeCss()],
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:8787',
      '/preview': 'http://127.0.0.1:8787',
    },
  },
  test: {
    environment: 'node',
  },
})
