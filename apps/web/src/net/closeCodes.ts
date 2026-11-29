/** Close codes (docs/protocol.md §3.3). Kept separate from link.ts so the pairing entry stays free of protobuf. */
export const CLOSE = {
  version: 4400,
  auth: 4401,
  replaced: 4409,
  revoked: 4410,
  tooMany: 4429,
  overloaded: 1013,
} as const;

/** After these the link never dials again. */
export const FINAL_CLOSE: ReadonlySet<number> = new Set([CLOSE.version, CLOSE.auth, CLOSE.replaced, CLOSE.revoked]);
