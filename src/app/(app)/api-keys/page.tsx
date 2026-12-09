import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { listKeys } from "@/lib/identity/api-keys";
import { APIKeysManage, KEY_SCOPES } from "@/lib/authz";
import { ago } from "@/components/status";
import { CreateKeyForm, RevokeKeyButton } from "./forms";

export default async function ApiKeysPage() {
  const s = await requireSession();
  if (!s.permissions.includes(APIKeysManage)) redirect("/monitors");
  const keys = await listKeys(s);
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Clés API</h1>
        <p className="mt-1 text-sm text-muted">
          Pour l&apos;API publique : <code className="font-mono">Authorization: Bearer pulse_…</code> sur{" "}
          <code className="font-mono">/v1/monitors</code>.
        </p>
      </div>
      <section className="card">
        <h2 className="mb-3 font-semibold">Nouvelle clé</h2>
        <CreateKeyForm scopes={KEY_SCOPES} />
      </section>
      <section className="card overflow-x-auto">
        <h2 className="mb-3 font-semibold">Clés actives</h2>
        {keys.length === 0 ? <p className="text-sm text-muted">Aucune clé.</p> : (
          <table className="table">
            <thead><tr><th>Nom</th><th>Préfixe</th><th>Permissions</th><th>Dernier usage</th><th>Expire</th><th /></tr></thead>
            <tbody>
              {keys.map((k) => (
                <tr key={k.id}>
                  <td className="font-medium">{k.name}</td>
                  <td className="font-mono text-xs">{k.prefix}</td>
                  <td className="text-xs">{k.scopes.join(", ")}</td>
                  <td className="text-muted">{ago(k.lastUsedAt)}</td>
                  <td className="text-muted">{k.expiresAt ? ago(k.expiresAt) : "jamais"}</td>
                  <td><RevokeKeyButton id={k.id} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </div>
  );
}
