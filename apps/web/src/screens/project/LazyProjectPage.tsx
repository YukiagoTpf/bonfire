import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice } from "@/ui/Notice";
import { Skeleton, SkeletonRow } from "@/ui/Skeleton";

import type { ProjectPageProps } from "./ProjectPage";

function ProjectSkeleton({ mode }: { mode: "page" | "tab" }) {
  return (
    <div data-loading-chunk="project" className="flex h-full min-h-0 flex-col bg-bg">
      {mode === "page" ? <div aria-hidden className="h-12 shrink-0 bg-bg" /> : null}
      <div className="mx-auto flex w-full max-w-chat flex-col gap-4 px-4 py-6 sm:px-6">
        <Skeleton className="h-6 w-40" />
        <Skeleton className="h-8 w-64" />
        <Card padding="none">
          <div className="divide-y divide-border">
            <SkeletonRow />
            <SkeletonRow />
          </div>
        </Card>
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
