import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const shikiLitePath = fileURLToPath(new URL("./src/shared/shikiLite.ts", import.meta.url));

export default defineConfig({
  plugins: [tailwindcss(), react()],
  resolve: {
    alias: [
      // 将 @heroui-pro/react/code-block 的顶层 shiki 引入定向至精简无 WASM 实现，保留 shiki/* 子路径供内部引用。
      { find: /^shiki$/, replacement: shikiLitePath },
    ],
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/v1": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
      "/api": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
      "/script.js": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
      "/recorder.js": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
      "/recorder-heatmap.js": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
  },
});
