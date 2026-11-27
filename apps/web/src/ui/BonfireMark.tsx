import { cn } from "./cn";

/**
 * The app's mark, the bonfire of its icon (apps/apple AppIcon), drawn in
 * the current text colour so it follows the theme. Decoration: the words
 * beside it name it. `ember`: the mark on a warm tile with a soft glow
 * behind it, for the Fire Keeper, which is the app's own agent (ember is
 * for the app's mark only, ui-guidelines 4.1).
 */
export function BonfireMark({ size = "md", ember = false }: { size?: "sm" | "md" | "xl"; ember?: boolean }) {
  const glyph = <span aria-hidden className={cn("bonfire-mark inline-block", size === "sm" ? "h-4 w-3" : size === "md" ? "h-6 w-4" : "h-12 w-8")} />;
  if (!ember) return <span className="inline-flex shrink-0 items-center justify-center text-text">{glyph}</span>;
  return (
    <span aria-hidden className={cn("relative isolate inline-flex shrink-0 items-center justify-center rounded-full bg-ember/15 text-text dark:bg-ember/20", tile[size])}>
      {size === "xl" ? <span className="ember-halo pointer-events-none absolute -inset-16 -z-10" /> : null}
      {glyph}
    </span>
  );
}

const tile = { sm: "size-6", md: "size-9", xl: "size-20" } as const;
