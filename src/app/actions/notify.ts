"use server";

import { revalidatePath } from "next/cache";
import { requireSession } from "@/lib/session";
import * as inbox from "@/lib/notify/inbox";
import { act, type FormState } from "./state";

export async function markReadAction(id?: string): Promise<void> {
  const who = await requireSession();
  await inbox.markRead(who, id);
  revalidatePath("/inbox");
}

export async function setPreferenceAction(topic: string, channel: string, enabled: boolean): Promise<FormState> {
  return act(async () => {
    const who = await requireSession();
    await inbox.setPreference(who, topic, channel, enabled);
    revalidatePath("/settings/notifications");
  });
}

