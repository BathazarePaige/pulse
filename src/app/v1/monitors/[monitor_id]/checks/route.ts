import { route, json } from "@/lib/api/http";
import { checkJSON } from "@/lib/api/present";
import { listChecks, runCheck } from "@/lib/monitor/store";
import { MonitorsRead, MonitorsWrite } from "@/lib/authz";

type P = { monitor_id: string };

// Les vérifications d'un moniteur, les plus récentes d'abord.
export const GET = route<P>(MonitorsRead, async (req, who, { monitor_id }) => {
  const q = new URL(req.url).searchParams;
  const limit = q.has("limit") ? Number(q.get("limit")) : undefined;
  const page = await listChecks(who.organizationId, monitor_id, { limit, cursor: q.get("cursor") });
  return json({ checks: page.checks.map(checkJSON), next_cursor: page.nextCursor });
});

// Lance une vérification tout de suite (RunCheck dans monitors.proto).
export const POST = route<P>(MonitorsWrite, async (_req, who, { monitor_id }) =>
  json(checkJSON(await runCheck(who.organizationId, monitor_id)), 201),
"POST /v1/monitors/[monitor_id]/checks");
