import { lazy, StrictMode, Suspense, useEffect, useState } from "react";
import type { Root } from "react-dom/client";

import { applyTheme } from "@/app/theme";
import { preloadMainLayouts } from "@/screens/main/MainScreen";
import { preloadPluginsPage } from "@/screens/plugins/LazyPluginsPage";
import { preloadProjectPage } from "@/screens/project/LazyProjectPage";
import { preloadMarkdown } from "@/ui/LazyMarkdown";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";

import "./gallery/motion.css";
import { Gallery, readQuery } from "./gallery/Gallery";
import { GALLERY } from "./gallery/registry";
import { ReviewIndex } from "./gallery/ReviewIndex";
import { parseDevRoute } from "./routes";

// Development, preview and static review builds only (src/main.tsx). Routes:
//   /dev/review                     or #/review                     side-by-side review index
//   /dev/gallery/<screen>/<state>   or #/gallery/<screen>/<state>   the gallery around a frame
//   /dev/frame/<screen>/<state>     or #/frame/<screen>/<state>     one state, full window (also the demo)
//   /app                            the real app, dev server only (BONFIRE_DEV_HUB)

const DevOnlyApp = import.meta.env.DEV ? lazy(() => import("@/app/App").then((m) => ({ default: m.App }))) : null;

interface LocationParts {
  pathname: string;
  search: string;
  hash: string;
}

function readLocation(): LocationParts {
  return {
    pathname: window.location.pathname,
    search: window.location.search,
    hash: window.location.hash,
  };
}

function useDevLocation(): [LocationParts, (next: string) => void] {
  const [loc, setLoc] = useState<LocationParts>(readLocation);
  useEffect(() => {
    const sync = () => setLoc(readLocation());
    window.addEventListener("popstate", sync);
    window.addEventListener("hashchange", sync);
    return () => {
      window.removeEventListener("popstate", sync);
      window.removeEventListener("hashchange", sync);
    };
  }, []);
  const navigate = (next: string) => {
    window.history.pushState(null, "", next);
    setLoc(readLocation());
  };
  return [loc, navigate];
}

function Frame({ screen, state, search }: { screen: string; state: string; search: string }) {
  const query = readQuery(search);
  const open = new URLSearchParams(search).get("open") ?? undefined;
  useEffect(() => applyTheme(query.theme), [query.theme]);
  useEffect(() => {
    document.documentElement.style.fontSize = query.text === "200" ? "200%" : "";
  }, [query.text]);
  const entry = GALLERY[screen]?.states[state];
  if (!entry) return <p className="p-4 text-sm">没有这个状态：{screen}/{state}</p>;
  return <>{entry.render({ open, wide: window.innerWidth >= 768 })}</>;
}

function DevRoutes() {
  const [loc, navigate] = useDevLocation();
  const route = parseDevRoute(loc.pathname, loc.search, loc.hash, {
    dev: import.meta.env.DEV,
    reviewBuild: BONFIRE_REVIEW,
  });
  if (route.kind === "app") {
    return DevOnlyApp ? (
      <Suspense fallback={null}>
        <DevOnlyApp />
      </Suspense>
    ) : null;
  }
  if (route.kind === "frame") {
    return <Frame key={`${route.screen}/${route.state}${route.search}`} screen={route.screen} state={route.state} search={route.search} />;
  }
  if (route.kind === "review") {
    return <ReviewIndex search={route.search} navigate={navigate} />;
  }
  return (
    <Gallery
      key={`${route.screen}/${route.state}`}
      screen={route.screen}
      state={route.state}
      search={route.search}
      navigate={navigate}
    />
  );
}

export async function mountDev(root: Root) {
  const loc = readLocation();
  const route = parseDevRoute(loc.pathname, loc.search, loc.hash, {
    dev: import.meta.env.DEV,
    reviewBuild: BONFIRE_REVIEW,
  });
  const search = route.kind === "app" ? loc.search : route.search;
  // Before the first paint, so nothing flashes or transitions from light.
  const query = readQuery(search);
  applyTheme(query.theme);
  if (route.kind === "frame") {
    if (query.text === "200") document.documentElement.style.fontSize = "200%";
    // Preload lazy layout, project page and markdown chunks before mounting frames so paused-clock
    // gallery scans never stall on React's Suspense fallback reveal timer.
    await Promise.all([preloadMainLayouts(), preloadProjectPage(), preloadPluginsPage(), preloadMarkdown()]);
  }
  root.render(
    <StrictMode>
      <TooltipProvider>
        <LiveRegionProvider>
          <ToastProvider>
            <DevRoutes />
          </ToastProvider>
        </LiveRegionProvider>
      </TooltipProvider>
    </StrictMode>,
  );
}
