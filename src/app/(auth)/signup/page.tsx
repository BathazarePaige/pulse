import { redirect } from "next/navigation";
import { getSession } from "@/lib/session";
import { SignUpForm } from "./form";

export default async function SignUpPage() {
  if (await getSession()) redirect("/monitors");
  return <SignUpForm />;
}
