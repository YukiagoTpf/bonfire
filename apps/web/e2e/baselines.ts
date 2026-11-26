import { existsSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

// Where the scan's screenshot baselines live (docs/web-ui.md section 7).
// They are not in git: they stay on the coordinator's Mac, in
// e2e/baselines/ (gitignored) or wherever SCAN_BASELINES points, and
// they change only when the coordinator agrees.

const WEB = fileURLToPath(new URL("..", import.meta.url));

/** The baseline folder; one subfolder per platform (darwin, linux). */
export const BASELINE_DIR = process.env.SCAN_BASELINES ? resolve(process.env.SCAN_BASELINES) : join(WEB, "e2e", "baselines");

/** UPDATE_BASELINES=1 writes the screenshots as the new baselines. */
export const UPDATING = process.env.UPDATE_BASELINES === "1";

/**
 * Whether this run compares screenshots: when asked (SCAN_VISUAL=1 or 0),
 * else when updating or when this platform has baselines here. Without
 * them (CI, another machine) the scan runs its checks only.
 */
export const COMPARE = process.env.SCAN_VISUAL ? process.env.SCAN_VISUAL === "1" : UPDATING || existsSync(join(BASELINE_DIR, process.platform));
