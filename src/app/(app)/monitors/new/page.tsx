import { requirePermission } from "@/lib/session";
import { MonitorsWrite } from "@/lib/authz";
import { createMonitorAction } from "@/app/actions/monitors";
import { MonitorForm } from "@/components/monitor-form";
import { limitsOf } from "@/lib/billing/entitlements";

export default async function NewMonitorPage() {
  const s = await requirePermission(MonitorsWrite);
  const { minIntervalSeconds } = await limitsOf(s.organizationId);
  return (
    <div className="mx-auto max-w-xl space-y-6">
      <h1 className="text-2xl font-semibold">Nouveau moniteur</h1>
      <div className="card"><MonitorForm action={createMonitorAction} submit="Créer le moniteur" minInterval={minIntervalSeconds} /></div>
    </div>
  );
}
