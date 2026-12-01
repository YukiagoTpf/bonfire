import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice } from "@/ui/Notice";
import { Skeleton, SkeletonRow } from "@/ui/Skeleton";

import type { PluginsPageProps } from "./PluginsPage";

function PluginsSkeleton() {
  return (
    <div data-loading-chunk="plugins" className="flex h-full min-h-0 flex-col bg-bg">
      <div aria-hidden className="h-12 shrink-0 bg-bg" />
      <div className="mx-auto flex w-full max-w-chat flex-col gap-4 px-4 py-6 sm:px-6">
        <Skeleton className="h-8 w-52" />
        <Card padding="none">
          <div className="divide-y divide-border">
            <SkeletonRow />
            <SkeletonRow />
          </div>
        </Card>
      </div>
      <output className="sr-only">正在打开插件管理页</output>
    </div>
  );
}

const pluginsPage = lazyComponent<PluginsPageProps>(
  () => import("./PluginsPage").then((m) => ({ default: m.PluginsPage })),
  () => <PluginsSkeleton />,
  ({ onBack }, retry) => (
    <div className="flex h-full items-center justify-center bg-bg p-4">
      <div className="flex w-full max-w-md flex-col items-start gap-4">
        <Notice tone="error">插件页没打开，网络可能断开或页面已更新。</Notice>
        <div className="flex items-center gap-2">
          <Button variant="secondary" onClick={retry}>
            重试
          </Button>
          <Button variant="ghost" onClick={onBack}>
            返回
          </Button>
        </div>
      </div>
    </div>
  ),
);

export const preloadPluginsPage = pluginsPage.preload;

/** Lazy-loaded P1b PluginsPage keeping the initial entry and ManagePage chunks small. */
export function LazyPluginsPage(props: PluginsPageProps) {
  const Component = pluginsPage.Component;
  return <Component {...props} />;
}
