import { fromBinary } from "@bufbuild/protobuf";
import { expect, type Page, type WebSocket } from "@playwright/test";

import { EnvelopeSchema } from "../../src/protocol/bonfire/v1/envelope_pb";
import { test } from "./firelink";

const COOKIE = "__Host-bonfire";
const PAIR_SCREEN = "连上 Firelink";
const CONNECT_POLICY = /(?:^|;\s*)connect-src 'self' https: wss:(?:;|$)/u;

function watchConnection(page: Page, url: string, errors: string[]) {
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error" || /content security policy|connect-src/iu.test(message.text())) errors.push(message.text());
  });
  const endpoint = new URL("/v1/client", url);
  endpoint.protocol = "wss:";
  let welcomed: WebSocket | undefined;
  page.on("websocket", (socket) => {
    if (socket.url() !== endpoint.href) return;
    socket.on("socketerror", (error) => errors.push(error));
    socket.on("framereceived", ({ payload }) => {
      if (typeof payload !== "string" && fromBinary(EnvelopeSchema, payload).body.case === "welcome") welcomed = socket;
    });
  });
  return async () => {
    await expect.poll(() => ({ welcomed: Boolean(welcomed), errors }), {
      message: "Firelink should accept the WebSocket and send Welcome",
    }).toEqual({ welcomed: true, errors: [] });
    await expect(page.getByRole("button", { name: "设置", exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "重新连接 Firelink" })).toHaveCount(0);
    expect(errors).toEqual([]);
    return welcomed!;
  };
}

test("pairs, keeps two tabs connected, and logs out under both CSPs", async ({ page, context, firelink }) => {
  const errors: string[] = [];
  const firstConnected = watchConnection(page, firelink.url, errors);
  const pairHeading = page.getByRole("heading", { name: PAIR_SCREEN, exact: true });

  await test.step("Load the production app over HTTPS with the hub and meta CSPs", async () => {
    const document = await page.goto(firelink.url);
    expect(document?.status()).toBe(200);
    expect(document?.headers()["content-security-policy"]).toMatch(CONNECT_POLICY);
    await expect(page.locator('meta[http-equiv="Content-Security-Policy"]')).toHaveAttribute("content", CONNECT_POLICY);
    await expect(pairHeading).toBeVisible();
    expect((await context.cookies(firelink.url)).some(({ name }) => name === COOKIE)).toBe(false);
  });

  await test.step("Pair with a real device code and store the host-only cookie", async () => {
    await page.getByPlaceholder("配对码或配对链接").fill(firelink.code);
    const paired = page.waitForResponse(`${firelink.url}/v1/pair`);
    await page.getByRole("button", { name: "配对这个浏览器" }).click();
    expect((await paired).status()).toBe(200);
    const cookie = (await context.cookies(firelink.url)).find(({ name }) => name === COOKIE);
    expect(cookie && {
      domain: cookie.domain, path: cookie.path, httpOnly: cookie.httpOnly, secure: cookie.secure, sameSite: cookie.sameSite,
    }).toEqual({
      domain: new URL(firelink.url).hostname, path: "/", httpOnly: true, secure: true, sameSite: "Strict",
    });
    expect(await page.evaluate((name) => document.cookie.includes(`${name}=`), COOKIE)).toBe(false);
  });

  const first = await test.step("Receive Welcome over the same-origin WSS without CSP errors", firstConnected);
  const secondPage = await context.newPage();
  const secondConnected = watchConnection(secondPage, firelink.url, errors);
  const second = await test.step("Open a second tab with the same pairing and keep both connections", async () => {
    await secondPage.goto(firelink.url);
    const socket = await secondConnected();
    expect(first.isClosed()).toBe(false);
    expect(socket.isClosed()).toBe(false);
    return socket;
  });

  await test.step("Revoke the pairing through the UI and return both tabs to pairing", async () => {
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "移除这个 Firelink" }).click();
    expect(first.isClosed()).toBe(false);
    expect(second.isClosed()).toBe(false);
    const loggedOut = page.waitForResponse(`${firelink.url}/v1/web/logout`);
    await page.getByRole("button", { name: "移除", exact: true }).click();
    expect((await loggedOut).status()).toBe(204);
    await expect(pairHeading).toBeVisible();
    await expect(secondPage.getByRole("heading", { name: PAIR_SCREEN, exact: true })).toBeVisible();
    await expect.poll(() => first.isClosed() && second.isClosed()).toBe(true);
    expect((await context.cookies(firelink.url)).some(({ name }) => name === COOKIE)).toBe(false);
    expect(errors).toEqual([]);
  });
});
