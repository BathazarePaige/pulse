// Applique les fichiers de migrations/ dans l'ordre, une seule fois chacun : npm run migrate
// Se connecte avec MIGRATION_DATABASE_URL, le rôle propriétaire des tables.
import postgres from "postgres";
import { readdir, readFile } from "node:fs/promises";
import path from "node:path";

const url = process.env.MIGRATION_DATABASE_URL ?? "postgres://pulse_owner:owner@localhost:5432/pulse";
const sql = postgres(url, { max: 1, onnotice: () => {} });
const dir = path.join(import.meta.dirname, "..", "migrations");

await sql`CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`;
const done = new Set((await sql<{ name: string }[]>`SELECT name FROM schema_migrations`).map((r) => r.name));
const files = (await readdir(dir)).filter((f) => f.endsWith(".sql")).sort();
for (const f of files) {
  if (done.has(f)) continue;
  const body = await readFile(path.join(dir, f), "utf8");
  await sql.begin(async (tx) => {
    await tx.unsafe(body);
    await tx`INSERT INTO schema_migrations (name) VALUES (${f})`;
  });
  console.info(`migration appliquée : ${f}`);
}
console.info("base à jour");
await sql.end();
