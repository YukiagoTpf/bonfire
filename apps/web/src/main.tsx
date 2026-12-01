import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { App } from "./app/App";
import { preventWindowFileDrop } from "./app/fileDrop";
import { applyTheme } from "./app/theme";
import { LiveRegionProvider } from "./ui/LiveRegion";
import "./styles/index.css";

const element = document.getElementById("root");
if (!element) throw new Error("no #root");
const root = createRoot(element);
preventWindowFileDrop();

// BONFIRE_GALLERY is a build-time constant (vite.config.ts): false in the
// production build, which drops this branch and the whole src/dev/ tree
// with it (scripts/check-bundle.ts proves it).
if (BONFIRE_GALLERY) {
  void import("./dev/entry").then(({ mountDev }) => mountDev(root));
} else {
  applyTheme("system");
  root.render(
    <StrictMode>
      <LiveRegionProvider>
        <App />
      </LiveRegionProvider>
    </StrictMode>,
  );
}
