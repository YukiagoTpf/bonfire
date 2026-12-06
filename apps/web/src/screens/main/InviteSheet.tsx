import { useEffect, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { canInvite, validInviteName } from "@/model/invites";
import { failureText } from "@/model/transport";
import type { InviteTarget, InviteView, MachineView } from "@/model/types";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Field } from "@/ui/Field";
import { AlertIcon, DoneIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Switch } from "@/ui/Switch";
import { COPY_FAILED, useCopy } from "@/ui/useCopy";

import { SetupList, setupProblemsCount } from "./SetupList";

export function InviteSheet({
  kind,
  onClose,
  initial,
  joinedMachine,
}: {
  kind: InviteTarget;
  onClose: () => void;
  initial?: InviteView;
  /** Optional override for preview/testing of the post-join setup state. */
  joinedMachine?: MachineView;
}) {
  const { hub, machines } = useHub();
  const transport = useTransport();
  const device = kind === "device";
  const [name, setName] = useState(device ? "phone" : "my-computer");
  const [limited, setLimited] = useState(false);
  const [invite, setInvite] = useState(initial);
  const [windows, setWindows] = useState(false);
  const [known, setKnown] = useState<Set<string>>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { state, copy } = useCopy();
  const [copyTarget, setCopyTarget] = useState<{ label: string; value: string }>();
  const [now, setNow] = useState(Date.now);
  const left = invite ? Math.floor((invite.expiresAtMs - now) / 1000) : 0;
  const joined =
    joinedMachine ??
    (!device && known ? machines.find((machine) => machine.online && !known.has(machine.id) && machine.name === name.trim()) : undefined);
  const joinedProblems = setupProblemsCount(joined);
  const canCreate = hub.connected && canInvite(hub) && validInviteName(name) && !busy;

  useEffect(() => {
    if (!invite || left <= 0 || joined) return;
    const timer = setTimeout(() => setNow(Date.now()), 1000);
    return () => clearTimeout(timer);
  }, [invite, left, joined]);

  async function make() {
    if (!canCreate) return;
    setBusy(true);
    setError(undefined);
    const machinesBefore = new Set(machines.map((machine) => machine.id));
    try {
      const next = await transport.createInvite(kind, name, limited);
      setNow(Date.now());
      setInvite(next);
      setKnown(machinesBefore);
    } catch (cause) {
      setError(failureText("没生成配对码", cause));
    } finally {
      setBusy(false);
    }
  }

  const code = (label: string, value: string) => {
    if (!value) return null;
    const feedback = copyTarget?.label === label && copyTarget.value === value ? state : "idle";
    const copiedLabel = `已复制${label}`;
    return (
      <Card padding="sm">
        <div className="flex flex-col items-start gap-2">
          <p className="text-sm text-secondary">{label}</p>
          <p className="break-all font-mono text-sm select-text">{value}</p>
          <Button size="sm" disabled={left <= 0} onClick={() => {
            if (!invite || Date.now() >= invite.expiresAtMs) return;
            setCopyTarget({ label, value });
            void copy(value, copiedLabel);
          }}>
            {feedback === "failed" ? (
              <span className="inline-flex items-center gap-1.5 text-danger"><AlertIcon aria-hidden />{COPY_FAILED}</span>
            ) : feedback === "copied" ? <><DoneIcon aria-hidden />{copiedLabel}</> : `复制${label}`}
          </Button>
        </div>
      </Card>
    );
  };

  return (
    <Sheet open title={device ? "添加设备" : "添加电脑"} onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <div className="flex flex-col gap-4">
        {joined ? (
          <div className="flex flex-col gap-4">
            <Notice tone="done">{`${joined.name} 连上了`}</Notice>
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <p className="text-xs font-medium text-secondary">就绪情况</p>
                {joinedProblems > 0 ? <Badge tone="warning">{`${joinedProblems} 项没就绪`}</Badge> : null}
              </div>
              <SetupList items={joined.setup} checking />
            </div>
            <div className="flex justify-end">
              <Button variant="primary" onClick={onClose}>
                好
              </Button>
            </div>
          </div>
        ) : !invite ? (
          <form className="flex flex-col gap-4" onSubmit={(event) => { event.preventDefault(); void make(); }}>
            <Field label="名字" disabled={busy} error={name.trim() && !validInviteName(name) ? "名字最长 64 个字节，不能包含控制字符" : undefined}>
              <Input value={name} onChange={(event) => setName(event.target.value)} placeholder={device ? "比如 iPad" : "比如 my-mac"} />
            </Field>
            {device ? <Switch label="受限设备" description="能查看、回答和发消息。不能新建或结束会话、接管终端。" checked={limited} onCheckedChange={setLimited} disabled={busy} /> : null}
            <div><Button type="submit" variant="primary" busy={busy} disabled={!canCreate}>{device ? "生成配对码" : "生成命令"}</Button></div>
          </form>
        ) : (
          <>
            {left > 0 ? (
              <>
                {!device ? <Notice tone="progress">等电脑连上…</Notice> : <p className="text-sm text-secondary">在新设备里打开配对链接，或输入配对码。</p>}
                <p className="text-sm text-secondary tabular-nums">{`${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")} 后失效`}</p>
              </>
            ) : <Notice tone="warning" retryText="重新生成配对码" onRetry={canCreate ? () => void make() : undefined}>配对码过期了</Notice>}
            {code("配对码", invite.code)}
            {device ? code("配对链接", invite.link) : (
              <>
                <fieldset className="flex flex-wrap gap-2" aria-label="电脑系统">
                  <Button size="sm" variant={!windows ? "primary" : "secondary"} aria-pressed={!windows} onClick={() => setWindows(false)}>macOS · Linux</Button>
                  <Button size="sm" variant={windows ? "primary" : "secondary"} aria-pressed={windows} onClick={() => setWindows(true)}>Windows</Button>
                </fieldset>
                <p className="text-sm text-secondary">{windows ? "在那台电脑的 PowerShell 中粘贴命令并回车。" : "在那台电脑的终端中粘贴命令并回车。"}</p>
                {code("安装命令", windows ? invite.installPs1 : invite.installSh)}
              </>
            )}
            {invite.cli ? <p className="text-sm text-secondary">{device ? "命令行客户端" : "已经装了 bonfire 的电脑"}</p> : null}
            {code("配对命令", invite.cli)}
          </>
        )}
        {error ? <Notice tone="error" onDismiss={() => setError(undefined)}>{error}</Notice> : null}
      </div>
    </Sheet>
  );
}
