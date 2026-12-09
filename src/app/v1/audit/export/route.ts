import { route } from "@/lib/api/http";
import { AuditRead } from "@/lib/authz";
import { exportTrail } from "@/lib/audit/trail";

// Tout le journal, avec les hashes, les points de contrôle signés et la clé publique :
// vérifiable hors ligne avec `npm run audit:verify -- fichier.json`.
export const GET = route(AuditRead, async (_req, who) => {
  const out = await exportTrail(who.organizationId, who.actor);
  const day = out.exported_at.slice(0, 10);
  return new Response(JSON.stringify(out, null, 1), {
    headers: {
      "Content-Type": "application/json",
      "Content-Disposition": `attachment; filename="pulse-audit-${day}.json"`,
      "Cache-Control": "no-store",
    },
  });
}, "GET /v1/audit/export");
