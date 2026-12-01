import { createContext, use, type MouseEvent } from "react";

interface OpenActions {
  external(url: string): void;
  file(path: string, name: string, type: string): void;
}

export const OpenActionsContext = createContext<OpenActions | null>(null);

export function useOpenExternal(href?: string) {
  const actions = use(OpenActionsContext);
  if (!actions || !href || !/^(?:https?:\/\/|\/\/)/iu.test(href)) return;
  return (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    actions.external(event.currentTarget.href);
  };
}

export function useOpenFile(path: string | undefined, name: string, type?: string) {
  const actions = use(OpenActionsContext);
  if (!actions || !path || !/^\/v1\/blobs\/[0-9a-f]{32}(?:\?session=[^&#]+)?$/u.test(path)) return;
  return (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    actions.file(path, name, type || "application/octet-stream");
  };
}
