import { sendMail } from "../mailer";

// Les emails de compte : vérification, réinitialisation, invitation.

export type AccountEmail =
  | { kind: "verify"; to: string; link: string }
  | { kind: "reset"; to: string; link: string }
  | { kind: "invite"; to: string; link: string; organization: string; invitedBy: string };

export async function send(mail: AccountEmail): Promise<void> {
  const [subject, text] =
    mail.kind === "verify"
      ? ["Vérifiez votre adresse email", `Confirmez que cette adresse est la vôtre :\n${mail.link}\n\nLe lien marche 24 heures.`]
      : mail.kind === "reset"
        ? ["Changer votre mot de passe", `Pour choisir un nouveau mot de passe :\n${mail.link}\n\nLe lien marche une heure. Si vous n'avez rien demandé, ignorez cet email.`]
        : [`${mail.invitedBy} vous invite sur Pulse`, `${mail.invitedBy} vous invite à rejoindre ${mail.organization} sur Pulse :\n${mail.link}\n\nL'invitation marche 7 jours.`];
  await sendMail({ to: mail.to, subject, text });
}

export const baseUrl = () => process.env.APP_URL ?? "http://localhost:3000";
