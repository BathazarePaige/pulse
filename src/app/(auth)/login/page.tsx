import { redirect } from "next/navigation";
import { getSession } from "@/lib/session";
import { LogInForm } from "./form";

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  if (await getSession()) redirect("/monitors");
  const { reset } = await searchParams;
  return <LogInForm notice={reset ? "Mot de passe changé. Connectez-vous avec le nouveau." : undefined} />;
}
