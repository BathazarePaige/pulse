"use server";

import QRCode from "qrcode";
import { revalidatePath } from "next/cache";
import { requireSession } from "@/lib/session";
import * as twoFactor from "@/lib/identity/two-factor";
import { act, str, type FormState } from "./state";

export async function enrollAction(): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const { secret, uri } = await twoFactor.enroll(s.userId, s.email);
    const qr = await QRCode.toDataURL(uri, { margin: 1, width: 220 });
    return { data: { secret, qr } };
  });
}

export async function confirmAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const codes = await twoFactor.confirm(s.userId, str(f, "code"));
    return { ok: "Double authentification activée.", data: { codes } };
  });
}

export async function regenerateAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const codes = await twoFactor.regenerateRecoveryCodes(s.userId, str(f, "code"));
    revalidatePath("/settings/security");
    return { ok: "Nouveaux codes de secours. Les anciens ne marchent plus.", data: { codes } };
  });
}

export async function disableAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    await twoFactor.disable(s.userId, str(f, "code"));
    revalidatePath("/settings/security");
    return { ok: "Double authentification désactivée." };
  });
}
