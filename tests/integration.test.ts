// Parcours de bout en bout contre une vraie base Postgres (DATABASE_URL).
// Lancer après npm run migrate. Chaque exécution crée ses propres organisations.
import { unlimited } from "./helpers";
import { afterAll, describe, expect, it } from "vitest";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as members from "../src/lib/identity/members";
import * as keys from "../src/lib/identity/api-keys";
import * as monitors from "../src/lib/monitor/store";
import { claim, runTurn } from "../src/lib/monitor/scheduler";
import { ofSession } from "../src/lib/audit/actor";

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
  return s;
}

describe("identité", () => {
  it("inscription, connexion, refus, choix d'organisation", async () => {
    const a = await auth.signUp({ email: email("ada"), password: PW, organizationName: "Acme", organizationSlug: `acme-${run}` });
    const ada = await session(a.token);
    await unlimited(ada.organizationId);
    expect(ada).toMatchObject({ email: email("ada"), role: "owner", organizationSlug: `acme-${run}`, verified: false });

    await expect(auth.signUp({ email: email("ADA"), password: PW, organizationName: "X", organizationSlug: `x-${run}` }))
      .rejects.toMatchObject({ code: "conflict" });
    await expect(auth.signUp({ email: email("bob"), password: "court", organizationName: "X", organizationSlug: `x-${run}` }))
      .rejects.toMatchObject({ code: "invalid", field: "password" });

    await expect(auth.logIn({ email: email("ada"), password: "wrong password!" })).rejects.toMatchObject({ code: "unauthenticated" });
    await expect(auth.logIn({ email: email("nobody"), password: PW })).rejects.toMatchObject({ code: "unauthenticated" });
    const r = await auth.logIn({ email: email("Ada"), password: PW });
    expect(r.kind).toBe("session");
  });

  it("throttle : 5 essais par email", async () => {
    const e = email("throttled");
    for (let i = 0; i < 5; i++) {
      await expect(auth.logIn({ email: e, password: "nope nope nope" })).rejects.toMatchObject({ code: "unauthenticated" });
    }
    await expect(auth.logIn({ email: e, password: "nope nope nope" })).rejects.toMatchObject({ code: "too_many" });
  });

  it("invitation, rôles, dernier propriétaire, plusieurs organisations", async () => {
    const a = await auth.logIn({ email: email("ada"), password: PW });
    if (a.kind !== "session") throw new Error();
    const ada = await session(a.token);

    const inv = await members.inviteMember(ada, email("bob"), "member");
    const token = new URL(inv.link).searchParams.get("token")!;
    await expect(auth.acceptInvitation({ organizationSlug: `acme-${run}`, token: "faux", password: PW }))
      .rejects.toMatchObject({ code: "invalid" });
    const b = await auth.acceptInvitation({ organizationSlug: `acme-${run}`, token, password: PW });
    const bob = await session(b!.token);
    expect(bob).toMatchObject({ role: "member", verified: true });

    // Un membre ne peut pas inviter un propriétaire, ni même inviter tout court.
    await expect(members.inviteMember(bob, email("eve"), "owner")).rejects.toMatchObject({ code: "forbidden" });

    const list = await members.listMembers(ada);
    expect(list.map((m) => m.role).sort()).toEqual(["member", "owner"]);
    const adaMember = list.find((m) => m.role === "owner")!;
    await expect(members.changeRole(ada, adaMember.id, "admin")).rejects.toMatchObject({ code: "conflict" });
    await expect(members.removeMember(ada, adaMember.id)).rejects.toMatchObject({ code: "conflict" });

    // Bob crée sa propre organisation, et Ada l'y invite : Ada a maintenant le choix.
    const b2 = await auth.signUp({ email: email("bob2"), password: PW, organizationName: "Bobco", organizationSlug: `bobco-${run}` });
    const bob2 = await session(b2.token);
    const inv2 = await members.inviteMember(bob2, email("ada"), "admin");
    await auth.acceptInvitation({ organizationSlug: `bobco-${run}`, token: new URL(inv2.link).searchParams.get("token")!, userId: ada.userId });
    const choose = await auth.logIn({ email: email("ada"), password: PW });
    expect(choose.kind).toBe("choose");
    if (choose.kind !== "choose") return;
    expect(choose.choices.map((c) => c.slug)).toEqual([`acme-${run}`, `bobco-${run}`]);
    const inBobco = await auth.chooseOrganization(choose.choiceToken, `bobco-${run}`);
    if (inBobco.kind !== "session") throw new Error("pas de session");
    expect(await session(inBobco.token)).toMatchObject({ organizationSlug: `bobco-${run}`, role: "admin" });

    // Retirer Bob d'Acme ferme sa session là-bas.
    const bobMember = list.find((m) => m.role === "member")!;
    await members.removeMember(ada, bobMember.id);
    expect(await auth.lookupSession(b!.token)).toBeNull();
  });

  it("réinitialisation du mot de passe", async () => {
    await auth.requestPasswordReset(email("ada"));
    const [row] = await sql<{ n: number }[]>`SELECT count(*)::int AS n FROM email_tokens t JOIN users u ON u.id = t.user_id
      WHERE u.email = ${email("ada")} AND purpose = 'reset'`;
    expect(row.n).toBe(1);
    await expect(auth.resetPassword("faux", "un autre mot de passe")).rejects.toMatchObject({ code: "invalid" });
  });
});

describe("moniteurs et isolation", () => {
  it("CRUD, pagination, RLS, et planificateur", async () => {
    const a = await auth.logIn({ email: email("ada"), password: PW, organizationSlug: `acme-${run}` });
    if (a.kind !== "session") throw new Error();
    const ada = await session(a.token);
    const b = await auth.logIn({ email: email("bob2"), password: PW });
    if (b.kind !== "session") throw new Error();
    const bob = await session(b.token);

    const created: Awaited<ReturnType<typeof monitors.createMonitor>>[] = [];
    for (let i = 0; i < 3; i++) {
      created.push(await monitors.createMonitor(ada.organizationId, { name: `M${i}`, url: "http://127.0.0.1:9/", confirmAfter: i === 0 ? 1 : 2 }, ofSession(ada)));
    }
    const p1 = await monitors.listMonitors(ada.organizationId, { limit: 2 });
    expect(p1.monitors).toHaveLength(2);
    const p2 = await monitors.listMonitors(ada.organizationId, { limit: 2, cursor: p1.nextCursor });
    expect(p2.monitors.map((m) => m.name)).toEqual(["M2"]);
    expect(p2.nextCursor).toBeUndefined();

    // Une autre organisation ne voit rien, même avec le bon ID.
    expect((await monitors.listMonitors(bob.organizationId)).monitors).toHaveLength(0);
    await expect(monitors.getMonitor(bob.organizationId, created[0].id)).rejects.toMatchObject({ code: "not_found" });
    await expect(monitors.deleteMonitor(bob.organizationId, created[0].id, ofSession(bob))).rejects.toMatchObject({ code: "not_found" });
    // Même du SQL brut sous le tenant de Bob ne voit pas les lignes d'Acme.
    const raw = await withTenant(bob.organizationId, (tx) => tx`SELECT id FROM monitors WHERE id = ${created[0].id}`);
    expect(raw).toHaveLength(0);
    // Et sans tenant, rien du tout.
    expect(await sql`SELECT id FROM monitors`).toHaveLength(0);

    const upd = await monitors.updateMonitor(ada.organizationId, created[0].id, { intervalSeconds: 120 }, ofSession(ada));
    expect(upd).toMatchObject({ name: "M0", intervalSeconds: 120 });
    const paused = await monitors.setPaused(ada.organizationId, created[1].id, true, ofSession(ada));
    expect(paused.paused).toBe(true);

    // Le planificateur prend les tours dus (deux : le troisième est en pause).
    process.env.ALLOW_PRIVATE_TARGETS = "1";
    const turns = (await claim({ batch: 100, perTenant: 100, concurrency: 100 }))
      .filter((t) => t.tenant_id === ada.organizationId);
    expect(turns.map((t) => t.monitor_id).sort()).toEqual([created[0].id, created[2].id].sort());
    await Promise.all(turns.map(runTurn));
    const m0 = await monitors.getMonitor(ada.organizationId, created[0].id);
    expect(m0.status).toBe("down"); // M0 est réglé sur confirm_after = 1
    expect((await monitors.getMonitor(ada.organizationId, created[2].id)).status).toBe("unknown"); // M2 : 1 échec sur 2
    const checks = await monitors.listChecks(ada.organizationId, created[0].id);
    expect(checks.checks[0]).toMatchObject({ up: false, error: "la connexion a été refusée" });
    // Le tour suivant est planifié dans l'intervalle, pas tout de suite.
    expect((await claim({ batch: 100, perTenant: 100, concurrency: 100 })).filter((t) => t.tenant_id === ada.organizationId)).toHaveLength(0);
  });

  it("clés API", async () => {
    const a = await auth.logIn({ email: email("ada"), password: PW, organizationSlug: `acme-${run}` });
    if (a.kind !== "session") throw new Error();
    const ada = await session(a.token);
    const k = await keys.createKey(ada, "CI", ["monitors:read"]);
    expect(k.secret).toMatch(/^pulse_[a-z2-7]{12}_[A-Z2-7]{26}$/);
    expect(await keys.authenticateKey(k.secret)).toMatchObject({ organizationId: ada.organizationId, permissions: ["monitors:read"] });
    expect(await keys.authenticateKey(k.secret.slice(0, -1) + (k.secret.endsWith("A") ? "B" : "A"))).toBeNull();
    await keys.revokeKey(ada, k.id);
    expect(await keys.authenticateKey(k.secret)).toBeNull();
  });
});
