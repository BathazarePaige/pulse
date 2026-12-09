import { route, json } from "@/lib/api/http";
import { MonitorsRead } from "@/lib/authz";
import { rangeOf, report } from "@/lib/analytics/report";

// La même chose pour tous les moniteurs de l'organisation ensemble.
export const GET = route(MonitorsRead, async (req, who) =>
  json(await report(who.organizationId, rangeOf(new URL(req.url).searchParams))));
