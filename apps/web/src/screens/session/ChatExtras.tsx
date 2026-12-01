import { useHub } from "@/model/hub";
import { useNames } from "@/model/names";
import { Button } from "@/ui/Button";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";

/** Quick replies shown at most (docs/layout.md 12.4). */
const MAX_SUGGESTIONS = 2;
/** Projects offered after 「@」. */
const MAX_PROJECTS = 4;

/** 「@acm」 at the end of the draft: the part after the @, else null. */
export function mentionIn(draft: string): string | null {
  const match = /(?:^|\s)@([\p{L}\p{N}._-]*)$/u.exec(draft);
  return match ? (match[1] ?? "") : null;
}

/** The draft as sent with a handoff target: the Fire Keeper reads 「交给 acme-api：…」 and drafts the card (docs/layout.md 12.4). */
export function withTarget(text: string, project: string | null): string {
  return project ? `交给 ${project}：${text}` : text;
}

/**
 * What sits over a chat's input instead of the model and effort pills
 * (docs/layout.md 12.4):
 * - after 「@」, the projects that match; picking one sets where the next
 *   message is to be handed, shown as 「交给 acme-api Smith ×」;
 * - while it is idle and the field is empty, up to two quick replies,
 *   centred, which fill the field and are not sent (F18).
 */
export function ChatExtras({
  draft,
  onDraft,
  target,
  onTarget,
  suggestions,
  idle,
}: {
  draft: string;
  onDraft: (text: string) => void;
  target: string | null;
  onTarget: (project: string | null) => void;
  suggestions: readonly string[];
  idle: boolean;
}) {
  const hub = useHub();
  const names = useNames();
  const mention = mentionIn(draft);
  const projects =
    mention === null ? [] : hub.projects.filter((p) => p.name.toLowerCase().includes(mention.toLowerCase())).slice(0, MAX_PROJECTS);
  const quick = idle && draft.trim() === "" && !target ? suggestions.slice(0, MAX_SUGGESTIONS) : [];
  if (!target && projects.length === 0 && quick.length === 0) return null;
  return (
    <div className="flex w-full min-w-0 flex-col gap-1.5">
      {projects.length ? (
        <ul aria-label="交给哪个项目" className="flex flex-wrap gap-1.5">
          {projects.map((p) => (
            <li key={p.id}>
              <Button
                size="sm"
                onClick={() => {
                  onTarget(p.name);
                  onDraft(draft.replace(/@[\p{L}\p{N}._-]*$/u, "").trimEnd());
                }}
              >
                {`@${p.name}`}
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
      {target ? (
        <p className="flex min-w-0 items-center gap-1 text-xs text-secondary">
          <span className="min-w-0 truncate">{`交给 ${names.keeper(target)}`}</span>
          <IconButton icon={CloseIcon} size="sm" variant="ghost" label={`不交给 ${names.keeper(target)}`} onClick={() => onTarget(null)} />
        </p>
      ) : null}
      {quick.length ? (
        // Two side by side when they fit; in a narrow column at large text only the first (docs/layout.md 12.4).
        <ul aria-label="建议回复" className="@container flex min-w-0 flex-wrap justify-center gap-2">
          {quick.map((text, index) => (
            <li key={text} className={index > 0 ? "min-w-0 max-w-full @max-xs:hidden" : "min-w-0 max-w-full"}>
              <button
                type="button"
                onClick={() => onDraft(text)}
                className="press relative inline-flex h-ctl-sm max-w-full cursor-pointer items-center justify-center rounded-full border border-border bg-surface px-3 text-sm font-medium text-text shadow-xs outline-none select-none before:pointer-events-none before:absolute before:inset-0 before:rounded-full before:transition-colors before:duration-fast hover:before:bg-hover active:before:bg-selected focus-visible:outline-2 focus-visible:outline-solid focus-visible:outline-offset-2 focus-visible:outline-focus pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1"
              >
                <span className="min-w-0 truncate">{text}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
