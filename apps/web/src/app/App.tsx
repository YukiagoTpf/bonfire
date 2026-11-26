import { EmptyState } from "@/ui/EmptyState";

/**
 * The production app. The real connection to a Firelink (pairing, the
 * WebSocket transport) is not built yet, so it only says so; the gallery
 * and the fixtures are left out of this build on purpose (docs/web-ui.md).
 */
export function App() {
  return (
    <main className="flex min-h-dvh items-center justify-center bg-bg">
      <EmptyState title="还没连上 Firelink" detail="网页版还在做，配对以后才能用。" />
    </main>
  );
}
