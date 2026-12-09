import { defineConfig } from "vitest/config";

export default defineConfig({
  // Les tests d'intégration partagent une base (et le planificateur, qui réclame les
  // tours de toutes les organisations) : un fichier à la fois.
  test: { include: ["tests/**/*.test.ts"], testTimeout: 20000, fileParallelism: false },
});
