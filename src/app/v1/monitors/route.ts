import { route, json, body, problem } from "@/lib/api/http";
import { monitorJSON, settingsFrom } from "@/lib/api/present";
import { once, KeyReused, KeyInFlight } from "@/lib/api/idempotency";
import { createMonitor, listMonitors } from "@/lib/monitor/store";
import { MonitorsRead, MonitorsWrite } from "@/lib/authz";

export const GET = route(MonitorsRead, async (req, who) => {
  const q = new URL(req.url).searchParams;
  const limit = q.has("limit") ? Number(q.get("limit")) : undefined;
  const page = await listMonitors(who.organizationId, { limit, cursor: q.get("cursor") });
  return json({ monitors: page.monitors.map(monitorJSON), next_cursor: page.nextCursor });
});

export const POST = route(MonitorsWrite, async (req, who) => {
  const b = await body(req);
  const settings = settingsFrom(b);
  try {
    const res = await once(who.organizationId, req.headers.get("idempotency-key"), b, async (tx) => ({
      status: 201,
      body: monitorJSON(await createMonitor(who.organizationId, settings, who.actor, tx)),
    }));
    return json(res.body, res.status, res.replayed ? { "Idempotent-Replayed": "true" } : {});
  } catch (err) {
    if (err instanceof KeyReused) return problem(422, "cette Idempotency-Key a servi pour une autre requête");
    if (err instanceof KeyInFlight) return problem(409, "une requête avec cette Idempotency-Key est en cours");
    throw err;
  }
});
