import Link from "next/link";
import { verifyEmail } from "@/lib/identity/auth";
import { AppError } from "@/lib/errors";

export default async function VerifyEmailPage({ searchParams }: PageProps<"/verify-email">) {
  const { token } = await searchParams;
  let message = "Votre adresse est vérifiée.";
  try {
    if (typeof token !== "string") throw new AppError("invalid", "ce lien est incomplet");
    await verifyEmail(token);
  } catch (err) {
    if (!(err instanceof AppError)) throw err;
    message = `Impossible de vérifier l'adresse : ${err.message}.`;
  }
  return (
    <div className="card space-y-4">
      <p>{message}</p>
      <Link href="/monitors" className="btn">Continuer</Link>
    </div>
  );
}
