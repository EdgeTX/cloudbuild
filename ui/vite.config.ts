import { defineConfig } from "vite";
import react from "@vitejs/plugin-react-swc";
import path from "path";
import * as dotenv from "dotenv";
dotenv.config();

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
      "@hooks": path.resolve(import.meta.dirname, "./src/hooks"),
      "@pages": path.resolve(import.meta.dirname, "./src/pages"),
      "@comps": path.resolve(import.meta.dirname, "./src/components"),
    },
  },
  build: {
    outDir: "../static",
  },
  server: {
    proxy: {
      "/api": {
        target: process.env.PROXY,
        changeOrigin: true,
      },
    },
  },
});
