// Pose (ou enlève) une exception aux limites d'une organisation, à la main :
//   npm run entitlements:set -- <organisation> <clé> <valeur> "<raison>"
//   npm run entitlements:set -- <organisation> <clé> --remove
//   npm run entitlements:set -- <organisation>            (liste ses exceptions)
// Passe par MIGRATION_DATABASE_URL : l'application, elle, ne peut que les lire.
// <organisation> : son id ou son slug. Chaque changement va au journal d'audit.
import postgres from "postgres";
import { LIMIT_KEYS } from "../src/lib/billing/plans";

const url = process.env.MIGRATION_DATABASE_URL;
if (!url) throw new Error("MIGRATION_DATABASE_URL manque");
const [org, key, value, reason] = process.argv.slice(2);
if (!org) {
  console.error("usage : npm run entitlements:set -- <organisation> [<clé> <valeur> <raison> | <clé> --remove]");
  process.exit(2);
}
const KEYS = Object.values(LIMIT_KEYS) as string[];
if (key && !KEYS.includes(key)) {
  console.error(`clé inconnue : ${key}. Clés : ${KEYS.join(", ")}`);
  process.exit(2);
}

const sql = postgres(url, { max: 1, onnotice: () => {} });
try {
  const isId = /^[0-9a-f-]{36}$/i.test(org);
  const [o] = await sql<{ id: string; name: string }[]>`
    SELECT id, name FROM organizations WHERE ${isId ? sql`id = ${org}` : sql`slug = ${org}`}`;
  if (!o) throw new Error(`organisation introuvable : ${org}`);
  // On passe par le module de l'application pour l'audit : il écrit dans tx, chez l'organisation.
  const audit = await import("../src/lib/audit/trail");
  const { pulse } = await import("../src/lib/audit/actor");
  await sql.begin(async (tx) => {
    await tx`SELECT set_config('app.tenant_id', ${o.id}, true)`;
    if (key && value === "--remove") {
      const [old] = await tx<{ value: string }[]>`DELETE FROM entitlement_overrides WHERE key = ${key} RETURNING value`;
      if (old) await audit.record(tx as never, o.id, pulse("operator"), "entitlement.removed", { kind: "entitlement", id: key, name: key },
        audit.changed("value", old.value, ""));
      console.log(old ? `exception ${key} enlevée` : `pas d'exception ${key}`);
    } else if (key) {
      const n = Number(value);
      if (!Number.isInteger(n) || n < 0) throw new Error("la valeur doit être un entier positif (sso : 1 ou 0)");
      if (!reason) throw new Error("dites pourquoi : la raison va au journal d'audit");
      const [old] = await tx<{ value: string }[]>`SELECT value FROM entitlement_overrides WHERE key = ${key}`;
      await tx`INSERT INTO entitlement_overrides (tenant_id, key, value, reason) VALUES (${o.id}, ${key}, ${n}, ${reason})
               ON CONFLICT (tenant_id, key) DO UPDATE SET value = excluded.value, reason = excluded.reason, created_at = now()`;
      await audit.record(tx as never, o.id, pulse("operator"), "entitlement.set", { kind: "entitlement", id: key, name: reason },
        audit.changed("value", old?.value ?? "", String(n)));
      console.log(`${o.name} : ${key} = ${n}`);
    }
    const rows = await tx<{ key: string; value: string; reason: string }[]>`SELECT key, value, reason FROM entitlement_overrides ORDER BY key`;
    console.log(rows.length ? rows.map((r) => `  ${r.key} = ${r.value}  (${r.reason})`).join("\n") : "  aucune exception");
  });
} catch (err) {
  console.error((err as Error).message);
  process.exitCode = 1;
} finally {
  await sql.end();
}
