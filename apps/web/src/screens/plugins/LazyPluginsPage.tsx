import { Button } from "@/ui/Button";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice } from "@/ui/Notice";

import type { PluginsPageProps } from "./PluginsPage";

function PluginsSkeleton() {
  return (
    <div data-loading-chunk="plugins" className="flex h-full min-h-0 flex-col bg-bg">
      <div aria-hidden className="h-14 shrink-0 border-b border-border bg-surface" />
      <div className="flex flex-col gap-3 p-4">
        <div aria-hidden className="h-8 w-52 rounded-lg bg-surface-sunken" />
        <div aria-hidden className="h-24 w-full rounded-xl bg-surface" />
        <div aria-hidden className="h-24 w-full rounded-xl bg-surface" />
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
