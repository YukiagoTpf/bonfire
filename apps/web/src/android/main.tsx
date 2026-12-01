import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { preventWindowFileDrop } from "@/app/fileDrop";
import { applyTheme } from "@/app/theme";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";
import "@/styles/index.css";

import { AndroidApp } from "./AndroidApp";
import { createAndroidBridge } from "./bridge";

const root = document.getElementById("root");
if (!root) throw new Error("missing Android entry");
const bridge = window.bonfireAndroid && createAndroidBridge(window.bonfireAndroid);
preventWindowFileDrop();
applyTheme("system");
createRoot(root).render(
  <StrictMode>
    <LiveRegionProvider>
      <ToastProvider>
        <TooltipProvider>
          {bridge ? <AndroidApp bridge={bridge} /> : <Notice tone="error">请在 Bonfire Android 应用中打开此界面</Notice>}
        </TooltipProvider>
      </ToastProvider>
    </LiveRegionProvider>
  </StrictMode>,
);
