import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [tailwindcss(), react()],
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
