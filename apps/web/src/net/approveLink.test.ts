import { expect, it } from "vitest";

import { matchApproveSpace, parseApproveLink, type PairRequestSpace } from "./approveLink";

const pin = `sha256:${"ab".repeat(32)}`;
const prefix = "bonfire://approve?hub=https://hub.example.com&req=r1&code=";

it("decodes Android approval links, preserves leading zeroes and ignores an empty pin", () => {
  expect(parseApproveLink("  BONFIRE://APPROVE/?hub=https://hub.example.com:8443/&req=req-42&code=0427  "))
    .toEqual({ hubUrl: "https://hub.example.com:8443", req: "req-42", code: "0427", pin: "" });
  expect(parseApproveLink(`bonfire://approve?hub=https%3A%2F%2Fhub.example.com%2F&req=r2&code=9981&pin=SHA256%3A${"AB".repeat(32)}`)?.pin).toBe(pin);
  expect(parseApproveLink(`${prefix}1234&pin=`)?.pin).toBe("");
  expect(parseApproveLink(`${prefix}1234&%20code=%200427%20`)?.code).toBe("0427");
});

it.each([
  "", "https://approve?hub=https://hub.example.com&req=r1&code=1234",
  "bonfire://kindle?hub=https://hub.example.com&code=1234",
  "bonfire://approve/extra?hub=https://hub.example.com&req=r1&code=1234",
  "bonfire://approve?req=r1&code=1234", "bonfire://approve?hub=ftp://hub.example.com&req=r1&code=1234",
  "bonfire://approve?hub=https://hub.example.com&code=1234", `${prefix}123`, `${prefix}12ab`,
  `${prefix}１２３４`, `${prefix}1234&pin=sha256:short`,
])("rejects a malformed approval link", (input) => {
  expect(parseApproveLink(input)).toBeNull();
});

it("matches paired owners by canonical URL and supplied pin across spaces", () => {
  const owner: PairRequestSpace = { id: "work", url: "wss://hub.example.com", role: "owner", pin };
  const limited: PairRequestSpace = { id: "phone", url: "https://hub.example.com", role: "limited", pin };
  const link = { hubUrl: "https://HUB.EXAMPLE.COM:443/", req: "r1", code: "0427", pin };
  expect(matchApproveSpace(link, [limited, owner])).toEqual({ space: owner });
  expect(matchApproveSpace({ ...link, pin: "" }, [owner])).toEqual({ space: owner });
  expect(matchApproveSpace(link, [limited]).error).toContain("owner");
  expect(matchApproveSpace(link, [{ ...owner, pin: undefined }]).error).toContain("没有连");
  expect(matchApproveSpace({ ...link, hubUrl: "https://hub.example.com:8443" }, [owner]).error).toContain("没有连");
  expect(matchApproveSpace({ ...link, hubUrl: "https://hub.example.com/another" }, [owner]).error).toContain("没有连");
});
