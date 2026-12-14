import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { baseSnapshot, SAMPLE_PNG_BLUE, SAMPLE_PNG_WARM } from "@/dev/fixtures/base";
import { TransportProvider } from "@/model/hub";
import type { Transport } from "@/model/transport";

import { AGENT_LOGO_ID } from "./agentLogos.gen";
import { FireKeeperAvatar } from "./FireKeeperAvatar";
import { AgentMark, ProjectAvatar, SessionAvatar, SuperAgentAvatar } from "./Avatar";

const BLOB_A = `/v1/blobs/${"a".repeat(32)}?session=m1%2Fnative%2Fclaude%3Aa`;
const PERSONA_CLAUDE = "/v1/personas/claude?v=11111111111111111111111111111111";

const transportFor = (snap: ReturnType<typeof baseSnapshot>) => new FakeTransport({ title: "test", snapshot: () => snap });

describe("ProjectAvatar", () => {
  it("renders repo avatar on white backing when repoAvatar is provided", () => {
    const html = renderToStaticMarkup(<ProjectAvatar project="acme-api" repoAvatar={BLOB_A} />);
    expect(html).toContain('data-project-avatar="repo"');
    expect(html).toContain("<img");
    expect(html).toContain(BLOB_A);
    expect(html).toContain("bg-avatar-backing");
  });

  it("falls back to colour + folder when repoAvatar is absent or unsafe", () => {
    const empty = renderToStaticMarkup(<ProjectAvatar project="acme-api" />);
    expect(empty).toContain('data-project-avatar="folder"');
    expect(empty).not.toContain("<img");

    const unsafe = renderToStaticMarkup(<ProjectAvatar project="acme-api" repoAvatar="https://evil.example.com/a.png" />);
    expect(unsafe).toContain('data-project-avatar="folder"');
    expect(unsafe).not.toContain("<img");
  });

  it("picks up the project's synced repoAvatar from TransportProvider", () => {
    const snap = baseSnapshot();
    const acme = snap.projects.find((p) => p.id === "acme-api");
    if (!acme) throw new Error("missing acme-api fixture project");
    acme.repoAvatar = SAMPLE_PNG_BLUE;
    const transport = transportFor(snap);
    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <ProjectAvatar project="acme-api" projectId="acme-api" />
      </TransportProvider>,
    );
    expect(html).toContain('data-project-avatar="repo"');
    expect(html).toContain(SAMPLE_PNG_BLUE);
  });

  it("falls back to folder while cross-origin useMediaUrl is loading (never emits raw cross-origin path to img)", () => {
    const snap = baseSnapshot();
    const acme = snap.projects.find((p) => p.id === "acme-api");
    if (!acme) throw new Error("missing acme-api fixture project");
    acme.repoAvatar = BLOB_A;
    const base = transportFor(snap);
    const crossOriginTransport: Transport = Object.assign(Object.create(Object.getPrototypeOf(base)), base, {
      crossOrigin: true,
      resolveMediaUrl: () => Promise.resolve(undefined),
    });
    const html = renderToStaticMarkup(
      <TransportProvider transport={crossOriginTransport}>
        <ProjectAvatar project="acme-api" projectId="acme-api" />
      </TransportProvider>,
    );
    expect(html).toContain('data-project-avatar="folder"');
    expect(html).not.toContain(BLOB_A);
  });
});

describe("SessionAvatar", () => {
  it("renders model-family persona image with family ring in the corner badge when synced on hub", () => {
    const snap = baseSnapshot();
    snap.personas = {
      claude: { family: "claude", imageId: "11111111111111111111111111111111", url: PERSONA_CLAUDE },
      gpt: { family: "gpt", imageId: "22222222222222222222222222222222", url: SAMPLE_PNG_WARM },
    };
    const transport = transportFor(snap);

    const claudeHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <SessionAvatar project="acme-api" projectId="acme-api" agent="claude" model="claude-opus-5-5[1m]" emoji="🧩" />
      </TransportProvider>,
    );
    expect(claudeHtml).toContain('data-session-badge="persona"');
    expect(claudeHtml).toContain('data-persona-family="claude"');
    expect(claudeHtml).toContain("border-family-claude");
    expect(claudeHtml).toContain(PERSONA_CLAUDE);

    // Model overrides agent: pi running gpt-5.4 uses gpt persona.
    const piGptHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <SessionAvatar project="acme-api" projectId="acme-api" agent="pi" model="openai/gpt-5.4" emoji="🚀" />
      </TransportProvider>,
    );
    expect(piGptHtml).toContain('data-session-badge="persona"');
    expect(piGptHtml).toContain('data-persona-family="gpt"');
    expect(piGptHtml).toContain("border-family-gpt");
    expect(piGptHtml).toContain(SAMPLE_PNG_WARM);

    // Unconfigured family falls back to AgentMark.
    const geminiHtml = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <SessionAvatar project="acme-api" projectId="acme-api" agent="pi" model="google/gemini-2.5-pro" emoji="✨" />
      </TransportProvider>,
    );
    expect(geminiHtml).toContain('data-session-badge="mark"');
    expect(geminiHtml).not.toContain("<img");
  });

  it("uses repoAvatar as the main tile when emoji is absent (iOS task mode fallback)", () => {
    const snap = baseSnapshot();
    const acme = snap.projects.find((p) => p.id === "acme-api");
    if (!acme) throw new Error("missing acme-api fixture project");
    acme.repoAvatar = SAMPLE_PNG_BLUE;
    const transport = transportFor(snap);

    const html = renderToStaticMarkup(
      <TransportProvider transport={transport}>
        <SessionAvatar project="acme-api" projectId="acme-api" agent="claude" model="claude-opus-5-5" />
      </TransportProvider>,
    );
    expect(html).toContain('data-project-avatar="repo"');
    expect(html).toContain(SAMPLE_PNG_BLUE);
  });
});

describe("Avatar radii", () => {
  it("uses rounded-md on tiles, rounded-sm on xs, and rounded-full on FireKeeperAvatar", () => {
    const mdHtml = renderToStaticMarkup(<ProjectAvatar project="acme-api" size="md" />);
    expect(mdHtml).toContain("rounded-md");

    const xsHtml = renderToStaticMarkup(<ProjectAvatar project="acme-api" size="xs" />);
    expect(xsHtml).toContain("rounded-sm");

    const superHtml = renderToStaticMarkup(<SuperAgentAvatar size="sm" />);
    expect(superHtml).toContain("rounded-md");

    const fkHtml = renderToStaticMarkup(<FireKeeperAvatar size="capsule" avatar={null} />);
    expect(fkHtml).toContain("rounded-full");
  });
});

describe("AgentMark", () => {
  it("renders the brand logo for all 5 agents instead of letter fallbacks", () => {
    for (const agent of ["claude", "codex", "pi", "agy", "grok"] as const) {
      const html = renderToStaticMarkup(<AgentMark agent={agent} />);
      expect(html).toContain("<svg");
      expect(html).toContain(`data-agent-mark="${agent}"`);
      expect(html).toContain("size-3.5");
      expect(html).not.toContain(AGENT_LOGO_ID);
    }
    const badgeHtml = renderToStaticMarkup(<AgentMark agent="codex" size="xs" />);
    expect(badgeHtml).toContain("size-2.5");
    expect(badgeHtml).not.toContain("&gt;_");
  });

  it("keeps Claude's and Antigravity's own colours and tints the rest", () => {
    expect(renderToStaticMarkup(<AgentMark agent="claude" />)).toContain('fill="#D97757"');
    for (const agent of ["codex", "pi", "grok"] as const) {
      const html = renderToStaticMarkup(<AgentMark agent={agent} />);
      expect(html).toContain('fill="currentColor"');
      expect(html.match(/fill="/g)).toHaveLength(1);
    }
  });

  it("gives each Antigravity copy its own mask and filter ids", () => {
    const html = renderToStaticMarkup(
      <>
        <AgentMark agent="agy" />
        <AgentMark agent="agy" />
      </>,
    );
    const ids = [...html.matchAll(/ id="([^"]+)"/g)].map((m) => m[1]);
    expect(ids.length).toBeGreaterThan(2);
    expect(new Set(ids).size).toBe(ids.length);
    for (const [, ref] of html.matchAll(/url\(#([^)]+)\)/g)) expect(ids).toContain(ref);
  });

  it("falls back to two letters for an unknown agent", () => {
    const html = renderToStaticMarkup(<AgentMark agent="cursor" />);
    expect(html).toContain('data-agent-mark="cursor"');
    expect(html).toContain(">cu<");
    expect(html).not.toContain("<svg");
  });
});
