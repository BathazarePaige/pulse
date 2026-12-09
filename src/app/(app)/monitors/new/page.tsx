import { requirePermission } from "@/lib/session";
import { MonitorsWrite } from "@/lib/authz";
import { createMonitorAction } from "@/app/actions/monitors";
import { MonitorForm } from "@/components/monitor-form";

export default async function NewMonitorPage() {
  await requirePermission(MonitorsWrite);
  return (
    <div className="mx-auto max-w-xl space-y-6">
      <h1 className="text-2xl font-semibold">Nouveau moniteur</h1>
      <div className="card"><MonitorForm action={createMonitorAction} submit="Créer le moniteur" /></div>
    </div>
  );
}
