import { StrictMode, useEffect, useState } from "react";
import type { Root } from "react-dom/client";

import { App } from "@/app/App";
import { applyTheme } from "@/app/theme";
import { preloadMainLayouts } from "@/screens/main/MainScreen";
import { preloadPluginsPage } from "@/screens/plugins/LazyPluginsPage";
import { preloadProjectPage } from "@/screens/project/LazyProjectPage";
import { preloadMarkdown } from "@/ui/LazyMarkdown";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { TooltipProvider } from "@/ui/Tooltip";

import { Gallery, readQuery } from "./gallery/Gallery";
import { GALLERY } from "./gallery/registry";

// Development and preview builds only (src/main.tsx). Routes:
//   /dev/gallery/<screen>/<state>  the gallery around a frame
//   /dev/frame/<screen>/<state>    one state, full window (also the demo)
//   /app                           the real app, dev server only (BONFIRE_DEV_HUB)
//   anything else                  → /dev/gallery

function usePath(): [string, (path: string) => void] {
  const [path, setPath] = useState(() => window.location.pathname + window.location.search);
  useEffect(() => {
    const onPop = () => setPath(window.location.pathname + window.location.search);
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const navigate = (next: string) => {
    window.history.pushState(null, "", next);
    setPath(next);
  };
  return [path, navigate];
}

function Frame({ screen, state }: { screen: string; state: string }) {
  const query = readQuery(window.location.search);
  const open = new URLSearchParams(window.location.search).get("open") ?? undefined;
  useEffect(() => applyTheme(query.theme), [query.theme]);
  useEffect(() => {
    document.documentElement.style.fontSize = query.text === "200" ? "200%" : "";
  }, [query.text]);
  const entry = GALLERY[screen]?.states[state];
  if (!entry) return <p className="p-4 text-sm">没有这个状态：{screen}/{state}</p>;
  return <>{entry.render({ open, wide: window.innerWidth >= 768 })}</>;
}

function DevRoutes() {
  const [path, navigate] = usePath();
  const [pathname] = path.split("?");
  const parts = (pathname ?? "").split("/").filter(Boolean);
  // The real app on the dev server, against BONFIRE_DEV_HUB (vite.config.ts); not in the preview build.
  if (import.meta.env.DEV && parts[0] === "app") return <App />;
  if (parts[0] === "dev" && parts[1] === "frame") return <Frame screen={parts[2] ?? ""} state={parts[3] ?? ""} />;
  return <Gallery key={pathname} screen={parts[2] ?? "main"} state={parts[3] ?? "default"} navigate={navigate} />;
}

export async function mountDev(root: Root) {
  // Before the first paint, so nothing flashes or transitions from light.
  const query = readQuery(window.location.search);
  applyTheme(query.theme);
  if (query.text === "200" && window.location.pathname.startsWith("/dev/frame/")) document.documentElement.style.fontSize = "200%";
  if (window.location.pathname.startsWith("/dev/frame/")) {
    // Preload lazy layout, project page and markdown chunks before mounting frames so paused-clock
    // gallery scans never stall on React's Suspense fallback reveal timer.
    await Promise.all([preloadMainLayouts(), preloadProjectPage(), preloadPluginsPage(), preloadMarkdown()]);
  }
  root.render(
    <StrictMode>
      <TooltipProvider>
        <LiveRegionProvider>
          <DevRoutes />
        </LiveRegionProvider>
      </TooltipProvider>
    </StrictMode>,
  );
}
