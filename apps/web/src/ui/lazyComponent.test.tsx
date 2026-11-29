import type { ReactNode } from "react";
import { renderToReadableStream } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { ChunkErrorBoundary, lazyComponent } from "./lazyComponent";

async function renderAsync(element: ReactNode): Promise<{ html: string; errors: unknown[] }> {
  const errors: unknown[] = [];
  const stream = await renderToReadableStream(element, {
    onError: (err) => {
      errors.push(err);
    },
  });
  await stream.allReady;
  return { html: await new Response(stream).text(), errors };
}

describe("lazyComponent", () => {
  it("shows the error fallback instead of throwing when the loader rejects", async () => {
    let retryFn: (() => void) | undefined;
    const widget = lazyComponent<{ label: string }>(
      () => Promise.reject(new Error("Failed to fetch dynamically imported module")),
      () => <p>loading</p>,
      ({ label }, retry) => {
        retryFn = retry;
        return <p>failed: {label}</p>;
      },
    );

    const { html, errors } = await renderAsync(<widget.Component label="demo" />);
    expect(errors).toEqual([]);
    expect(html).toContain("failed: <!-- -->demo");
    expect(html).not.toContain("loading");
    expect(typeof retryFn).toBe("function");
  });

  it("does not cache a rejected promise and calls the loader again on retry", async () => {
    let calls = 0;
    const widget = lazyComponent<{ name: string }>(
      () => {
        calls++;
        if (calls === 1) return Promise.reject(new Error("chunk 404"));
        return Promise.resolve({ default: ({ name }: { name: string }) => <p>ok: {name}</p> });
      },
      () => <p>loading</p>,
      () => <p>failed</p>,
    );

    const first = await renderAsync(<widget.Component name="first" />);
    expect(first.errors).toEqual([]);
    expect(calls).toBe(1);
    expect(first.html).toContain("failed");

    const second = await renderAsync(<widget.Component name="second" />);
    expect(second.errors).toEqual([]);
    expect(calls).toBe(2);
    expect(second.html).toContain("ok: <!-- -->second");
    expect(second.html).not.toContain("failed");
  });

  it("does not poison preload() with a rejected promise", async () => {
    let calls = 0;
    const widget = lazyComponent<Record<string, never>>(
      () => {
        calls++;
        if (calls === 1) return Promise.reject(new Error("offline"));
        return Promise.resolve({ default: () => <p>ready</p> });
      },
      () => <p>loading</p>,
      () => <p>failed</p>,
    );

    await widget.preload();
    expect(calls).toBe(1);
    await widget.preload();
    expect(calls).toBe(2);
    const { html, errors } = await renderAsync(<widget.Component />);
    expect(errors).toEqual([]);
    expect(html).toContain("ready");
  });
});

describe("ChunkErrorBoundary", () => {
  it("transitions to failed state via getDerivedStateFromError and renders fallback", () => {
    expect(ChunkErrorBoundary.getDerivedStateFromError()).toEqual({ failed: true });
    const boundary = new ChunkErrorBoundary({
      fallback: () => <p>boundary fallback</p>,
      children: <p>child</p>,
    });
    expect(boundary.state).toEqual({ failed: false });
    boundary.state = ChunkErrorBoundary.getDerivedStateFromError();
    const out = boundary.render();
    expect(out).toEqual(<p>boundary fallback</p>);
  });
});
