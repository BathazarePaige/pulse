"use server";

import { revalidatePath } from "next/cache";
import { requirePermission } from "@/lib/session";
import { MembersInvite, MembersRemove, RolesManage, APIKeysManage } from "@/lib/authz";
import * as members from "@/lib/identity/members";
import * as keys from "@/lib/identity/api-keys";
import { act, str, num, type FormState } from "./state";

export async function inviteAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(MembersInvite);
    const inv = await members.inviteMember(who, str(f, "email"), str(f, "role"));
    revalidatePath("/team");
    return { ok: `Invitation envoyée à ${inv.email}.`, data: { link: inv.link } };
  });
}

export async function revokeInvitationAction(id: string): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(MembersInvite);
    await members.revokeInvitation(who, id);
    revalidatePath("/team");
  });
}

export async function changeRoleAction(memberId: string, _: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(RolesManage);
    await members.changeRole(who, memberId, str(f, "role"));
    revalidatePath("/team");
    return { ok: "Rôle changé." };
  });
}

export async function removeMemberAction(memberId: string): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(MembersRemove);
    await members.removeMember(who, memberId);
    revalidatePath("/team");
  });
}

export async function createKeyAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(APIKeysManage);
    const k = await keys.createKey(who, str(f, "name"), f.getAll("scopes").map(String), num(f, "expires_in_days"));
    revalidatePath("/api-keys");
    return { ok: "Clé créée. Copiez-la maintenant : elle ne sera plus affichée.", data: { secret: k.secret } };
  });
}

export async function revokeKeyAction(id: string): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(APIKeysManage);
    await keys.revokeKey(who, id);
    revalidatePath("/api-keys");
  });
}
