import { Button } from "@/ui/Button";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice } from "@/ui/Notice";

import type { ProjectPageProps } from "./ProjectPage";

function ProjectSkeleton({ mode }: { mode: "page" | "tab" }) {
  return (
    <div data-loading-chunk="project" className="flex h-full min-h-0 flex-col bg-bg">
      {mode === "page" ? <div aria-hidden className="h-14 shrink-0 border-b border-border bg-surface" /> : null}
      <div className="flex flex-col gap-3 p-4">
        <div aria-hidden className="h-6 w-40 rounded-md bg-surface-sunken" />
        <div aria-hidden className="h-8 w-64 rounded-lg bg-surface-sunken" />
        <div aria-hidden className="h-24 w-full rounded-xl bg-surface" />
      </div>
      <output className="sr-only">正在打开项目页</output>
    </div>
  );
}

const projectPage = lazyComponent<ProjectPageProps>(
  () => import("./ProjectPage").then((m) => ({ default: m.ProjectPage })),
  ({ mode }) => <ProjectSkeleton mode={mode} />,
  ({ onBack }, retry) => (
    <div className="flex h-full items-center justify-center bg-bg p-4">
      <div className="flex w-full max-w-md flex-col items-start gap-4">
        <Notice tone="error">项目页没打开，网络可能断开或页面已更新。</Notice>
        <div className="flex items-center gap-2">
          <Button variant="secondary" onClick={retry}>
            重试
          </Button>
          {onBack ? (
            <Button variant="ghost" onClick={onBack}>
              返回
            </Button>
          ) : null}
        </div>
      </div>
    </div>
  ),
);

export const preloadProjectPage = projectPage.preload;

/** Lazy-loaded L3 ProjectPage keeping the initial entry and main layout chunks small. */
export function LazyProjectPage(props: ProjectPageProps) {
  const Component = projectPage.Component;
  return <Component {...props} />;
}
