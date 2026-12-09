// Vérifie un export du journal d'audit, hors ligne : la chaîne de hash entrée par
// entrée, et les points de contrôle signés par Pulse.
//   npm run audit:verify -- pulse-audit-2026-12-09.json [clé-publique.pem]
// Sans clé donnée, on prend celle de l'export : comparez-la à celle que Pulse publie.
import { readFileSync } from "node:fs";
import { walk } from "../src/lib/audit/chain";
import type { Export } from "../src/lib/audit/trail";

const [file, pem] = process.argv.slice(2);
if (!file) {
  console.error("usage : npm run audit:verify -- export.json [clé-publique.pem]");
  process.exit(2);
}
const exp = JSON.parse(readFileSync(file, "utf8")) as Export;
const keys = pem ? Object.fromEntries(Object.keys(exp.keys).map((k) => [k, readFileSync(pem, "utf8")])) : exp.keys;
const r = walk(exp.links, exp.checkpoints, keys);
if (r.broken) {
  console.error(`✗ entrée ${r.broken.seq} : ${r.broken.why}`);
  process.exit(1);
}
console.log(`✓ ${r.entries} entrées enchaînées, ${r.signed} point(s) de contrôle signé(s) d'accord.`);
