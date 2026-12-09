// Le projet Go envoie ses emails par le service notify. Ici, sans fournisseur
// configuré, on les écrit dans le journal du serveur : le lien reste utilisable
// en développement. Branchez un vrai fournisseur (Resend, SES, SMTP…) dans send().

export type AccountEmail =
  | { kind: "verify"; to: string; link: string }
  | { kind: "reset"; to: string; link: string }
  | { kind: "invite"; to: string; link: string; organization: string; invitedBy: string };

export async function send(mail: AccountEmail): Promise<void> {
  console.info(`[mail] ${mail.kind} → ${mail.to}: ${mail.link}`);
}

export const baseUrl = () => process.env.APP_URL ?? "http://localhost:3000";
