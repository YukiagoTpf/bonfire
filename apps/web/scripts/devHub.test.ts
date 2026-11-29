import { describe, expect, it } from "vitest";

import { devProxyAllows } from "./devHub";

// M1: with BONFIRE_DEV_TOKEN the dev server's proxy acts as an owner device,
// so only the dev server's own pages may use it.
describe("devProxyAllows", () => {
  const own = { host: "localhost:5173", method: "GET", upgrade: false };
  it("lets the dev server's own page through", () => {
    expect(devProxyAllows({ ...own, origin: "http://localhost:5173" })).toBe(true);
    expect(devProxyAllows({ ...own, origin: "https://127.0.0.1:5173", host: "127.0.0.1:5173", method: "POST" })).toBe(true);
    expect(devProxyAllows({ ...own, origin: "http://localhost:5173", upgrade: true })).toBe(true);
  });
  it("turns away any other website open in the browser", () => {
    expect(devProxyAllows({ ...own, origin: "https://evil.example.com" })).toBe(false);
    expect(devProxyAllows({ ...own, origin: "http://localhost:3000", upgrade: true })).toBe(false);
    expect(devProxyAllows({ ...own, origin: "null", method: "POST" })).toBe(false);
  });
  it("turns away a name that is not this machine (DNS rebinding)", () => {
    expect(devProxyAllows({ host: "rebind.example.com:5173", origin: "http://rebind.example.com:5173", method: "GET", upgrade: false })).toBe(false);
  });
  it("without an Origin: reads only, never a WebSocket or a write", () => {
    expect(devProxyAllows({ ...own, origin: undefined })).toBe(true);
    expect(devProxyAllows({ ...own, origin: undefined, method: "POST" })).toBe(false);
    expect(devProxyAllows({ ...own, origin: undefined, upgrade: true })).toBe(false);
  });

  // Round 2, 6: a no-Origin GET from another site's <img> or <script> says so in Sec-Fetch-Site.
  it("turns away a read another site set off", () => {
    expect(devProxyAllows({ ...own, origin: undefined, fetchSite: "cross-site" })).toBe(false);
    expect(devProxyAllows({ ...own, origin: undefined, fetchSite: "same-site" })).toBe(false);
    expect(devProxyAllows({ ...own, origin: undefined, fetchSite: "same-origin" })).toBe(true);
    expect(devProxyAllows({ ...own, origin: undefined, fetchSite: "none" })).toBe(true);
    expect(devProxyAllows({ ...own, origin: "http://localhost:5173", fetchSite: "cross-site" })).toBe(false);
  });
});
