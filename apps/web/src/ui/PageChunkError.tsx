import { Button } from "./Button";
import { Notice } from "./Notice";

/**
 * Full-page fallback when an app or layout chunk fails to load (e.g. a new
 * build replaced the hashed files on Firelink, or the network dropped;
 * ui-guidelines 1.3, 1.6, 5.3, 5.4, 5.10, 11.4).
 */
export function PageChunkError({ onReload = () => window.location.reload() }: { onReload?: () => void }) {
  return (
    <main className="flex min-h-dvh items-center justify-center bg-bg p-4">
      <div className="flex w-full max-w-md flex-col items-start gap-4">
        <Notice tone="error">页面已更新或网络断开，刷新页面再试。</Notice>
        <Button variant="primary" onClick={onReload}>
          刷新页面
        </Button>
      </div>
    </main>
  );
}
