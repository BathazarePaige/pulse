import Link from "next/link";
import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { AuditRead } from "@/lib/authz";
import { listEntries, knownActions } from "@/lib/audit/trail";
import { ago } from "@/components/status";

const ACTIONS: Record<string, string> = {
  "organization.created": "Organisation créée",
  "person.signed_in": "Connexion",
  "member.invited": "Invitation envoyée",
  "invitation.revoked": "Invitation annulée",
  "member.joined": "Membre arrivé",
  "member.role_changed": "Rôle changé",
  "member.removed": "Membre retiré",
  "api_key.created": "Clé API créée",
  "api_key.revoked": "Clé API révoquée",
  "monitor.created": "Moniteur créé",
  "monitor.changed": "Moniteur modifié",
  "monitor.deleted": "Moniteur supprimé",
  "sso.configured": "SSO réglé",
  "sso.removed": "SSO supprimé",
  "audit.exported": "Journal exporté",
};
const KIND: Record<string, string> = { person: "", key: "clé ", pulse: "" };

export default async function AuditPage({ searchParams }: PageProps<"/audit">) {
  const s = await requireSession();
  if (!s.permissions.includes(AuditRead)) redirect("/monitors");
  const q = await searchParams;
  const action = typeof q.action === "string" && q.action ? q.action : undefined;
  const cursor = typeof q.cursor === "string" ? q.cursor : undefined;
  const [page, actions] = await Promise.all([
    listEntries(s.organizationId, { limit: 50, cursor, action }),
    knownActions(s.organizationId),
  ]);
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold">Journal d&apos;audit</h1>
          <p className="mt-1 text-sm text-muted">
            Qui a fait quoi dans {s.organizationName}. Chaque entrée est enchaînée à la précédente par
            un hash, et Pulse signe la chaîne chaque jour : une modification se verrait.
          </p>
        </div>
        <a href="/v1/audit/export" className="btn-ghost" download>Exporter (JSON vérifiable)</a>
      </div>
      <form className="flex items-end gap-2" method="get">
        <div>
          <label htmlFor="action" className="label">Action</label>
          <select id="action" name="action" defaultValue={action ?? ""} className="input">
            <option value="">Toutes</option>
            {actions.map((a) => <option key={a} value={a}>{ACTIONS[a] ?? a}</option>)}
          </select>
        </div>
        <button className="btn-ghost">Filtrer</button>
      </form>
      <section className="card overflow-x-auto">
        <table className="table">
          <thead><tr><th>#</th><th>Quand</th><th>Qui</th><th>Action</th><th>Sur</th><th>Détail</th></tr></thead>
          <tbody>
            {page.entries.map((e) => (
              <tr key={e.seq}>
                <td className="font-mono text-xs text-muted" title={`hash ${e.hash}`}>{e.seq}</td>
                <td className="whitespace-nowrap text-muted" title={e.time}>{ago(new Date(e.time))}</td>
                <td>
                  {KIND[e.actor.kind] ?? ""}{e.actor.name}
                  {e.address && <div className="text-xs text-muted">{e.address}</div>}
                </td>
                <td>{ACTIONS[e.action] ?? e.action}</td>
                <td>{e.target.name ?? e.target.id}</td>
                <td className="text-xs">
                  {e.changes?.map((c) => (
                    <div key={c.field}>
                      <span className="text-muted">{c.field}</span>{" "}
                      {c.before && <><s className="text-muted">{c.before}</s> → </>}{c.after}
                    </div>
                  ))}
                </td>
              </tr>
            ))}
            {page.entries.length === 0 && <tr><td colSpan={6} className="text-muted">Rien pour l&apos;instant.</td></tr>}
          </tbody>
        </table>
      </section>
      {page.nextCursor && (
        <Link className="btn-ghost" href={`/audit?${new URLSearchParams({ ...(action ? { action } : {}), cursor: page.nextCursor })}`}>
          Entrées plus anciennes
        </Link>
      )}
    </div>
  );
}
