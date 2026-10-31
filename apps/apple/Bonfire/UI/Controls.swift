import SwiftUI

/*
 * A session's settings and use, read from its transcript
 * (docs/features.md §3.10): a bar above the box with the model and its
 * effort, the permission mode and how full the context is; tapped, a panel
 * with the context, the account's limits and what the session took.
 */

typealias Quota = Bonfire_V1_Quota

/// The bar above the box. Nothing until the transcript has said something.
struct ControlBar: View {
    let session: SessionSummary
    let quotas: [Quota]
    @State private var usage = false

    var body: some View {
        let s = session
        if !s.model.isEmpty || s.contextWindow > 0 || !s.permissionMode.isEmpty {
            Button { usage = true } label: {
                HStack(spacing: 8) {
                    if !s.model.isEmpty {
                        Text(modelLine(s)).lineLimit(1)
                            .padding(.horizontal, 12).padding(.vertical, 6)
                            .glassEffect(.regular.interactive(), in: .capsule)
                    }
                    if let p = permission(s.agent, s.permissionMode) {
                        Image(systemName: p.symbol)
                            .foregroundStyle(p.loud ? Color.ember : .secondary)
                            .frame(width: 30, height: 30)
                            .glassEffect(.regular.interactive(), in: .circle)
                            .accessibilityLabel(p.name)
                    }
                    if s.contextWindow > 0 {
                        ContextRing(used: s.contextTokens, window: s.contextWindow)
                            .padding(.horizontal, 10).padding(.vertical, 6)
                            .glassEffect(.regular.interactive(), in: .capsule)
                    }
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            .popover(isPresented: $usage) {
                UsagePanel(session: s, quotas: quotas)
                    .presentationCompactAdaptation(.sheet)
                    .presentationDetents([.medium, .large])
            }
        }
    }
}

/// How full the context is: a ring and the share, grey, yellow from 70%,
/// red from 90%.
struct ContextRing: View {
    let used: UInt64
    let window: UInt64

    var body: some View {
        let f = contextFraction(used, window)
        HStack(spacing: 5) {
            ZStack {
                Circle().stroke(Color.secondary.opacity(0.25), lineWidth: 2.5)
                Circle().trim(from: 0, to: f)
                    .stroke(contextTone(f), style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            .frame(width: 14, height: 14)
            Text("\(Int((f * 100).rounded()))%").monospacedDigit()
                .contentTransition(.numericText(value: f))
        }
        .animation(.smooth, value: f)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("上下文用了 \(Int((f * 100).rounded()))%")
    }
}

/// The context, the account's limits on this computer, the session's own.
struct UsagePanel: View {
    let session: SessionSummary
    let quotas: [Quota]

    var body: some View {
        let s = session
        NavigationStack {
            List {
                if s.contextTokens > 0 {
                    Section("上下文") {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(contextLine(s)).monospacedDigit()
                            if s.contextWindow > 0 {
                                let f = contextFraction(s.contextTokens, s.contextWindow)
                                ProgressView(value: f).tint(contextTone(f))
                            }
                        }
                    }
                }
                Section {
                    if quotas.isEmpty {
                        Text(noQuota(s.agent)).foregroundStyle(.secondary)
                    }
                    ForEach(quotas.sorted { $0.windowMinutes < $1.windowMinutes }, id: \.windowMinutes) { q in
                        QuotaRow(quota: q)
                    }
                } header: {
                    Text("\(agentLabel(s.agent)) 的额度")
                } footer: {
                    if let plan = quotas.first?.plan, !plan.isEmpty { Text("套餐：\(plan)") }
                }
                Section("这个会话") {
                    if !s.model.isEmpty { LabeledContent("模型", value: modelName(s.model)) }
                    if !s.effort.isEmpty { LabeledContent("思考强度", value: effortName(s.effort)) }
                    if let p = permission(s.agent, s.permissionMode) { LabeledContent("权限", value: p.name) }
                    LabeledContent("压缩", value: s.compactions == 0 ? "还没压缩过" : "\(s.compactions) 次")
                    if s.costUsd > 0 { LabeledContent("花费", value: String(format: "$%.2f", s.costUsd)) }
                }
            }
            .navigationTitle("用量")
            .navigationBarTitleDisplayMode(.inline)
        }
        .frame(minWidth: 360, idealWidth: 400, minHeight: 560)
    }
}

/// One limit: how much is used, and when it starts over.
private struct QuotaRow: View {
    let quota: Quota

    var body: some View {
        TimelineView(.everyMinute) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            let over = quota.resetsAtMs > 0 && quota.resetsAtMs <= now
            let used = over ? 0 : quota.usedPercent
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(quotaWindow(quota.windowMinutes))
                    Spacer()
                    Text("用了 \(Int(used.rounded()))%").monospacedDigit().foregroundStyle(quotaTone(used))
                }
                ProgressView(value: min(100, used), total: 100).tint(quotaTone(used))
                Text(over ? "已经重置" : resetText(quota.resetsAtMs, now: now)
                    + (now - quota.updatedAtMs > 120_000 ? " · 数据是\(ago(quota.updatedAtMs, now: now))的" : ""))
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

/// The context compacted: a quiet line across the turn, with what it took.
struct CompactionLine: View {
    let compaction: Bonfire_V1_Compaction?

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(.quaternary).frame(height: 1)
            Label(compactionText(compaction), systemImage: "arrow.down.right.and.arrow.up.left")
                .font(.caption).foregroundStyle(.secondary).lineLimit(1).fixedSize()
            Rectangle().fill(.quaternary).frame(height: 1)
        }
        .padding(.vertical, 4)
    }
}

// MARK: - Words

/// "Opus 5.5 · 超高".
func modelLine(_ s: SessionSummary) -> String {
    let m = modelName(s.model)
    return s.effort.isEmpty ? m : "\(m) · \(effortName(s.effort))"
}

/// Claude's model ids as people say them, "claude-opus-5-5[1m]" as
/// "Opus 5.5 · 1M"; other agents' as they are.
func modelName(_ model: String) -> String {
    var m = model
    let long = m.lowercased().hasSuffix("[1m]")
    if long { m = String(m.dropLast(4)) }
    if m.hasPrefix("claude-") {
        let parts = m.dropFirst(7).split(separator: "-").map(String.init)
        // Numbers make the version; a date at the end does not count.
        let version = parts.filter { $0.count < 8 && $0.allSatisfy(\.isNumber) }.joined(separator: ".")
        if let family = parts.first(where: { !$0.allSatisfy(\.isNumber) }) {
            m = family.prefix(1).uppercased() + family.dropFirst() + (version.isEmpty ? "" : " \(version)")
        }
    }
    return long ? "\(m) · 1M" : m
}

func effortName(_ e: String) -> String {
    switch e {
    case "off": "不思考"
    case "minimal": "最低"
    case "low": "低"
    case "medium": "中"
    case "high": "高"
    case "xhigh": "超高"
    case "max": "最高"
    default: e
    }
}

struct Permission {
    let name: String
    let symbol: String
    /// Lets everything through.
    var loud = false
}

/// A permission mode in words, as each agent has its own.
func permission(_ agent: String, _ mode: String) -> Permission? {
    if mode.isEmpty { return nil }
    if agent == "codex" {
        let parts = mode.split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        switch parts.count > 1 ? parts[1] : "" {
        case "read-only": return Permission(name: "只读", symbol: "eye")
        case "workspace-write": return Permission(name: "工作区内自动", symbol: "folder.badge.gearshape")
        case "danger-full-access": return Permission(name: "全部放行", symbol: "exclamationmark.shield", loud: true)
        default: return Permission(name: mode, symbol: "shield")
        }
    }
    switch mode {
    case "default": return Permission(name: "每次都问", symbol: "hand.raised")
    case "acceptEdits": return Permission(name: "自动改文件", symbol: "pencil.and.outline")
    case "plan": return Permission(name: "计划模式", symbol: "list.bullet.clipboard")
    case "auto": return Permission(name: "自动", symbol: "wand.and.stars")
    case "dontAsk": return Permission(name: "不问，没放行的拒绝", symbol: "hand.raised.slash")
    case "bypassPermissions": return Permission(name: "全部放行", symbol: "exclamationmark.shield", loud: true)
    default: return Permission(name: mode, symbol: "shield")
    }
}

/// "9000", "1.5 万", "63 万".
func tokens(_ n: UInt64) -> String {
    if n < 10_000 { return "\(n)" }
    let w = Double(n) / 10_000
    return w < 10 ? String(format: "%.1f 万", w) : "\(Int(w.rounded())) 万"
}

func contextFraction(_ used: UInt64, _ window: UInt64) -> Double {
    window > 0 ? min(1, Double(used) / Double(window)) : 0
}

func contextTone(_ f: Double) -> Color {
    f >= 0.9 ? StateTone.needsYou.dot : f >= 0.7 ? StateTone.working.dot : .secondary
}

/// "用了 45% · 9 万 / 20 万".
func contextLine(_ s: SessionSummary) -> String {
    guard s.contextWindow > 0 else { return tokens(s.contextTokens) }
    let p = Int((contextFraction(s.contextTokens, s.contextWindow) * 100).rounded())
    return "用了 \(p)% · \(tokens(s.contextTokens)) / \(tokens(s.contextWindow))"
}

/// "5 小时窗口", "本周".
func quotaWindow(_ minutes: UInt32) -> String {
    switch minutes {
    case 10080: "本周"
    case 1440: "今天"
    case ..<1440: "\(max(1, minutes / 60)) 小时窗口"
    default: "\(minutes / 1440) 天窗口"
    }
}

func quotaTone(_ percent: Double) -> Color {
    percent >= 95 ? StateTone.needsYou.text : percent >= 80 ? StateTone.working.text : .primary
}

/// "1 小时 20 分后重置" within a day, else "周三 14:00 重置".
func resetText(_ ms: Int64, now: Int64 = nowMs()) -> String {
    if ms <= 0 { return "" }
    let left = ms - now
    if left < 86_400_000 {
        let h = left / 3_600_000, m = left % 3_600_000 / 60_000
        return h > 0 ? "\(h) 小时 \(m) 分后重置" : "\(max(1, m)) 分钟后重置"
    }
    let f = DateFormatter()
    f.locale = Locale(identifier: "zh_CN")
    f.dateFormat = "EEE HH:mm"
    return f.string(from: Date(timeIntervalSince1970: Double(ms) / 1000)) + " 重置"
}

func noQuota(_ agent: String) -> String {
    switch agent {
    case "pi": "Pi 没有额度，按用量计费"
    case "claude": "Claude 的额度不在对话记录里，还看不到"
    default: "这台电脑上还没有它的额度，下次回答以后会有"
    }
}

/// "上下文已压缩（手动）· 42 万 → 1.1 万 · 1 分 55 秒".
func compactionText(_ c: Bonfire_V1_Compaction?) -> String {
    guard let c else { return "上下文已压缩" }
    var s = "上下文已压缩（\(c.manual ? "手动" : "自动")）"
    if c.tokensBefore > 0 && c.tokensAfter > 0 {
        s += " · \(tokens(c.tokensBefore)) → \(tokens(c.tokensAfter))"
    } else if c.tokensBefore > 0 {
        s += " · 压缩前 \(tokens(c.tokensBefore))"
    }
    if c.durationMs >= 1000 { s += " · \(duration(c.durationMs))" }
    return s
}

/// The machine's limits at a glance: each agent's fullest window,
/// "Codex 本周 32%".
func quotaGlance(_ quotas: [Quota], now: Int64 = nowMs()) -> String {
    var parts: [String] = []
    for agent in ["claude", "codex", "pi"] {
        let live = quotas.filter { $0.agent == agent && ($0.resetsAtMs == 0 || $0.resetsAtMs > now) }
        if let q = live.max(by: { $0.usedPercent < $1.usedPercent }) {
            parts.append("\(agentLabel(agent)) \(quotaWindow(q.windowMinutes).replacingOccurrences(of: "窗口", with: "")) \(Int(q.usedPercent.rounded()))%")
        }
    }
    return parts.joined(separator: " · ")
}
