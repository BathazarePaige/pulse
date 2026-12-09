import { redirect } from "next/navigation";
import { getSession } from "@/lib/session";
import { SSO_ERRORS, type SSOErrorKey } from "@/lib/identity/sso";
import { LogInForm } from "./form";

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  if (await getSession()) redirect("/monitors");
  const { reset, sso_error, organization } = await searchParams;
  const key = typeof sso_error === "string" && sso_error in SSO_ERRORS ? (sso_error as SSOErrorKey) : undefined;
  return (
    <LogInForm
      notice={reset ? "Mot de passe changé. Connectez-vous avec le nouveau." : undefined}
      ssoError={key ? SSO_ERRORS[key] : undefined}
      organization={typeof organization === "string" ? organization : undefined}
    />
  );
}
