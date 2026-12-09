import { route, json } from "@/lib/api/http";
import { MonitorsRead } from "@/lib/authz";
import { rangeOf, report } from "@/lib/analytics/report";

// Disponibilité et temps de réponse d'un moniteur : ?from=&to=&bucket=hour|day
export const GET = route<{ monitor_id: string }>(MonitorsRead, async (req, who, { monitor_id }) =>
  json(await report(who.organizationId, rangeOf(new URL(req.url).searchParams), monitor_id)));
