"use server";

import { redirect } from "next/navigation";
import * as auth from "@/lib/identity/auth";
import { setSessionCookie, clearSessionCookie, sessionToken, clientAddress, getSession, origin } from "@/lib/session";
import { act, str, type FormState } from "./state";

export async function signUpAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const state = await act(async () => {
    const s = await auth.signUp({
      email: str(f, "email"),
      password: str(f, "password"),
      organizationName: str(f, "organization_name"),
      organizationSlug: str(f, "organization_slug"),
      origin: await origin(),
    });
    await setSessionCookie(s.token, s.expiresAt);
    ok = true;
  });
  if (ok) redirect("/monitors");
  return state;
}

export async function logInAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const state = await act(async () => {
    const r = await auth.logIn({
      email: str(f, "email"),
      password: str(f, "password"),
      organizationSlug: str(f, "organization_slug") || undefined,
      clientAddress: await clientAddress(),
    });
    if (r.kind === "choose") return { data: { choiceToken: r.choiceToken, choices: r.choices } };
    if (r.kind === "pending") return { data: { pendingToken: r.pendingToken } };
    await setSessionCookie(r.token, r.expiresAt);
    ok = true;
  });
  if (ok) redirect("/monitors");
  return state;
}

export async function chooseOrganizationAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const state = await act(async () => {
    const r = await auth.chooseOrganization(str(f, "choice_token"), str(f, "organization_slug"));
    if (r.kind === "pending") return { data: { pendingToken: r.pendingToken } };
    await setSessionCookie(r.token, r.expiresAt);
    ok = true;
  });
  if (ok) redirect("/monitors");
  return state;
}

/** Deuxième étape de la connexion, quand la double authentification est active. */
export async function finishLogInAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const pendingToken = str(f, "pending_token");
  const state = await act(async () => {
    const s = await auth.finishLogIn(pendingToken, str(f, "code"), await clientAddress());
    await setSessionCookie(s.token, s.expiresAt);
    ok = true;
  });
  if (ok) redirect("/monitors");
  return { ...state, data: { pendingToken } };
}

export async function switchOrganizationAction(f: FormData): Promise<void> {
  const token = await sessionToken();
  if (!token) redirect("/login");
  const s = await auth.switchOrganization(token, str(f, "organization_slug"));
  await setSessionCookie(s.token, s.expiresAt);
  redirect("/monitors");
}

export async function logOutAction(): Promise<void> {
  const token = await sessionToken();
  if (token) await auth.logOut(token);
  await clearSessionCookie();
  redirect("/login");
}

export async function requestResetAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    await auth.requestPasswordReset(str(f, "email"));
    return { ok: "Si un compte existe pour cette adresse, un lien de réinitialisation vient de partir." };
  });
}

export async function resetPasswordAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const state = await act(async () => {
    await auth.resetPassword(str(f, "token"), str(f, "password"));
    ok = true;
  });
  if (ok) redirect("/login?reset=1");
  return state;
}

export async function acceptInvitationAction(_: FormState, f: FormData): Promise<FormState> {
  let ok = false;
  const state = await act(async () => {
    const me = await getSession();
    const s = await auth.acceptInvitation({
      organizationSlug: str(f, "org"),
      token: str(f, "token"),
      userId: me?.userId,
      password: str(f, "password"),
    });
    if (s) {
      await setSessionCookie(s.token, s.expiresAt);
    } else if (me) {
      // Déjà connecté : on passe la session dans l'organisation rejointe.
      const t = await auth.switchOrganization((await sessionToken())!, str(f, "org"));
      await setSessionCookie(t.token, t.expiresAt);
    }
    ok = true;
  });
  if (ok) redirect("/monitors");
  return state;
}
