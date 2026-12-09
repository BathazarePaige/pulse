import { route, json, body } from "@/lib/api/http";
import { monitorJSON, settingsFrom } from "@/lib/api/present";
import { getMonitor, updateMonitor, deleteMonitor } from "@/lib/monitor/store";
import { DEFAULT_INTERVAL, DEFAULT_TIMEOUT } from "@/lib/monitor/monitor";
import { MonitorsRead, MonitorsWrite } from "@/lib/authz";

type P = { monitor_id: string };

export const GET = route<P>(MonitorsRead, async (_req, who, { monitor_id }) =>
  json(monitorJSON(await getMonitor(who.organizationId, monitor_id))),
);

// Seuls les réglages envoyés changent.
export const PATCH = route<P>(MonitorsWrite, async (req, who, { monitor_id }) => {
  const changes = settingsFrom(await body(req));
  return json(monitorJSON(await updateMonitor(who.organizationId, monitor_id, changes, who.actor)));
});

// Déprécié : un réglage absent revient à sa valeur par défaut. Utilisez PATCH.
export const PUT = route<P>(MonitorsWrite, async (req, who, { monitor_id }) => {
  const s = settingsFrom(await body(req));
  const m = await updateMonitor(who.organizationId, monitor_id, {
    name: s.name ?? "", url: s.url ?? "",
    intervalSeconds: s.intervalSeconds ?? DEFAULT_INTERVAL,
    timeoutSeconds: s.timeoutSeconds ?? DEFAULT_TIMEOUT,
    expectedStatus: s.expectedStatus ?? 0,
    confirmAfter: 0,
  }, who.actor);
  return json(monitorJSON(m), 200, {
    Deprecation: "@1797897600", // 2026-12-22
    Sunset: "Fri, 31 Dec 2027 00:00:00 GMT",
    Link: '</v1/monitors/{monitor_id}>; rel="successor-version"',
  });
});

export const DELETE = route<P>(MonitorsWrite, async (_req, who, { monitor_id }) => {
  await deleteMonitor(who.organizationId, monitor_id, who.actor);
  return new Response(null, { status: 204 });
});
