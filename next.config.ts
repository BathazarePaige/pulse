import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Une image Docker légère : seuls les fichiers dont le serveur a besoin (voir Dockerfile).
  output: "standalone",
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
