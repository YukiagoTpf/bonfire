import SwiftUI

/// Live trouble note in `Color.warning` shown quietly on rows/headers when `parentTold` is true.
struct ParentToldTroubleNote: View {
    let item: HubSession
    var font: Font = .caption

    var body: some View {
        if item.session.hasParentToldTrouble {
            TimelineView(.periodic(from: .now, by: 60)) { ctx in
                let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
                if let note = item.parentToldTroubleNote(now: now) {
                    HStack(spacing: 4) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(.caption2)
                        Text(note)
                    }
                    .font(font)
                    .foregroundStyle(Color.warning)
                    .lineLimit(2)
                }
            }
        }
    }
}

/// Live single-line trouble headline (stalled minutes or interrupted relative time).
struct TroubleHeadlineText: View {
    let trouble: SessionTrouble
    var prefix: String? = nil

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            let line = troubleHeadline(trouble, now: now)
            let shown = if let prefix, !prefix.isEmpty { "\(prefix) · \(line)" } else { line }
            Text(shown)
        }
    }
}

/// Shared action buttons and state/error presentation for stalled and interrupted sessions.
/// One tap = one request; all buttons disable while in flight; no automatic retry (ui-guidelines 5.7).
struct TroubleActionsPanel: View {
    let hubs: Hubs
    let item: HubSession
    var inSession: Bool = false
    var showsHeadline: Bool = true
    var compact: Bool = false
    var onOpen: (() -> Void)? = nil
    var onOpenTerminal: () -> Void
    var onEnd: (() -> Void)? = nil

    @State private var inFlight: TroubleActionKind?
    @State private var confirmAbandon = false
    @State private var error: String?

    @Environment(\.endSession) private var envEndSession
    @Environment(Navigator.self) private var nav: Navigator?

    private var hub: Hub? { item.stale ? nil : hubs.hub(item.hubId) }
    private var caps: EnvCaps { hub?.fleet.caps(item.session) ?? EnvCaps.all }
    private var tasks: [String: HubTask] { hub?.fleet.tasks ?? [:] }
    private var hasTroubleCap: Bool { hub?.hasTrouble ?? false }
    private var isOwner: Bool { hub?.account.role == "owner" }

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { ctx in
            let now = Int64(ctx.date.timeIntervalSince1970 * 1000)
            if let spec = TroubleSpec.build(
                for: item,
                caps: caps,
                tasks: tasks,
                hasTroubleCap: hasTroubleCap,
                isOwner: isOwner,
                inSession: inSession,
                now: now
            ), !spec.parentTold {
                VStack(alignment: .leading, spacing: 8) {
                    if showsHeadline {
                        HStack(spacing: 6) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundStyle(Color.warning)
                                .accessibilityHidden(true)
                            Text(spec.headline)
                                .font(compact ? .footnote : .subheadline)
                                .foregroundStyle(.primary)
                        }
                    }
                    if let quiet = spec.quietNote {
                        Text(quiet)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if !spec.actions.isEmpty {
                        FlowLayout(spacing: 8) {
                            ForEach(spec.actions, id: \.self) { action in
                                actionButton(action)
                            }
                        }
                    }
                    if let error {
                        NoticeLine(
                            kind: .error,
                            text: error,
                            action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil }
                        )
                        .font(.footnote)
                        .transition(.opacity)
                    }
                }
                .motion(Motion.snappy, value: error)
                .confirmationDialog("放弃这个任务？", isPresented: $confirmAbandon, titleVisibility: .visible) {
                    Button("放弃", role: .destructive) {
                        run(.abandon) {
                            await hubs.resolveTrouble(item.hubId, key: item.session.ref.key, taskState: .failed)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func actionButton(_ action: TroubleActionKind) -> some View {
        let busy = inFlight == action
        let btn = Button {
            perform(action)
        } label: {
            HStack(spacing: 5) {
                if busy {
                    ProgressView().controlSize(.small)
                } else if let symbol = action.systemImage {
                    Image(systemName: symbol).font(.caption)
                }
                Text(action.label)
            }
            .font(compact ? .caption.weight(.medium) : .subheadline.weight(.medium))
        }
        .disabled(inFlight != nil)

        if action == .abandon {
            btn
                .buttonStyle(.bordered)
                .tint(.danger)
                .buttonBorderShape(.capsule)
                .accessibilityLabel("放弃这个任务")
        } else {
            // design-system 6: card-area buttons stay light; prominent is reserved for 派活 / 发送.
            btn.answerStyle(primary: false)
        }
    }

    private func perform(_ action: TroubleActionKind) {
        guard inFlight == nil else { return }
        let key = item.session.ref.key
        switch action {
        case .nudge:
            run(.nudge) { await hubs.nudgeSession(item.hubId, key: key) }
        case .end:
            if let onEnd {
                onEnd()
            } else {
                envEndSession?(item)
            }
        case .terminal(let opensSession):
            if opensSession {
                if let onOpen {
                    onOpen()
                } else {
                    nav?.open(.session(hub: item.hubId, key: key, openAtAsk: true))
                }
            } else {
                onOpenTerminal()
            }
        case .resume:
            run(.resume) { await hubs.resumeSession(item.hubId, session: item.session) }
        case .acknowledge:
            run(.acknowledge) { await hubs.resolveTrouble(item.hubId, key: key, taskState: .unspecified) }
        case .markDone:
            run(.markDone) { await hubs.resolveTrouble(item.hubId, key: key, taskState: .done) }
        case .abandon:
            confirmAbandon = true
        }
    }

    private func run(_ kind: TroubleActionKind, _ work: @escaping () async -> String?) {
        inFlight = kind
        error = nil
        Task {
            let err = await work()
            if let err { error = err }
            inFlight = nil
        }
    }
}

/// Session-page trouble banner docked directly above Composer while `trouble` needs user attention.
struct SessionTroubleBar: View {
    let hubs: Hubs
    let item: HubSession
    let onOpenTerminal: () -> Void
    let onEnd: () -> Void

    var body: some View {
        TroubleActionsPanel(
            hubs: hubs,
            item: item,
            inSession: true,
            showsHeadline: true,
            onOpenTerminal: onOpenTerminal,
            onEnd: onEnd
        )
        .padding(.horizontal, Space.lg)
        .padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(Color.warning.opacity(0.35), lineWidth: 1)
        )
        .padding(.horizontal, 12)
        .frame(maxWidth: readableWidth)
        .frame(maxWidth: .infinity)
    }
}

/// Grouped notice row when multiple sessions in an environment were interrupted together (`batchSize > 1`).
struct HInterruptedBatchRow: View {
    let hubs: Hubs
    let batch: InterruptedBatch
    let onOpenSession: (HubSession) -> Void

    @State private var resuming = false
    @State private var error: String?

    private var hub: Hub? { hubs.hub(batch.hubId) }
    private var canResumeAll: Bool {
        hub?.canActOnTrouble == true && !batch.resumableSessions.isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 12) {
                HStateMark(kind: .asks, size: 11)
                    .accessibilityHidden(true)
                Text(batch.headline)
                    .font(.body.weight(.medium))
                    .foregroundStyle(.primary)
            }

            VStack(alignment: .leading, spacing: 6) {
                ForEach(batch.sessions) { s in
                    Button { onOpenSession(s) } label: {
                        HStack(spacing: 8) {
                            SessionFace(hubId: s.hubId, session: s.session, project: s.project, size: 24)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(HNames.of(s))
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(.primary)
                                    .lineLimit(1)
                                Text(s.role == .keeper || s.role == .leader ? projectTitle(s.project) : "独行")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 4)
                            Image(systemName: "chevron.right")
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(.tertiary)
                                .accessibilityHidden(true)
                        }
                        .padding(.vertical, Space.xs)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.leading, RowDensity.phone.childIndent(for: .mark))

            if canResumeAll {
                Button {
                    resumeAll()
                } label: {
                    HStack(spacing: 5) {
                        if resuming {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: "play.fill").font(.caption)
                        }
                        Text("全部恢复")
                    }
                    .font(.subheadline.weight(.medium))
                }
                .answerStyle(primary: false)
                .disabled(resuming)
                .padding(.leading, RowDensity.phone.childIndent(for: .mark))
            }

            if let error {
                NoticeLine(
                    kind: .error,
                    text: error,
                    action: NoticeAction(label: "关掉提示", symbol: "xmark") { self.error = nil }
                )
                .font(.footnote)
                .padding(.leading, RowDensity.phone.childIndent(for: .mark))
            }
        }
        .padding(.vertical, 2)
    }

    private func resumeAll() {
        guard !resuming else { return }
        let list = batch.resumableSessions
        guard !list.isEmpty else { return }
        resuming = true
        error = nil
        Task {
            let err = await hubs.resumeBatch(batch.hubId, sessions: list)
            if let err { error = err }
            resuming = false
        }
    }
}
