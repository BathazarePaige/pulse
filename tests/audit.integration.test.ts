// Journal d'audit de bout en bout, contre une vraie base.
import { unlimited } from "./helpers";
import { afterAll, describe, expect, it } from "vitest";
import postgres from "postgres";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as members from "../src/lib/identity/members";
import * as keys from "../src/lib/identity/api-keys";
import * as monitors from "../src/lib/monitor/store";
import { ofSession } from "../src/lib/audit/actor";
import { exportTrail, listEntries, signCheckpoints, recordNow, changed } from "../src/lib/audit/trail";
import { walk } from "../src/lib/audit/chain";

const run = Math.random().toString(36).slice(2, 8);
const PW = "correct horse battery";
const email = (who: string) => `${who}-${run}@acme.test`;

afterAll(async () => {
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@acme.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

async function session(token: string) {
  const s = await auth.lookupSession(token);
  if (!s) throw new Error("pas de session");
  return { ...s, origin: { address: "203.0.113.7", client: "vitest" } };
}

describe("journal d'audit", () => {
  it("trace les actions, s'enchaîne, se signe et s'exporte vérifiable", async () => {
    const a = await auth.signUp({ email: email("ada"), password: PW, organizationName: "Acme", organizationSlug: `acme-${run}` });
    const ada = await session(a.token);
    await unlimited(ada.organizationId);
    const b = await auth.signUp({ email: email("bob"), password: PW, organizationName: "Bobco", organizationSlug: `bob-${run}` });
    const bob = await session(b.token);

    const m = await monitors.createMonitor(ada.organizationId, { name: "API", url: "https://example.com/" }, ofSession(ada));
    await monitors.updateMonitor(ada.organizationId, m.id, { intervalSeconds: 300 }, ofSession(ada));
    await monitors.setPaused(ada.organizationId, m.id, true, ofSession(ada));
    await monitors.deleteMonitor(ada.organizationId, m.id, ofSession(ada));
    const inv = await members.inviteMember(ada, email("cy"), "member");
    await members.revokeInvitation(ada, inv.id);
    const k = await keys.createKey(ada, "CI", ["monitors:read"]);
    await keys.revokeKey(ada, k.id);
    // Une action qui échoue ne laisse pas de trace.
    await expect(monitors.updateMonitor(ada.organizationId, m.id, { name: "x" }, ofSession(ada))).rejects.toMatchObject({ code: "not_found" });
    // Un secret n'entre jamais.
    await expect(recordNow(ada.organizationId, ofSession(ada), "x", { kind: "x", id: "1" }, changed("client_secret", "", "s")))
      .rejects.toThrow(/secret/);

    const { entries } = await listEntries(ada.organizationId, { limit: 100 });
    expect(entries.map((e) => e.action).reverse()).toEqual([
      "organization.created", "member.joined", "person.signed_in",
      "monitor.created", "monitor.changed", "monitor.changed", "monitor.deleted",
      "member.invited", "invitation.revoked", "api_key.created", "api_key.revoked",
    ]);
    const changedInterval = entries.find((e) => e.action === "monitor.changed" && e.changes?.[0].field === "interval_seconds")!;
    expect(changedInterval).toMatchObject({
      actor: { kind: "person", id: ada.userId, name: email("ada") }, address: "203.0.113.7", client: "vitest",
      target: { kind: "monitor", id: m.id, name: "API" }, changes: [{ field: "interval_seconds", before: "60", after: "300" }],
    });
    expect(entries.find((e) => e.action === "api_key.created")!.target.id).toBe(k.prefix);
    // Filtres et pages.
    expect((await listEntries(ada.organizationId, { action: "monitor.changed" })).entries).toHaveLength(2);
    const p1 = await listEntries(ada.organizationId, { limit: 4 });
    const p2 = await listEntries(ada.organizationId, { limit: 4, cursor: p1.nextCursor });
    expect(p2.entries[0].seq).toBe(p1.entries[3].seq - 1);
    // Chaque organisation a sa chaîne, et ne voit que la sienne.
    expect((await listEntries(bob.organizationId)).entries.map((e) => e.seq).sort()).toEqual([1, 2, 3]);

    // Le worker signe la tête ; pas deux fois le même jour. (Le test du ménage, qui tourne
    // en parallèle, peut avoir signé avant nous : on compte les points, pas les appels.)
    await signCheckpoints();
    await monitors.createMonitor(ada.organizationId, { name: "Site", url: "https://example.org/" }, ofSession(ada));
    const [{ n }] = await withTenant(ada.organizationId, (tx) => tx<{ n: number }[]>`SELECT count(*)::int AS n FROM audit_checkpoints`);
    expect(n).toBe(1);
    await signCheckpoints();
    expect((await withTenant(ada.organizationId, (tx) => tx<{ n: number }[]>`SELECT count(*)::int AS n FROM audit_checkpoints`))[0].n).toBe(n);

    const exp = JSON.parse(JSON.stringify(await exportTrail(ada.organizationId, ofSession(ada))));
    expect(exp.links).toHaveLength(12);
    expect(exp.checkpoints).toHaveLength(1);
    expect(walk(exp.links, exp.checkpoints, exp.keys)).toEqual({ broken: null, entries: 12, signed: 1 });
    expect((await listEntries(ada.organizationId, { limit: 1 })).entries[0].action).toBe("audit.exported");

    // Une entrée réécrite, même avec tous les hashes recalculés, ne passe pas.
    const forged = structuredClone(exp);
    forged.links[3].entry.changes = [];
    expect(walk(forged.links, forged.checkpoints, forged.keys).broken).toMatchObject({ seq: 4 });
    const removed = structuredClone(exp);
    removed.links.splice(5, 1);
    expect(walk(removed.links, removed.checkpoints, removed.keys).broken).toMatchObject({ seq: 6 });
    const badSig = structuredClone(exp);
    badSig.checkpoints[0].seq = 3;
    expect(walk(badSig.links, badSig.checkpoints, badSig.keys).broken?.why).toMatch(/signature/);
  });

  it("une entrée n'est ni modifiée ni supprimée, même par le propriétaire des tables", async () => {
    await expect(sql`UPDATE audit_entries SET action = 'x'`).rejects.toMatchObject({ code: "42501" });
    const owner = postgres(process.env.MIGRATION_DATABASE_URL!, { max: 1, onnotice: () => {} });
    // Le propriétaire aussi est sous Row-Level Security : il entre dans une organisation qui a un journal.
    const [{ tenant_id }] = await sql<{ tenant_id: string }[]>`SELECT tenant_id FROM audit_heads WHERE seq > 0 LIMIT 1`;
    const asOwner = (q: string) => owner.begin(async (tx) => {
      await tx`SELECT set_config('app.tenant_id', ${tenant_id}, true)`;
      return tx.unsafe(q);
    });
    try {
      await expect(asOwner("UPDATE audit_entries SET action = 'x' WHERE seq = 1")).rejects.toThrow(/jamais modifiées/);
      await expect(asOwner("DELETE FROM audit_entries WHERE seq = 1")).rejects.toThrow(/jamais modifiées/);
      await expect(asOwner("TRUNCATE audit_entries")).rejects.toThrow(/jamais modifiées/);
    } finally {
      await owner.end();
    }
  });
});
