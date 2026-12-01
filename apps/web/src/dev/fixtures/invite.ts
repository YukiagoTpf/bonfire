import type { InviteTarget, InviteView } from "@/model/types";

export function sampleInvite(kind: InviteTarget, now: number): InviteView {
  const code = "EXAMPLE";
  const address = "https://hub.example.com";
  const device = kind === "device";
  return {
    code, expiresAtMs: now + 600_000,
    link: device ? `bonfire://kindle?hub=${encodeURIComponent(address)}&code=${code}` : "",
    installSh: device ? "" : `curl -fsSL ${address}/v1/install/${code} | sh`,
    installPs1: device ? "" : `iex ((New-Object Net.WebClient).DownloadString('${address}/v1/install/${code}.ps1'))`,
    cli: `bonfire kindle${device ? " -device" : ""} ${address} ${code}`,
  };
}
