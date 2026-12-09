// Applique les fichiers de migrations/ dans l'ordre, une seule fois chacun : npm run migrate
// Se connecte avec MIGRATION_DATABASE_URL, le rôle propriétaire des tables. Un
// verrou consultatif empêche deux déploiements simultanés de migrer en même temps.
// À la fin, vérifie que le rôle de l'application est bien soumis à la Row-Level Security.
import postgres from "postgres";
import { readdir, readFile } from "node:fs/promises";
import path from "node:path";

const url = process.env.MIGRATION_DATABASE_URL ?? "postgres://pulse_owner:owner@localhost:5432/pulse";
const appRole = process.env.APP_DB_ROLE ?? "pulse_app";
const sql = postgres(url, { max: 1, onnotice: () => {}, prepare: false });
const dir = path.join(import.meta.dirname, "..", "migrations");

await sql`SELECT pg_advisory_lock(727274)`;
try {
  await sql`CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`;
  // Le rôle de l'application lit la liste, il ne l'écrit pas.
  await sql.unsafe(`REVOKE ALL ON schema_migrations FROM ${appRole}`).catch(() => {});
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

  // Le contrôle qui compte : si pulse_app possédait une table, ou avait BYPASSRLS,
  // une organisation pourrait lire les données d'une autre.
  const [role] = await sql<{ rolsuper: boolean; rolbypassrls: boolean }[]>`
    SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = ${appRole}`;
  const owned = await sql<{ relname: string }[]>`
    SELECT c.relname FROM pg_class c JOIN pg_roles r ON r.oid = c.relowner
    WHERE r.rolname = ${appRole} AND c.relnamespace = 'public'::regnamespace`;
  const problems = [
    !role && `le rôle ${appRole} n'existe pas`,
    role?.rolsuper && `${appRole} est superutilisateur`,
    role?.rolbypassrls && `${appRole} a BYPASSRLS`,
    owned.length > 0 && `${appRole} possède ${owned.map((o) => o.relname).join(", ")}`,
  ].filter(Boolean);
  if (problems.length) {
    console.error(`DANGER : la Row-Level Security ne protège pas ${appRole} : ${problems.join(" ; ")}`);
    process.exitCode = 1;
  } else {
    console.info(`rôle ${appRole} : soumis à la Row-Level Security`);
  }
} finally {
  await sql`SELECT pg_advisory_unlock(727274)`;
  await sql.end();
}
