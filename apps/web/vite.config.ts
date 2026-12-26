import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vitest/config";

const API = process.env.AMC_API ?? "http://127.0.0.1:7410";

/** `npm run dev:mock` only: answers /api from the test fixtures, so the UI can be developed without a server. */
function mockApi(): Plugin {
  return {
    name: "amc-mock-api",
    apply: "serve",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (!req.url?.startsWith("/api/")) return next();
        server
          .ssrLoadModule("/src/test/dev-middleware.ts")
          .then((m) => (m as { handle: (a: typeof req, b: typeof res) => Promise<void> }).handle(req, res))
          .catch(next);
      });
    },
  };
}

export default defineConfig(({ mode }) => ({
  plugins: [react(), tailwindcss(), ...(mode === "mock" ? [mockApi()] : [])],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  server: {
    host: "127.0.0.1",
    port: 17473,
    strictPort: true,
    proxy: mode === "mock" ? undefined : { "/api": { target: API, changeOrigin: true } },
  },
  build: {
    outDir: "dist",
    // The server's CSP is default-src 'self', which does not allow data: URIs.
    assetsInlineLimit: 0,
    chunkSizeWarningLimit: 600,
    rolldownOptions: { output: { codeSplitting: { groups: [
      { name: "flow", test: /node_modules\/(@xyflow|@dagrejs|d3-)/ },
      { name: "vendor", test: /node_modules\/(react|react-dom|scheduler|react-router|@radix-ui|@tanstack|@floating-ui)\// },
    ] } } },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    restoreMocks: true,
    testTimeout: 20_000, // `make check` runs them beside the Go tests with the race detector
  },
}));
