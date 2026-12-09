// Double authentification de bout en bout contre une vraie base (DATABASE_URL).
import { afterAll, describe, expect, it } from "vitest";
import { sql } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as twoFactor from "../src/lib/identity/two-factor";
import { codeAt, PERIOD } from "../src/lib/identity/totp";

const run = Math.random().toString(36).slice(2, 8);
const PW = "correct horse battery";
const EMAIL = `tf-${run}@acme.test`;
const now = (shift = 0) => codeAtStep(Math.floor(Date.now() / 1000 / PERIOD) + shift);
let secret = "";
const codeAtStep = (step: number) => codeAt(secret, step);

afterAll(async () => {
  await sql`DELETE FROM users WHERE email = ${EMAIL}`;
  await sql`DELETE FROM organizations WHERE slug = ${"tf-" + run}`;
  await sql.end();
});

describe("double authentification", () => {
  it("inscription, connexion en deux temps, codes de secours, désactivation", async () => {
    const a = await auth.signUp({ email: EMAIL, password: PW, organizationName: "TF", organizationSlug: `tf-${run}` });
    const me = (await auth.lookupSession(a.token))!;
    expect(me.secondFactor).toBe(false);

    ({ secret } = await twoFactor.enroll(me.userId, EMAIL));
    await expect(twoFactor.confirm(me.userId, "000000")).rejects.toMatchObject({ code: "invalid" });
    const codes = await twoFactor.confirm(me.userId, now(-1));
    expect(codes).toHaveLength(10);
    expect(await twoFactor.status(me.userId)).toEqual({ enabled: true, recoveryCodesLeft: 10 });
    const [row] = await sql<{ totp_secret: Buffer }[]>`SELECT totp_secret FROM users WHERE id = ${me.userId}`;
    expect(row.totp_secret.toString("latin1")).not.toContain(secret);

    // Le mot de passe ne suffit plus.
    const r = await auth.logIn({ email: EMAIL, password: PW });
    expect(r.kind).toBe("pending");
    if (r.kind !== "pending") return;
    await expect(auth.finishLogIn(r.pendingToken, "000000")).rejects.toMatchObject({ code: "invalid" });
    // Le code déjà vu à la confirmation ne repasse pas.
    await expect(auth.finishLogIn(r.pendingToken, now(-1))).rejects.toMatchObject({ code: "invalid" });
    const s = await auth.finishLogIn(r.pendingToken, now());
    expect((await auth.lookupSession(s.token))!.secondFactor).toBe(true);
    // Le jeton en attente ne sert qu'une fois.
    await expect(auth.finishLogIn(r.pendingToken, now(1))).rejects.toMatchObject({ code: "unauthenticated" });

    // Un code de secours, une seule fois.
    const r2 = await auth.logIn({ email: EMAIL, password: PW });
    if (r2.kind !== "pending") throw new Error("attendu : pending");
    await auth.finishLogIn(r2.pendingToken, codes[0].toLowerCase());
    const r3 = await auth.logIn({ email: EMAIL, password: PW });
    if (r3.kind !== "pending") throw new Error("attendu : pending");
    await expect(auth.finishLogIn(r3.pendingToken, codes[0])).rejects.toMatchObject({ code: "invalid" });
    expect((await twoFactor.status(me.userId)).recoveryCodesLeft).toBe(9);

    const fresh = await twoFactor.regenerateRecoveryCodes(me.userId, codes[1]);
    expect(fresh).toHaveLength(10);
    await expect(twoFactor.disable(me.userId, codes[2])).rejects.toMatchObject({ code: "invalid" });
    await twoFactor.disable(me.userId, fresh[0]);
    expect(await twoFactor.status(me.userId)).toEqual({ enabled: false, recoveryCodesLeft: 0 });
    expect((await auth.logIn({ email: EMAIL, password: PW })).kind).toBe("session");
  });
});
