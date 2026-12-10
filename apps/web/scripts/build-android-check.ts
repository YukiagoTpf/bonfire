import assert from "node:assert/strict";
import { build } from "vite";

delete process.env.BONFIRE_VERSION;
await assert.rejects(
  () => build({ mode: "android", logLevel: "silent" }),
  /Android build requires BONFIRE_VERSION/,
);

// The Web checks do not build an APK. Stamp this test bundle with a fixture version.
process.env.BONFIRE_VERSION = "0.0.0";
await build({ mode: "android" });
