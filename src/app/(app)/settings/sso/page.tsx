import { requirePermission } from "@/lib/session";
import { OrganizationManage } from "@/lib/authz";
import { getConnection, callbackUrl } from "@/lib/identity/sso";
import { SSOForm } from "./form";

export default async function SSOPage() {
  const s = await requirePermission(OrganizationManage);
  const conn = await getConnection(s);
  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">SSO</h1>
        <p className="mt-1 text-sm text-muted">
          Les membres de {s.organizationName} se connectent par votre fournisseur d&apos;identité
          OpenID Connect : Google Workspace, Microsoft Entra, Okta, Keycloak…
        </p>
      </div>
      <section className="card space-y-2 text-sm">
        <h2 className="font-semibold">Chez votre fournisseur</h2>
        <p>Créez une application web OpenID Connect, avec cette adresse de redirection :</p>
        <code className="block break-all rounded-md bg-background px-3 py-2 font-mono">{callbackUrl()}</code>
        <p className="text-muted">
          Vos membres se connectent ensuite depuis la page de connexion, avec le slug
          <code className="mx-1 font-mono">{s.organizationSlug}</code>.
        </p>
      </section>
      <SSOForm conn={conn} />
    </div>
  );
}
