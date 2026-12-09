import { NextResponse, type NextRequest } from "next/server";
import { startSSO, ssoErrorKey } from "@/lib/identity/sso";
import { baseUrl } from "@/lib/identity/mail";
import { AppError } from "@/lib/errors";

// Envoie le navigateur chez le fournisseur d'identité de l'organisation.
export async function GET(req: NextRequest) {
  const slug = req.nextUrl.searchParams.get("organization") ?? "";
  try {
    return NextResponse.redirect(await startSSO(slug), 303);
  } catch (err) {
    if (!(err instanceof AppError)) throw err;
    const back = new URL("/login", baseUrl());
    back.searchParams.set("sso_error", ssoErrorKey(err));
    back.searchParams.set("organization", slug);
    return NextResponse.redirect(back, 303);
  }
}
