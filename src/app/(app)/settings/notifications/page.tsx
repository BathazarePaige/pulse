import { requireSession } from "@/lib/session";
import { getPreferences } from "@/lib/notify/inbox";
import { CHANNELS, CHANNEL_LABEL, topicsFor } from "@/lib/notify/kinds";
import { Toggle } from "./toggle";

export default async function NotificationSettingsPage() {
  const s = await requireSession();
  const prefs = await getPreferences(s);
  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Réglages des notifications</h1>
        <p className="mt-1 text-sm text-muted">
          Pour vous seul, dans {s.organizationName}. Les emails partent à {s.email}.
        </p>
      </div>
      <section className="card overflow-x-auto">
        <table className="table">
          <thead>
            <tr><th>Sujet</th>{CHANNELS.map((c) => <th key={c} className="text-center">{CHANNEL_LABEL[c]}</th>)}</tr>
          </thead>
          <tbody>
            {topicsFor(s.role).map((t) => (
              <tr key={t.name}>
                <td>{t.label}</td>
                {CHANNELS.map((c) => {
                  const p = prefs.find((x) => x.topic === t.name && x.channel === c)!;
                  return (
                    <td key={c} className="text-center">
                      <Toggle topic={t.name} channel={c} enabled={p.enabled} disabled={p.required}
                        label={`${t.label}, ${CHANNEL_LABEL[c]}`} />
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </section>
      <p className="text-sm text-muted">
        Un moniteur est déclaré down après plusieurs échecs de suite (réglable sur chaque moniteur), et les
        pannes qui arrivent ensemble sont regroupées en un seul message. La facturation ne se coupe pas :
        un paiement raté ou une échéance proche doit être su. Le rapport hebdomadaire part le lundi matin.
      </p>
    </div>
  );
}
