import { route, json } from "@/lib/api/http";
import { monitorJSON } from "@/lib/api/present";
import { setPaused } from "@/lib/monitor/store";
import { MonitorsWrite } from "@/lib/authz";

export const POST = route<{ monitor_id: string }>(MonitorsWrite, async (_req, who, { monitor_id }) =>
  json(monitorJSON(await setPaused(who.organizationId, monitor_id, false, who.actor))),
);
