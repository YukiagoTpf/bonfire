import { describe, expect, it, vi } from "vitest";

import { androidPersonaWriter, androidPortOpener, hasFeature } from "./nativeFeatures";

describe("android native features", () => {
  it("sends persona images as base64 with their type, and maps the reply", async () => {
    const persona = vi.fn(async () => ({ status: 200, body: '{"image_id":"i1"}' }));
    const res = await androidPersonaWriter({ persona })("claude", "PUT", new Blob([new Uint8Array([1, 2, 3])], { type: "image/png" }));
    expect(persona).toHaveBeenCalledWith({ family: "claude", method: "PUT", b64: "AQID", type: "image/png" });
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ image_id: "i1" });
  });

  it("deletes without a body and keeps an empty reply empty", async () => {
    const persona = vi.fn(async () => ({ status: 204, body: "" }));
    const res = await androidPersonaWriter({ persona })("gpt", "DELETE");
    expect(persona).toHaveBeenCalledWith({ family: "gpt", method: "DELETE" });
    expect(res.status).toBe(204);
    expect(res.ok).toBe(true);
  });

  it("opens ports and probes titles through the bridge", async () => {
    const portTitle = vi.fn(async () => "Vite App");
    const openPort = vi.fn(async () => undefined);
    const opener = androidPortOpener({ portTitle, openPort });
    expect(await opener.title("m1", "native", 5173)).toBe("Vite App");
    await opener.open("m1", "native", 5173, "/docs");
    expect(portTitle).toHaveBeenCalledWith({ machine: "m1", env: "native", port: 5173 });
    expect(openPort).toHaveBeenCalledWith({ machine: "m1", env: "native", port: 5173, path: "/docs" });
  });

  it("treats a shell without the feature list as having none", () => {
    expect(hasFeature(undefined, "ports")).toBe(false);
    expect(hasFeature(["persona"], "ports")).toBe(false);
    expect(hasFeature(["ports"], "ports")).toBe(true);
  });
});
