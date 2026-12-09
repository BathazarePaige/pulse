import { requireSession } from "@/lib/session";
import { status } from "@/lib/identity/two-factor";
import { TwoFactor } from "./two-factor";

export default async function SecurityPage() {
  const s = await requireSession();
  const tf = await status(s.userId);
  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Sécurité</h1>
        <p className="mt-1 text-sm text-muted">Pour votre compte {s.email}, dans toutes vos organisations.</p>
      </div>
      <TwoFactor enabled={tf.enabled} left={tf.recoveryCodesLeft} />
    </div>
  );
}
