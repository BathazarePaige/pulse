import { getSession } from "@/lib/session";
import { JoinForm } from "./form";

export default async function JoinPage({ searchParams }: PageProps<"/join">) {
  const { org, token } = await searchParams;
  if (typeof org !== "string" || typeof token !== "string") {
    return <p className="card text-sm">Ce lien d&apos;invitation est incomplet.</p>;
  }
  const me = await getSession();
  return <JoinForm org={org} token={token} signedInAs={me?.email} />;
}
