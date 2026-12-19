import vue from '@vitejs/plugin-vue'
import ui from '@nuxt/ui/vite'
import { defineConfig } from 'vite'
import { bundledIcons } from './src/icons.ts'
import scan from './dashboard/icons.mjs'

// One dashboard, two data sources: the installed console reads the management
// API (src/live); the design review build uses sample data (review).
export default defineConfig(({ mode }) => {
  const review = mode === 'review'
  const icons = [...bundledIcons, ...scan(['dashboard', 'src/live', ...(review ? ['review'] : [])])]
  return {
    plugins: [vue(), ui({
      colorMode: false,
      icon: { clientBundle: { scan: true, icons } }
    }), review && {
      name: 'keelstead-design-review',
      transformIndexHtml: {
        order: 'pre',
        handler: html => html.replace('/src/live/main.js', '/review/main.js')
      }
    }],
    build: { assetsInlineLimit: 0, sourcemap: false,
      ...(review && { outDir: '../bin/ui-review/public', emptyOutDir: true }) }
  }
})
