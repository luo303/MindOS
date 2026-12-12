/// <reference types="vitest/config" />
import { fileURLToPath } from 'node:url'

import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// 前后端分离开发：前端跑 5173，/api 代理到本地 Go 服务 8080。
// 这样浏览器里不存在跨域，也不需要后端放宽 CORS。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    rolldownOptions: {
      output: {
        // 按依赖职责拆包：Markdown 渲染链只在对话页需要，独立成块后能和其他
        // vendor 并行加载，也避免首屏主包逼近 1 MB。
        codeSplitting: {
          groups: [
            // zrender 先于 echarts 匹配，避免两块都落进 500 kB 以上的单块。
            { name: 'zrender', test: /node_modules[\\/]zrender[\\/]/, priority: 31 },
            { name: 'echarts', test: /node_modules[\\/]echarts[\\/]/, priority: 30 },
            {
              name: 'markdown',
              test: /node_modules[\\/](react-markdown|remark-|rehype-|unified|mdast-|hast-|micromark|property-information|space-separated-tokens|comma-separated-tokens|html-url-attributes|vfile)/,
              priority: 20,
            },
            { name: 'vendor', test: /node_modules/, priority: 10 },
          ],
        },
      },
    },
  },
  resolve: {
    // 路径别名必须三处一致：这里、tsconfig.json 的 paths、components.json 的 aliases。
    // 只改一处会出现"编辑器能跳转、构建报模块找不到"的不对称错误。
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        // 必须保留原始 Host：浏览器的 Origin 是 http://localhost:5173，
        // 后端用它和 Host 比对做 CSRF 校验。changeOrigin=true 会把 Host 改成
        // 127.0.0.1:8080，于是每个写请求都被判成跨站（注册、登录直接 403）。
        changeOrigin: false,
      },
    },
  },
  test: {
    // jsdom 提供 document/window，Testing Library 才有 DOM 可渲染。
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    // 组件里 import 的 CSS 由 vite 处理；测试里保留为空操作即可
    css: false,
    restoreMocks: true,
  },
})
