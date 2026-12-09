import { route, json } from "@/lib/api/http";
import { AuditRead } from "@/lib/authz";
import { listEntries } from "@/lib/audit/trail";

// Le journal d'audit, les entrées les plus récentes d'abord, par pages.
export const GET = route(AuditRead, async (req, who) => {
  const q = new URL(req.url).searchParams;
  const page = await listEntries(who.organizationId, {
    limit: Number(q.get("limit") ?? 50),
    cursor: q.get("cursor"),
    action: q.get("action") ?? undefined,
    actor: q.get("actor") ?? undefined,
  });
  return json({ entries: page.entries, next_cursor: page.nextCursor });
});
