import "server-only";
import { cache } from "react";
import { cookies, headers } from "next/headers";
import { redirect } from "next/navigation";
import { lookupSession, type Session } from "./identity/auth";
import { forbidden } from "./errors";

export const COOKIE = "pulse_session";

/** Pose le cookie de session : httpOnly, SameSite=Lax, et Secure en production. */
export async function setSessionCookie(token: string, expiresAt: Date) {
  (await cookies()).set(COOKIE, token, {
    httpOnly: true,
    sameSite: "lax",
    secure: process.env.NODE_ENV === "production",
    path: "/",
    expires: expiresAt,
  });
}

export async function clearSessionCookie() {
  (await cookies()).delete(COOKIE);
}

export async function sessionToken(): Promise<string | undefined> {
  return (await cookies()).get(COOKIE)?.value;
}

/** La session de la requête, lue une fois par rendu. */
export const getSession = cache(async (): Promise<Session | null> => {
  const token = await sessionToken();
  return token ? lookupSession(token) : null;
});

/** La session, ou une redirection vers la connexion. */
export async function requireSession(): Promise<Session> {
  const s = await getSession();
  if (!s) redirect("/login");
  return s;
}

/** La session, et la permission demandée ; sinon une erreur. Pour les actions serveur. */
export async function requirePermission(permission: string): Promise<Session> {
  const s = await requireSession();
  if (!s.permissions.includes(permission)) throw forbidden(`il faut la permission ${permission}`);
  return s;
}

/** L'adresse du client, pour le throttle de connexion. */
export async function clientAddress(): Promise<string> {
  const h = await headers();
  return h.get("x-forwarded-for")?.split(",")[0].trim() || h.get("x-real-ip") || "";
}
