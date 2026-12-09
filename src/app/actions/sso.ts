"use server";

import { revalidatePath } from "next/cache";
import { requireSession } from "@/lib/session";
import * as sso from "@/lib/identity/sso";
import { act, str, type FormState } from "./state";

export async function saveSSOAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    await sso.setConnection(s, {
      issuer: str(f, "issuer"),
      clientId: str(f, "client_id"),
      clientSecret: str(f, "client_secret"),
      defaultRole: str(f, "default_role"),
      allowedDomains: str(f, "allowed_domains"),
      enforced: f.get("enforced") === "on",
    });
    revalidatePath("/settings/sso");
    return { ok: "Connexion SSO enregistrée. Le fournisseur a répondu." };
  });
}

export async function removeSSOAction(): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    await sso.removeConnection(s);
    revalidatePath("/settings/sso");
    return { ok: "Connexion SSO supprimée. Les mots de passe marchent à nouveau." };
  });
}
