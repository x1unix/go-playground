import { readFileSync } from 'fs'
import { resolve, join } from 'path'
import react from '@vitejs/plugin-react-swc'
import type { Plugin } from 'vite'
import { defineConfig } from 'vitest/config'
import { nodePolyfills } from 'vite-plugin-node-polyfills'
import svgr from 'vite-plugin-svgr'
import tsConfigPaths from 'vite-tsconfig-paths'

const { NODE_ENV = 'dev' } = process.env

const PROXY_HOST = process.env.LISTEN_ADDR || '127.0.0.1:8000'

function prodBodyTemplatePlugin(enabled: boolean, templatePath: string): Plugin {
  return {
    name: 'prod-body-template',
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        if (!enabled) {
          return html
        }
        const snippet = readFileSync(templatePath, 'utf-8').trim()
        if (!snippet) {
          return html
        }
        return html.replace('</body>', () => `${snippet}\n</body>`)
      },
    },
  }
}

export default defineConfig({
  resolve: {
    alias: {
      '~': resolve(__dirname, './src'),
    },
  },
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: join(__dirname, 'src/setupTests.ts'),
  },
  server: {
    port: 3000,
    host: '0.0.0.0',
    proxy: {
      '/api': `http://${PROXY_HOST}`,
    },
  },
  build: {
    outDir: 'build',
  },
  plugins: [
    react(),
    tsConfigPaths(),
    prodBodyTemplatePlugin(NODE_ENV === 'production', resolve(__dirname, './templates/prod-body.html.tmpl')),
    svgr({ svgrOptions: { icon: true } }),
    nodePolyfills({
      globals: {
        Buffer: true,
        process: true,
      },
    }),
  ],
})
