import dns from "node:dns";
import { BlockList, isIP, type LookupFunction } from "node:net";

// Ce qui n'est pas l'internet public. Une adresse choisie par un client ne doit
// jamais nous faire appeler notre propre réseau (SSRF). Listes de l'IANA,
// reprises de internal/platform/egress.
const RANGES: [string, number, "ipv4" | "ipv6", string][] = [
  ["0.0.0.0", 8, "ipv4", "cet hôte"],
  ["10.0.0.0", 8, "ipv4", "privée"],
  ["100.64.0.0", 10, "ipv4", "NAT d'opérateur"],
  ["127.0.0.0", 8, "ipv4", "loopback"],
  ["169.254.0.0", 16, "ipv4", "link-local"],
  ["172.16.0.0", 12, "ipv4", "privée"],
  ["192.0.0.0", 24, "ipv4", "réservée"],
  ["192.0.2.0", 24, "ipv4", "de documentation"],
  ["192.88.99.0", 24, "ipv4", "réservée"],
  ["192.168.0.0", 16, "ipv4", "privée"],
  ["198.18.0.0", 15, "ipv4", "de benchmark"],
  ["198.51.100.0", 24, "ipv4", "de documentation"],
  ["203.0.113.0", 24, "ipv4", "de documentation"],
  ["224.0.0.0", 4, "ipv4", "multicast"],
  ["240.0.0.0", 4, "ipv4", "réservée"],
  ["::", 128, "ipv6", "non spécifiée"],
  ["::1", 128, "ipv6", "loopback"],
  ["64:ff9b::", 96, "ipv6", "NAT64"],
  ["64:ff9b:1::", 48, "ipv6", "NAT64"],
  ["2002::", 16, "ipv6", "6to4"],
  ["2001::", 23, "ipv6", "réservée"],
  ["2001:db8::", 32, "ipv6", "de documentation"],
  ["3fff::", 20, "ipv6", "de documentation"],
  ["fc00::", 7, "ipv6", "privée"],
  ["fe80::", 10, "ipv6", "link-local"],
  ["ff00::", 8, "ipv6", "multicast"],
];

const lists = RANGES.map(([net, bits, family, what]) => {
  const b = new BlockList();
  b.addSubnet(net, bits, family);
  return { b, family, what };
});
const globalUnicast = new BlockList();
globalUnicast.addSubnet("2000::", 3, "ipv6");

export class Refusal extends Error {
  constructor(public addr: string, public what: string) {
    super(`${addr} est une adresse ${what}, pas une adresse publique`);
  }
}

/** Ce qu'est une adresse, si elle n'est pas publique ; null si on peut s'y connecter. */
export function classify(addr: string): string | null {
  if (process.env.ALLOW_PRIVATE_TARGETS === "1") return null; // pour le développement local seulement
  let family = isIP(addr) === 6 ? "ipv6" : "ipv4";
  // Une adresse IPv4 écrite en IPv6 (::ffff:10.0.0.1) se juge comme IPv4.
  const mapped = /^::ffff:(\d+\.\d+\.\d+\.\d+)$/i.exec(addr);
  if (mapped) {
    addr = mapped[1];
    family = "ipv4";
  }
  for (const l of lists) {
    if (l.family === family && l.b.check(addr, l.family)) return l.what;
  }
  if (family === "ipv6" && !globalUnicast.check(addr, "ipv6")) return "hors de l'unicast global";
  return null;
}

/** Lève une Refusal si l'adresse n'est pas publique. */
export function guard(addr: string): void {
  const what = classify(addr);
  if (what) throw new Refusal(addr, what);
}

// N'importe quel nom peut pointer vers une adresse privée. On résout nous-mêmes,
// et on ne donne au socket qu'une adresse que la garde accepte.
export const guardedLookup: LookupFunction = (hostname, options, callback) => {
  dns.lookup(hostname, { all: true }, (err, addresses) => {
    if (err) return callback(err, "", 0);
    const ok = addresses.find((a) => classify(a.address) === null);
    if (!ok) {
      const first = addresses[0];
      return callback(new Refusal(first.address, classify(first.address)!) as NodeJS.ErrnoException, "", 0);
    }
    if ((options as { all?: boolean }).all) {
      (callback as unknown as (e: null, a: dns.LookupAddress[]) => void)(null, [ok]);
    } else {
      callback(null, ok.address, ok.family);
    }
  });
};
