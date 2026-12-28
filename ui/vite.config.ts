import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  base: "/_mocker/",
  plugins: [react(), tailwindcss()],
  build: { chunkSizeWarningLimit: 1400 },
  server: {
    // `make dev` runs the Go server here.
    proxy: { "/_mocker/api": "http://127.0.0.1:8090", "/_mocker/mcp": "http://127.0.0.1:8090" },
  },
});
