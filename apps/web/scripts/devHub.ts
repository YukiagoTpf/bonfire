// Who may use the development server's way to a real hub (vite.config.ts
// devHub). With BONFIRE_DEV_TOKEN the proxy signs every request it passes
// on as that device, an owner: any website open in the same browser could
// otherwise call it from its own page. So only this machine's dev server
// page, by name and by Origin. Tests in devHub.test.ts.

const LOOPBACK = new Set(["localhost", "127.0.0.1", "[::1]"]);

export interface ProxiedRequest {
  /** The Host the browser sent to the dev server. */
  host: string | undefined;
  /** The Origin it sent; browsers send one on every WebSocket and every write. */
  origin: string | undefined;
  method: string | undefined;
  upgrade: boolean;
  /** Sec-Fetch-Site: whether another site set the request off (a cross-site <img> sends no Origin, but says this). */
  fetchSite?: string | undefined;
}

/**
 * The page asking is the dev server's own: its Host is this machine (a
 * DNS-rebound name is not) and its Origin is that same host. Without an
 * Origin only a read goes through (a same-origin GET may leave it out),
 * and not one another site set off (Sec-Fetch-Site cross-site or
 * same-site: its <img> or <script> would still act as the owner); never a
 * write or a WebSocket.
 */
export function devProxyAllows(req: ProxiedRequest): boolean {
  if (!req.host) return false;
  let hostname: string;
  try {
    hostname = new URL(`http://${req.host}`).hostname;
  } catch {
    return false;
  }
  if (!LOOPBACK.has(hostname)) return false;
  if (req.fetchSite === "cross-site" || req.fetchSite === "same-site") return false;
  if (req.origin === undefined) return !req.upgrade && (req.method === "GET" || req.method === "HEAD");
  return req.origin === `http://${req.host}` || req.origin === `https://${req.host}`;
}
