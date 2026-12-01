import { useEffect, useState } from "react";

import { canEditAttentionRules } from "@/model/attentionRules";
import { useHub, useTransport } from "@/model/hub";
import { failureText, MaybeDoneError } from "@/model/transport";
import type { AttentionRulesView } from "@/model/types";
import { Field } from "@/ui/Field";
import { Notice } from "@/ui/Notice";
import { Select } from "@/ui/Select";
import { Switch } from "@/ui/Switch";

import { SubPage } from "./ManagePage";

const ARCHIVE_HOURS = [0, 6, 12, 24, 48, 72, 168];
const ESCALATE_MINUTES = [0, 5, 10, 30, 60];

type LoadResult = { attempt: number; rules: AttentionRulesView } | { attempt: number; error: string };

export function HomeRulesPage({ short, onBack, initial }: { short: boolean; onBack: () => void; initial?: AttentionRulesView }) {
  const { hub } = useHub();
  const transport = useTransport();
  const allowed = hub.connected && canEditAttentionRules(hub);
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<LoadResult | undefined>(initial ? { attempt: 0, rules: initial } : undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ text: string; uncertain: boolean }>();
  const result = loaded?.attempt === attempt ? loaded : undefined;
  const rules = result && "rules" in result ? result.rules : undefined;

  useEffect(() => {
    if (!allowed || (initial && attempt === 0)) return;
    let current = true;
    void transport.getAttentionRules().then((next) => {
      if (current) setLoaded({ attempt, rules: next });
    }, (reason: unknown) => {
      if (current) setLoaded({ attempt, error: failureText("没读到 Agents 规则", reason) });
    });
    return () => { current = false; };
  }, [transport, allowed, attempt, initial]);

  function reload() {
    setError(undefined);
    setAttempt((n) => n + 1);
  }

  const disabled = !allowed || busy || error?.uncertain === true;
  async function save(change: Partial<AttentionRulesView>) {
    if (!rules || disabled) return;
    const next = { ...rules, ...change };
    setBusy(true);
    setError(undefined);
    setLoaded({ attempt, rules: next });
    try {
      await transport.setAttentionRules(next);
    } catch (reason) {
      setLoaded({ attempt, rules });
      setError({ text: failureText("规则没改成", reason), uncertain: reason instanceof MaybeDoneError });
    } finally {
      setBusy(false);
    }
  }

  return (
    <SubPage title="Agents 规则" onBack={onBack} backLabel="管理" short={short}>
      <div className="flex flex-col gap-4">
        <p className="text-sm text-secondary">{hub.name}</p>
        {!allowed ? <Notice tone="warning">连上支持队伍的 Firelink 后才能改规则</Notice> : result && "error" in result ? (
          <Notice tone="error" retryText="重新读取" onRetry={reload}>{result.error}</Notice>
        ) : rules ? (
          <>
            <Field label="安静多久后归档" disabled={disabled}>
              <Select value={String(rules.archiveIdleHours)} options={choices(ARCHIVE_HOURS, rules.archiveIdleHours, hoursLabel)}
                onValueChange={(value) => void save({ archiveIdleHours: Number(value) })} />
            </Field>
            <Switch label="测试和闲聊结束就归档" checked={rules.archiveTests} disabled={disabled}
              onCheckedChange={(checked) => void save({ archiveTests: checked })} />
            <Field label="Worker 的提问多久没人答就给你" disabled={disabled}>
              <Select value={String(rules.escalateAfterMinutes)} options={choices(ESCALATE_MINUTES, rules.escalateAfterMinutes, minutesLabel)}
                onValueChange={(value) => void save({ escalateAfterMinutes: Number(value) })} />
            </Field>
            {busy ? <Notice tone="progress">正在保存规则…</Notice> : null}
            {error ? <Notice tone="error" retryText="重新读取" onRetry={error.uncertain ? reload : undefined}>{error.text}</Notice> : null}
          </>
        ) : <Notice tone="progress">正在读取 Agents 规则…</Notice>}
      </div>
    </SubPage>
  );
}

function choices(options: number[], current: number, label: (value: number) => string) {
  const values = options.includes(current) ? options : [...options, current].sort((a, b) => a - b);
  return values.map((value) => ({ value: String(value), label: label(value) }));
}

function hoursLabel(hours: number) {
  if (hours === 0) return "不自动归档";
  return hours % 24 === 0 ? `${hours / 24} 天` : `${hours} 小时`;
}

function minutesLabel(minutes: number) {
  return minutes === 0 ? "一直给 Leader" : `${minutes} 分钟`;
}
