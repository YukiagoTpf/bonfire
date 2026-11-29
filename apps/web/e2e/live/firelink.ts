import { execFile, spawn } from "node:child_process";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { promisify } from "node:util";

import { test as base } from "@playwright/test";

const run = promisify(execFile);
const web = resolve(import.meta.dirname, "../..");
const repo = resolve(web, "../..");

function startFirelink(binary: string, configPath: string, workDir: string) {
  const server = spawn(binary, ["-config", configPath, "serve"], {
    cwd: workDir,
    env: { ...process.env, BONFIRE_HOME: workDir },
    stdio: ["ignore", "ignore", "pipe"],
  });
  let log = "";
  const stopped = new Promise<void>((done) => {
    server.once("close", () => done());
  });
  let deadline: ReturnType<typeof setTimeout> | undefined;
  const url = new Promise<string>((ready, reject) => {
    deadline = setTimeout(() => reject(new Error(`Firelink did not start:\n${log}`)), 15_000);
    server.once("close", (code, signal) => reject(new Error(`Firelink exited (${code ?? signal}):\n${log}`)));
    server.once("error", reject);
    server.stderr.setEncoding("utf8").on("data", (chunk: string) => {
      log = (log + chunk).slice(-16_384);
      const address = /msg="firelink serving"[^\n]*\blisten=(127\.0\.0\.1:\d+)\s/u.exec(log)?.[1];
      if (address) ready(`https://${address}`);
    });
  }).finally(() => clearTimeout(deadline));
  return {
    url,
    async stop() {
      server.kill("SIGTERM");
      const force = setTimeout(() => server.kill("SIGKILL"), 10_000);
      try {
        await stopped;
      } finally {
        clearTimeout(force);
      }
    },
  };
}

export const test = base.extend<{ firelink: { url: string; code: string } }>({
  firelink: async ({ browserName }, provide) => {
    const workDir = await mkdtemp("/tmp/bonfire-webkit-");
    try {
      const binary = join(workDir, process.platform === "win32" ? "firelink.exe" : "firelink");
      const configPath = join(workDir, "config.toml");
      const config = [
        'name = "WebKit test"',
        'listen = "127.0.0.1:0"',
        'data_dir = "data"',
        "[tls]",
        'mode = "self"',
        'domains = ["127.0.0.1"]',
        "[web]",
        `dir = ${JSON.stringify(join(web, "dist"))}`,
        "[update]",
        "check = false",
      ].join("\n");
      await writeFile(configPath, config);
      await run("go", ["build", "-o", binary, "./cmd/firelink"], { cwd: repo, timeout: 120_000 });

      const server = startFirelink(binary, configPath, workDir);
      try {
        const url = await server.url;
        // The listener picks a free port. Kindle needs the actual URL for the invitation.
        await writeFile(configPath, `url = ${JSON.stringify(url)}\n${config}`);
        const { stdout } = await run(binary, ["-config", configPath, "kindle", "device", `${browserName} browser`], {
          cwd: workDir,
          env: { ...process.env, BONFIRE_HOME: workDir },
          timeout: 15_000,
        });
        const invite = /^\s*(bonfire:\/\/kindle\?\S+)\s*$/mu.exec(stdout)?.[1];
        const code = invite && new URL(invite).searchParams.get("code");
        if (!code) throw new Error("Firelink did not print a device pairing code");
        await provide({ url, code });
      } finally {
        await server.stop();
      }
    } finally {
      await rm(workDir, { recursive: true, force: true });
    }
  },
});
