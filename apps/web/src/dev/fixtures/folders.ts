import type { FolderEntryView } from "@/model/types";

import { minutesAgo } from "./base";

export interface FakeEnvFolders {
  home: string;
  suggestions: FolderEntryView[];
  children: Record<string, FolderEntryView[]>;
}

const FOLDERS_BY_ENV: Record<string, FakeEnvFolders> = {
  "m-1/native": {
    home: "/home/me",
    suggestions: [
      {
        path: "/home/me/acme-api",
        name: "acme-api",
        git: true,
        source: "running",
        projectId: "acme-api",
        branch: "main",
        remote: "github.com/acme/acme-api",
        agent: "claude",
      },
      {
        path: "/home/me/auth-service",
        name: "auth-service",
        git: true,
        source: "running",
        branch: "feat/oauth",
        remote: "github.com/acme/auth-service",
        agent: "codex",
      },
      {
        path: "/home/me/monorepo/apps/docs",
        name: "docs",
        git: true,
        source: "recent",
        usedAt: minutesAgo(35),
        branch: "main",
        remote: "github.com/acme/monorepo",
      },
      {
        path: "/home/me/scratch-notes",
        name: "scratch-notes",
        git: false,
        source: "recent",
        usedAt: minutesAgo(120),
      },
      {
        path: "/home/me/monorepo",
        name: "monorepo",
        git: true,
        source: "scan",
        branch: "main",
        remote: "github.com/acme/monorepo",
      },
      {
        path: "/home/me/work/ui-kit",
        name: "ui-kit",
        git: true,
        source: "scan",
        branch: "main",
        remote: "github.com/acme/ui-kit",
      },
      {
        path: "/home/me/lab/ui-kit-exp",
        name: "ui-kit-exp",
        git: true,
        source: "scan",
        branch: "feat/tokens",
        remote: "github.com/acme/ui-kit",
      },
      {
        path: "/home/me/work/billing",
        name: "billing",
        git: true,
        source: "scan",
        branch: "fix/retry",
        remote: "github.com/acme/billing",
      },
    ],
    children: {
      "/home/me": [
        { path: "/home/me/.bonfire", name: ".bonfire", git: false, source: "child" },
        { path: "/home/me/acme-api", name: "acme-api", git: true, source: "child", projectId: "acme-api", branch: "main", remote: "github.com/acme/acme-api" },
        { path: "/home/me/auth-service", name: "auth-service", git: true, source: "child", branch: "feat/oauth", remote: "github.com/acme/auth-service" },
        { path: "/home/me/lab", name: "lab", git: false, source: "child" },
        { path: "/home/me/monorepo", name: "monorepo", git: true, source: "child", branch: "main", remote: "github.com/acme/monorepo" },
        { path: "/home/me/notes", name: "notes", git: false, source: "child", projectId: "notes" },
        { path: "/home/me/scratch-notes", name: "scratch-notes", git: false, source: "child" },
        { path: "/home/me/work", name: "work", git: false, source: "child" },
      ],
      "/home/me/work": [
        { path: "/home/me/work/billing", name: "billing", git: true, source: "child", branch: "fix/retry", remote: "github.com/acme/billing" },
        { path: "/home/me/work/ui-kit", name: "ui-kit", git: true, source: "child", branch: "main", remote: "github.com/acme/ui-kit" },
      ],
      "/home/me/lab": [
        { path: "/home/me/lab/ui-kit-exp", name: "ui-kit-exp", git: true, source: "child", branch: "feat/tokens", remote: "github.com/acme/ui-kit" },
      ],
      "/home/me/monorepo": [
        { path: "/home/me/monorepo/apps", name: "apps", git: false, source: "child" },
        { path: "/home/me/monorepo/packages", name: "packages", git: false, source: "child" },
      ],
      "/home/me/monorepo/apps": [
        { path: "/home/me/monorepo/apps/docs", name: "docs", git: false, source: "child" },
        { path: "/home/me/monorepo/apps/web", name: "web", git: false, source: "child" },
      ],
    },
  },
  "m-1/herdr": {
    home: "/home/me",
    suggestions: [
      {
        path: "/home/me/herdr-sandbox",
        name: "herdr-sandbox",
        git: true,
        source: "workspace",
        branch: "wip/agent",
        remote: "github.com/acme/herdr-sandbox",
      },
      {
        path: "/home/me/work/billing",
        name: "billing",
        git: true,
        source: "scan",
        branch: "fix/retry",
        remote: "github.com/acme/billing",
      },
    ],
    children: {
      "/home/me": [
        { path: "/home/me/herdr-sandbox", name: "herdr-sandbox", git: true, source: "child", branch: "wip/agent", remote: "github.com/acme/herdr-sandbox" },
        { path: "/home/me/work", name: "work", git: false, source: "child" },
      ],
      "/home/me/work": [
        { path: "/home/me/work/billing", name: "billing", git: true, source: "child", branch: "fix/retry", remote: "github.com/acme/billing" },
      ],
    },
  },
  "m-1/wsl:Ubuntu": {
    home: "/home/me",
    suggestions: [
      {
        path: "/home/me/linux-kernel-lab",
        name: "linux-kernel-lab",
        git: true,
        source: "recent",
        usedAt: minutesAgo(50),
        branch: "main",
        remote: "github.com/acme/linux-kernel-lab",
      },
    ],
    children: {
      "/home/me": [
        { path: "/home/me/linux-kernel-lab", name: "linux-kernel-lab", git: true, source: "child", branch: "main", remote: "github.com/acme/linux-kernel-lab" },
      ],
    },
  },
  "m-2/native": {
    home: "/home/me",
    suggestions: [
      {
        path: "/home/me/web-shop",
        name: "web-shop",
        git: true,
        source: "running",
        projectId: "web-shop",
        branch: "main",
        remote: "github.com/acme/web-shop",
        agent: "agy",
      },
      {
        path: "/home/me/infra-scripts",
        name: "infra-scripts",
        git: false,
        source: "recent",
        usedAt: minutesAgo(90),
      },
      {
        path: "/home/me/services/gateway",
        name: "gateway",
        git: true,
        source: "scan",
        branch: "main",
        remote: "github.com/acme/gateway",
      },
    ],
    children: {
      "/home/me": [
        { path: "/home/me/infra-scripts", name: "infra-scripts", git: false, source: "child" },
        { path: "/home/me/services", name: "services", git: false, source: "child" },
        { path: "/home/me/web-shop", name: "web-shop", git: true, source: "child", projectId: "web-shop", branch: "main", remote: "github.com/acme/web-shop" },
      ],
      "/home/me/services": [
        { path: "/home/me/services/gateway", name: "gateway", git: true, source: "child", branch: "main", remote: "github.com/acme/gateway" },
      ],
    },
  },
};

export function fakeEnvFolders(machineId: string, envId: string): FakeEnvFolders {
  const direct = FOLDERS_BY_ENV[`${machineId}/${envId}`];
  if (direct) return direct;
  if (envId === "runtime" && FOLDERS_BY_ENV[`${machineId}/native`]) {
    return FOLDERS_BY_ENV[`${machineId}/native`]!;
  }
  if (envId.startsWith("wsl:")) {
    return FOLDERS_BY_ENV["m-1/wsl:Ubuntu"]!;
  }
  return {
    home: "/home/me",
    suggestions: [],
    children: { "/home/me": [] },
  };
}
