// Alertes de bout en bout contre la base : panne confirmée, regroupement,
// préférences, envoi et boîte de réception.
import { pulse } from "../src/lib/audit/actor";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as members from "../src/lib/identity/members";
import * as monitors from "../src/lib/monitor/store";
import { runTurn } from "../src/lib/monitor/scheduler";
import { sendDue } from "../src/lib/notify/sender";
import * as inbox from "../src/lib/notify/inbox";

const run = Math.random().toString(36).slice(2, 8);
const PW = "correct horse battery";
const email = (who: string) => `${who}-${run}@notify.test`;

beforeAll(() => { process.env.ALLOW_PRIVATE_TARGETS = "1"; });
afterAll(async () => {
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@notify.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

const due = (id: string) => sql`UPDATE schedule SET due_at = now(), claimed_until = NULL WHERE monitor_id = ${id}`;
const turn = async (tenant: string, id: string) => { await due(id); await runTurn({ monitor_id: id, tenant_id: tenant }); };
// Ferme les notifications ouvertes et rend leurs envois dus, comme si le temps avait passé.
const closeAll = (tenant: string) => withTenant(tenant, async (tx) => {
  await tx`UPDATE notifications SET open_until = now() - interval '1 second' WHERE open_until IS NOT NULL`;
  await tx`UPDATE sends SET due_at = now() WHERE tenant_id = ${tenant}`;
});

describe("alertes", () => {
  it("panne confirmée, regroupée, envoyée, et retour", async () => {
    const a = await auth.signUp({ email: email("ada"), password: PW, organizationName: "Notif", organizationSlug: `notif-${run}` });
    const ada = (await auth.lookupSession(a.token))!;
    const inv = await members.inviteMember(ada, email("bob"), "member");
    const b = await auth.acceptInvitation({ organizationSlug: `notif-${run}`, token: new URL(inv.link).searchParams.get("token")!, password: PW });
    const bob = (await auth.lookupSession(b!.token))!;
    // Bob ne veut pas d'email, seulement l'alerte dans Pulse.
    await inbox.setPreference(bob, "monitors", "email", false);
    await expect(inbox.setPreference(bob, "nope", "email", false)).rejects.toMatchObject({ code: "invalid" });

    const t = ada.organizationId;
    const m1 = await monitors.createMonitor(t, { name: "API", url: "http://127.0.0.1:1/" }, pulse("test"));
    const m2 = await monitors.createMonitor(t, { name: "Site", url: "http://127.0.0.1:1/" }, pulse("test"));

    await turn(t, m1.id);
    expect((await monitors.getMonitor(t, m1.id)).status).toBe("unknown");
    expect(await withTenant(t, (tx) => tx`SELECT 1 FROM notifications`)).toHaveLength(0);

    await turn(t, m1.id);
    await turn(t, m2.id);
    await turn(t, m2.id);
    expect((await monitors.getMonitor(t, m1.id)).status).toBe("down");

    // Deux pannes ensemble : une seule notification, qui les nomme toutes les deux.
    const notes = await withTenant(t, (tx) => tx<{ kind: string; data: { monitors: { name: string }[] } }[]>`SELECT kind, data FROM notifications`);
    expect(notes).toHaveLength(1);
    expect(notes[0].data.monitors.map((x) => x.name)).toEqual(["API", "Site"]);
    // Ada : email + Pulse. Bob : Pulse seulement.
    const deliveries = await withTenant(t, (tx) => tx<{ address: string; channel: string }[]>`
      SELECT address, channel FROM deliveries ORDER BY address, channel`);
    expect(deliveries).toEqual([
      { address: email("ada"), channel: "email" }, { address: email("ada"), channel: "inbox" },
      { address: email("bob"), channel: "inbox" },
    ]);

    // Encore ouverte : rien ne part.
    await withTenant(t, (tx) => tx`UPDATE sends SET due_at = now() WHERE tenant_id = ${t}`);
    await sendDue();
    expect(await inbox.unreadCount(bob)).toBe(0);

    await closeAll(t);
    await sendDue();
    const box = await inbox.listInbox(bob);
    expect(box).toHaveLength(1);
    expect(box[0].title).toBe("Notif : 2 moniteurs sont down");
    expect(await inbox.unreadCount(ada)).toBe(1);
    const sent = await withTenant(t, (tx) => tx<{ status: string }[]>`SELECT status FROM deliveries`);
    expect(sent.every((d) => d.status === "sent")).toBe(true);

    // Lu.
    await inbox.markRead(bob, box[0].id);
    expect(await inbox.unreadCount(bob)).toBe(0);

    // Retour : API revient, une alerte « revenu ».
    await withTenant(t, (tx) => tx`UPDATE monitors SET url = 'http://127.0.0.1:8099/' WHERE id = ${m1.id}`);
    const { createServer } = await import("node:http");
    const srv = createServer((_q, r) => r.end("ok")).listen(8099, "127.0.0.1");
    try {
      await turn(t, m1.id);
    } finally {
      srv.close();
    }
    expect((await monitors.getMonitor(t, m1.id)).status).toBe("up");
    await closeAll(t);
    await sendDue();
    const after = await inbox.listInbox(bob);
    expect(after[0].title).toBe("Notif : API est revenu");
    expect(after[0].body).toMatch(/^API répond de nouveau, après \d+ secondes? de panne\.$/);
  });
});
