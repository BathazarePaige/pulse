import nodemailer, { type Transporter } from "nodemailer";

// Envoie un email. Avec SMTP_URL (smtp://user:pass@host:587, ou l'URL SMTP de
// Resend, Postmark, SES…), par SMTP ; sans, l'email est écrit dans le journal,
// ce qui suffit en développement.

export interface Mail {
  to: string;
  subject: string;
  text: string;
  html?: string;
}

let transport: Transporter | null | undefined;

function getTransport(): Transporter | null {
  if (transport === undefined) {
    transport = process.env.SMTP_URL ? nodemailer.createTransport(process.env.SMTP_URL) : null;
  }
  return transport;
}

export async function sendMail(mail: Mail): Promise<void> {
  const t = getTransport();
  if (!t) {
    console.info(`[mail] → ${mail.to} : ${mail.subject}\n${mail.text}\n`);
    return;
  }
  await t.sendMail({
    from: process.env.MAIL_FROM ?? "Pulse <alertes@pulse.test>",
    to: mail.to,
    subject: mail.subject,
    text: mail.text,
    html: mail.html,
  });
}
