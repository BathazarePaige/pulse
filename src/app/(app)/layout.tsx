import { Suspense } from "react";
import Link from "next/link";
import { requireSession } from "@/lib/session";
import { myOrganizations } from "@/lib/identity/auth";
import { logOutAction, switchOrganizationAction } from "@/app/actions/auth";
import { MembersRead, APIKeysManage, OrganizationManage, AuditRead, WebhooksManage } from "@/lib/authz";
import { unreadCount } from "@/lib/notify/inbox";
import { InboxBadge } from "@/components/inbox-badge";

export default function AppLayout({ children }: LayoutProps<"/">) {
  return (
    <>
      <Suspense fallback={<header className="h-[57px] border-b border-line bg-surface" />}>
        <Header />
      </Suspense>
      <main className="mx-auto w-full max-w-5xl flex-1 px-4 py-8">{children}</main>
    </>
  );
}

// L'en-tête lit la session : il arrive en streaming, et le reste de la page n'attend pas.
async function Header() {
  const s = await requireSession();
  const [orgs, unread] = await Promise.all([myOrganizations(s.userId), unreadCount(s)]);
  const nav = [
    { href: "/monitors", label: "Moniteurs", show: true },
    { href: "/team", label: "Équipe", show: s.permissions.includes(MembersRead) },
    { href: "/api-keys", label: "Clés API", show: s.permissions.includes(APIKeysManage) },
    { href: "/audit", label: "Journal", show: s.permissions.includes(AuditRead) },
    { href: "/settings/webhooks", label: "Webhooks", show: s.permissions.includes(WebhooksManage) },
    { href: "/settings/sso", label: "SSO", show: s.permissions.includes(OrganizationManage) },
    { href: "/billing", label: "Facturation", show: s.permissions.includes(OrganizationManage) },
  ];
  return (
    <>
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <Link href="/monitors" className="flex items-center gap-2 font-semibold">
            <span className="size-2.5 rounded-full bg-accent" aria-hidden /> Pulse
          </Link>
          <nav className="flex gap-4 text-sm">
            {nav.filter((n) => n.show).map((n) => (
              <Link key={n.href} href={n.href} className="text-muted hover:text-foreground">{n.label}</Link>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-3 text-sm">
            <InboxBadge initial={unread} />
            {orgs.length > 1 ? (
              <form action={switchOrganizationAction} className="flex items-center gap-1">
                <label htmlFor="org" className="sr-only">Organisation</label>
                <select id="org" name="organization_slug" defaultValue={s.organizationSlug}
                  className="rounded-md border border-line bg-surface px-2 py-1">
                  {orgs.map((o) => <option key={o.slug} value={o.slug}>{o.name}</option>)}
                </select>
                <button className="btn-ghost">Changer</button>
              </form>
            ) : (
              <span className="font-medium">{s.organizationName}</span>
            )}
            <Link href="/settings/security" className="text-muted hover:text-foreground" >Sécurité</Link>
            <span className="text-muted" title={s.email}>{s.role}</span>
            <form action={logOutAction}><button className="text-muted hover:text-foreground">Déconnexion</button></form>
          </div>
        </div>
      </header>
      {!s.verified && (
        <div className="bg-accent/10 px-4 py-2 text-center text-sm">
          Vérifiez votre adresse {s.email} avec le lien que nous vous avons envoyé.
        </div>
      )}
    </>
  );
}
