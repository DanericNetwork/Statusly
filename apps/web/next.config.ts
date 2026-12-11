import path from "node:path";
import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // The production image runs `node apps/web/server.js` from .next/standalone.
  output: "standalone",
  // pnpm keeps node_modules at the repo root, so trace files from there.
  outputFileTracingRoot: path.join(__dirname, "../.."),
  cacheComponents: true,
  partialPrefetching: true,
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
