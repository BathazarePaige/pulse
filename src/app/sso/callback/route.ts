import { NextResponse, type NextRequest } from "next/server";
import { finishSSO, ssoErrorKey } from "@/lib/identity/sso";
import { baseUrl } from "@/lib/identity/mail";
import { setSessionCookie } from "@/lib/session";
import { AppError } from "@/lib/errors";

// Le retour du fournisseur d'identité : un code, qu'on échange contre une session.
export async function GET(req: NextRequest) {
  try {
    const s = await finishSSO(req.nextUrl.searchParams, {
      address: req.headers.get("x-forwarded-for")?.split(",")[0].trim() || undefined,
      client: req.headers.get("user-agent")?.slice(0, 200) || undefined,
    });
    await setSessionCookie(s.token, s.expiresAt);
    return NextResponse.redirect(new URL("/monitors", baseUrl()), 303);
  } catch (err) {
    if (!(err instanceof AppError)) throw err;
    const back = new URL("/login", baseUrl());
    back.searchParams.set("sso_error", ssoErrorKey(err));
    return NextResponse.redirect(back, 303);
  }
}
