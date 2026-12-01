import type { DeviceRole } from "@/model/types";

export interface ApproveLink {
  hubUrl: string;
  req: string;
  code: string;
  pin: string;
}

export interface PairRequestSpace {
  id: string;
  url: string;
  pin?: string;
  role: DeviceRole;
}

export function parseApproveLink(input: string): ApproveLink | null {
  const text = input.trim();
  if (text.length > 8192 || /\s|%(?![\da-f]{2})/i.test(text)) return null;
  const uri = /^bonfire:\/\/(?:[^/?#@]*@)?approve(?::\d+)?\/?\?([^#]*)(?:#.*)?$/i.exec(text);
  if (!uri) return null;

  const params = new Map<string, string>();
  for (const part of uri[1]!.split("&")) {
    const sep = part.indexOf("=");
    if (sep < 0) continue;
    // Java URLDecoder and URLSearchParams both decode form input, including '+'.
    for (const [key, value] of new URLSearchParams(part.replace(/^\?/, "%3F"))) params.set(key.trim(), value.trim());
  }
  const hubUrl = (params.get("hub") ?? "").replace(/\/+$/, "");
  const req = params.get("req") ?? "";
  const code = params.get("code") ?? "";
  const pin = (params.get("pin") ?? "").toLowerCase();
  if (!/^https?:\/\/[^/]/i.test(hubUrl) || /[\s\\]/.test(hubUrl) || !hubAddress(hubUrl)) return null;
  if (!req || !/^\d{4}$/.test(code) || (pin && !/^sha256:[\da-f]{64}$/.test(pin))) return null;
  return { hubUrl, req, code, pin };
}

function hubAddress(raw: string): string | undefined {
  try {
    const url = new URL(raw.trim().replace(/^ws(s?):\/\//i, "http$1://"));
    if (url.protocol !== "https:" && url.protocol !== "http:") return undefined;
    return `${url.origin}${url.pathname.replace(/\/+$/, "")}`;
  } catch {
    return undefined;
  }
}

export function matchApproveSpace(link: ApproveLink, spaces: readonly PairRequestSpace[]) {
  const address = hubAddress(link.hubUrl);
  const matches = spaces.filter((space) => address && hubAddress(space.url) === address &&
    (!link.pin || space.pin?.trim().toLowerCase() === link.pin));
  const owner = matches.find((space) => space.role === "owner");
  if (owner) return { space: owner };
  return { error: matches.length ? "只有 owner 设备能批准登录" : "这台设备没有连这个 Firelink" };
}
