import { createContext, use, type MouseEvent } from "react";

export interface OpenActions {
  /** Hands an http(s) link to the platform (system browser). */
  external(url: string): void;
  /** Opens a hub blob natively; absent where the plain link download is enough. */
  file?(path: string, name: string, type: string): void;
}

export const OpenActionsContext = createContext<OpenActions | null>(null);

export function useOpenExternal(href?: string) {
  const actions = use(OpenActionsContext);
  if (!actions || !href || !/^(?:https?:\/\/|\/\/)/iu.test(href)) return;
  return (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    // A protocol-relative link resolves against the app's own scheme in the shells; pin it to https.
    actions.external(href.startsWith("//") ? `https:${href}` : event.currentTarget.href);
  };
}

export function useOpenFile(path: string | undefined, name: string, type?: string) {
  const actions = use(OpenActionsContext);
  const open = actions?.file;
  if (!open || !path || !/^\/v1\/blobs\/[0-9a-f]{32}(?:\?session=[^&#]+)?$/u.test(path)) return;
  return (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    open(path, name, type || "application/octet-stream");
  };
}
