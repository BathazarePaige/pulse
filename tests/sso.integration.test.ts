// SSO OIDC de bout en bout, contre une vraie base et un faux fournisseur local.
import { unlimited } from "./helpers";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as sso from "../src/lib/identity/sso";
import { startMockProvider, followAuthorize } from "./oidc-mock";

process.env.ALLOW_PRIVATE_TARGETS = "1"; // le faux fournisseur écoute sur 127.0.0.1
const run = Math.random().toString(36).slice(2, 8);
const PW = "correct horse battery";
const email = (who: string) => `${who}-${run}@acme.test`;
let idp: Awaited<ReturnType<typeof startMockProvider>>;

beforeAll(async () => { idp = await startMockProvider("pulse-client", "s3cret"); });
afterAll(async () => {
  await idp.close();
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@acme.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

async function session(token: string) {
  const s = await auth.lookupSession(token);
  if (!s) throw new Error("pas de session");
  return s;
}

async function loginThroughProvider(slug: string) {
  return sso.finishSSO(await followAuthorize(await sso.startSSO(slug)));
}

describe("SSO", () => {
  it("réglage, première connexion, SSO obligatoire, refus", async () => {
    const a = await auth.signUp({ email: email("owner"), password: PW, organizationName: "Acme", organizationSlug: `acme-${run}` });
    const owner = await session(a.token);
    await unlimited(owner.organizationId);
    const b = await auth.signUp({ email: email("other"), password: PW, organizationName: "Other", organizationSlug: `other-${run}` });

    await expect(sso.startSSO(`acme-${run}`)).rejects.toMatchObject({ code: "not_found" });
    await expect(sso.setConnection(owner, { issuer: "http://127.0.0.1:1", clientId: "x", clientSecret: "y",
      defaultRole: "member", allowedDomains: "", enforced: false })).rejects.toMatchObject({ field: "issuer" });
    await sso.setConnection(owner, { issuer: idp.issuer, clientId: "pulse-client", clientSecret: "s3cret",
      defaultRole: "member", allowedDomains: "acme.test", enforced: false });
    const [row] = await withTenant(owner.organizationId, (tx) => tx<{ s: Buffer }[]>`SELECT client_secret_sealed AS s FROM sso_connections`);
    expect(row.s.toString("latin1")).not.toContain("s3cret");
    expect(await sso.getConnection(owner)).toMatchObject({ issuer: idp.issuer, clientId: "pulse-client", allowedDomains: ["acme.test"] });

    // Première connexion : un compte, sans mot de passe, membre avec le rôle par défaut.
    idp.state.next = { sub: `sub-ada-${run}`, email: email("Ada") };
    const s1 = await session((await loginThroughProvider(`acme-${run}`)).token);
    expect(s1).toMatchObject({ email: email("ada"), role: "member", via: "sso", organizationSlug: `acme-${run}`, verified: true });
    // La deuxième fois, le même compte, même si l'email a changé chez le fournisseur.
    idp.state.next = { sub: `sub-ada-${run}`, email: email("ada.lovelace") };
    const s2 = await session((await loginThroughProvider(`acme-${run}`)).token);
    expect(s2.userId).toBe(s1.userId);
    await expect(auth.logIn({ email: email("ada"), password: PW })).rejects.toMatchObject({ code: "unauthenticated" });

    // L'adresse d'un compte Pulse existant n'est pas reprise par le fournisseur d'une autre organisation.
    idp.state.next = { sub: `sub-other-${run}`, email: email("other") };
    await expect(loginThroughProvider(`acme-${run}`)).rejects.toMatchObject({ message: sso.SSO_ERRORS.exists });
    // Domaine refusé, email non vérifié, nonce faux, état rejoué.
    idp.state.next = { sub: "x", email: `x-${run}@evil.test` };
    await expect(loginThroughProvider(`acme-${run}`)).rejects.toMatchObject({ message: sso.SSO_ERRORS.domain });
    idp.state.next = { sub: "y", email: email("y"), email_verified: false };
    await expect(loginThroughProvider(`acme-${run}`)).rejects.toMatchObject({ message: sso.SSO_ERRORS.refused });
    idp.state.next = { sub: `sub-ada-${run}`, email: email("ada") };
    idp.state.tamperNonce = true;
    await expect(loginThroughProvider(`acme-${run}`)).rejects.toMatchObject({ message: sso.SSO_ERRORS.refused });
    idp.state.tamperNonce = false;
    const back = await followAuthorize(await sso.startSSO(`acme-${run}`));
    await sso.finishSSO(back);
    await expect(sso.finishSSO(back)).rejects.toMatchObject({ message: sso.SSO_ERRORS.expired });

    // Un membre invité par mot de passe, puis le SSO rendu obligatoire.
    const bob = await auth.signUp({ email: email("bob"), password: PW, organizationName: "Bob", organizationSlug: `bob-${run}` });
    const [{ id: acmeId }] = await sql<{ id: string }[]>`SELECT id FROM organizations WHERE slug = ${`acme-${run}`}`;
    await sql.begin(async (tx) => {
      await tx`SELECT set_config('app.tenant_id', ${acmeId}, true)`;
      await tx`INSERT INTO members (id, tenant_id, user_id, email, role)
               SELECT gen_random_uuid(), ${acmeId}, id, email, 'admin' FROM users WHERE email = ${email("bob")}`;
    });
    const bobIn = await auth.logIn({ email: email("bob"), password: PW, organizationSlug: `acme-${run}` });
    if (bobIn.kind !== "session") throw new Error("attendu : session");
    await sso.setConnection(owner, { issuer: idp.issuer, clientId: "pulse-client", clientSecret: "",
      defaultRole: "member", allowedDomains: "acme.test", enforced: true });
    expect(await auth.lookupSession(bobIn.token)).toBeNull(); // sa session par mot de passe est fermée
    expect(await auth.lookupSession(a.token)).not.toBeNull(); // pas celle de l'owner
    await expect(auth.logIn({ email: email("bob"), password: PW, organizationSlug: `acme-${run}` }))
      .rejects.toMatchObject({ code: "forbidden" });
    await expect(auth.switchOrganization(bob.token, `acme-${run}`)).rejects.toMatchObject({ code: "forbidden" });
    expect((await auth.logIn({ email: email("owner"), password: PW })).kind).toBe("session");
    // Le SSO de Bob, par son adresse de membre : il entre, avec son rôle d'admin.
    idp.state.next = { sub: `sub-bob-${run}`, email: email("bob") };
    expect(await session((await loginThroughProvider(`acme-${run}`)).token)).toMatchObject({ role: "admin", via: "sso" });

    // Un membre ne règle pas le SSO ; une autre organisation ne voit pas cette connexion.
    await expect(sso.removeConnection(s1)).rejects.toMatchObject({ code: "forbidden" });
    expect(await sso.getConnection(await session(b.token))).toBeNull();
    await sso.removeConnection(owner);
    expect((await auth.logIn({ email: email("bob"), password: PW, organizationSlug: `acme-${run}` })).kind).toBe("session");
  });
});
