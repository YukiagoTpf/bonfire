import SwiftUI

/// Bottom sheet presenting a Task's Workers list -> full-height Worker conversation
/// (docs/layout.md 13.6, 14.2).
///
/// - Opens at `.medium` detent in list mode; tapping a Worker expands to `.large` detent
///   and shows its full conversation (`SessionView` in `.taskWorker` mode) where the user
///   can speak directly (`跟 Worker 说…`) without forcing `TakeOver`.
struct WorkerSheet: View {
    let hubs: Hubs
    let hub: Hub
    let detail: TaskPageDetail
    @Binding var selectedWorkerKey: String?
    var onNewWorker: (() -> Void)? = nil
    let onFinishWorker: (WorkerCardModel) -> Void
    let onDismiss: () -> Void

    @State private var detent: PresentationDetent
    @Environment(\.displayScale) private var displayScale

    init(
        hubs: Hubs,
        hub: Hub,
        detail: TaskPageDetail,
        selectedWorkerKey: Binding<String?>,
        onNewWorker: (() -> Void)? = nil,
        onFinishWorker: @escaping (WorkerCardModel) -> Void,
        onDismiss: @escaping () -> Void
    ) {
        self.hubs = hubs
        self.hub = hub
        self.detail = detail
        self._selectedWorkerKey = selectedWorkerKey
        self.onNewWorker = onNewWorker
        self.onFinishWorker = onFinishWorker
        self.onDismiss = onDismiss
        self._detent = State(initialValue: selectedWorkerKey.wrappedValue == nil ? .medium : .large)
    }

    private var activeWorker: WorkerCardModel? {
        guard let key = selectedWorkerKey else { return nil }
        return detail.worker(for: key)
    }

    var body: some View {
        VStack(spacing: 0) {
            if let key = selectedWorkerKey, let worker = activeWorker {
                conversationView(workerKey: key, worker: worker)
            } else {
                listView
            }
        }
        .background(Color.bg.ignoresSafeArea())
        .presentationDetents([.medium, .large], selection: $detent)
        .presentationDragIndicator(.visible)
        .onChange(of: selectedWorkerKey) { _, next in
            if next != nil {
                Motion.animate(Motion.sheet) { detent = .large }
            }
        }
    }

    // MARK: - List View

    private var listView: some View {
        let hairline = 1 / max(displayScale, 1)
        return VStack(spacing: 0) {
            HStack(spacing: Space.md) {
                Image(systemName: BonfireIcon.worker.systemName)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 16, height: 16)
                    .foregroundStyle(Color.textSecondary)
                    .accessibilityHidden(true)
                Text("Worker")
                    .font(.dsLg)
                    .foregroundStyle(Color.textPrimary)
                Text("\(detail.workerPill.total)")
                    .font(.rowMeta)
                    .foregroundStyle(Color.textTertiary)
                Spacer(minLength: Space.sm)
                if let onNewWorker {
                    Button {
                        onNewWorker()
                    } label: {
                        Image(systemName: BonfireIcon.add.systemName)
                            .font(.dsBaseMedium)
                            .foregroundStyle(Color.textSecondary)
                            .frame(width: 40, height: 40)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("新建 Worker")
                    .accessibilityIdentifier("workerSheet.add")
                }
                Button(action: onDismiss) {
                    Image(systemName: BonfireIcon.close.systemName)
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.textSecondary)
                        .frame(width: 36, height: 36)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("关闭")
                .accessibilityIdentifier("workerSheet.close")
            }
            .padding(.leading, Space.xl)
            .padding(.trailing, Space.md)
            .frame(minHeight: 52)
            .overlay(alignment: .bottom) {
                Color.line.frame(height: hairline)
            }

            ScrollView {
                VStack(alignment: .leading, spacing: Space.md) {
                    if detail.activeWorkers.isEmpty && detail.finishedWorkers.isEmpty {
                        Text("没有 Worker")
                            .font(.dsSm)
                            .foregroundStyle(Color.textTertiary)
                            .frame(maxWidth: .infinity, alignment: .center)
                            .padding(.vertical, Space.xxxl)
                    } else {
                        ForEach(detail.activeWorkers) { worker in
                            TaskWorkerCardView(
                                worker: worker,
                                showParentLeader: detail.leaders.count > 1,
                                turnStartedAtMs: hub.fleet.sessions[worker.id]?.turnStartedAtMs,
                                onTap: {
                                    Motion.animate(Motion.sheet) {
                                        selectedWorkerKey = worker.id
                                        detent = .large
                                    }
                                }
                            )
                        }

                        if !detail.finishedWorkers.isEmpty {
                            CompletedWorkersFoldRow(
                                workers: detail.finishedWorkers,
                                style: .sheet,
                                showParentLeader: detail.leaders.count > 1
                            ) { key in
                                Motion.animate(Motion.sheet) {
                                    selectedWorkerKey = key
                                    detent = .large
                                }
                            }
                            .padding(.top, Space.xs)
                        }
                    }
                }
                .padding(.horizontal, Space.lg)
                .padding(.top, Space.lg)
                .padding(.bottom, Space.xxxl)
            }
        }
        .accessibilityIdentifier("workerSheet.list")
    }

    // MARK: - Conversation View

    private func conversationView(workerKey: String, worker: WorkerCardModel) -> some View {
        let hairline = 1 / max(displayScale, 1)
        let subtitleParts = [worker.agentName, detail.machineName].filter { !$0.isEmpty }
        let subtitle = subtitleParts.joined(separator: " · ")

        return VStack(spacing: 0) {
            HStack(spacing: Space.sm) {
                Button {
                    Motion.animate(Motion.sheet) {
                        selectedWorkerKey = nil
                    }
                } label: {
                    Image(systemName: BonfireIcon.back.systemName)
                        .font(.dsBaseMedium)
                        .foregroundStyle(Color.textPrimary)
                        .frame(width: 40, height: 44)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("返回 Worker 列表")
                .accessibilityIdentifier("workerSheet.back")

                AgentGlyph(agent: worker.agent)
                    .frame(width: 18, height: 18)
                    .foregroundStyle(Color.textSecondary)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 1) {
                    Text(worker.title)
                        .font(.dsBaseMedium)
                        .foregroundStyle(Color.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    if !subtitle.isEmpty {
                        Text(subtitle)
                            .font(.dsXs)
                            .foregroundStyle(Color.textTertiary)
                            .lineLimit(1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                if hub.hasTaskGroups && !worker.isFinished {
                    Button {
                        onFinishWorker(worker)
                    } label: {
                        Image(systemName: BonfireIcon.complete.systemName)
                            .font(.dsBaseMedium)
                            .foregroundStyle(Color.textSecondary)
                            .frame(width: 40, height: 44)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("完成 Worker \(worker.title)")
                    .accessibilityIdentifier("workerSheet.finish")
                }
            }
            .padding(.leading, Space.xs)
            .padding(.trailing, Space.md)
            .frame(minHeight: 52)
            .overlay(alignment: .bottom) {
                Color.line.frame(height: hairline)
            }

            SessionView(
                hubs: hubs,
                hub: hub,
                key: workerKey,
                openAtAsk: false,
                onOpen: { targetKey in
                    if detail.worker(for: targetKey) != nil {
                        selectedWorkerKey = targetKey
                    } else {
                        onDismiss()
                    }
                },
                onReplace: { newKey in
                    selectedWorkerKey = newKey
                },
                onDown: { targetKey in
                    if detail.worker(for: targetKey) != nil {
                        selectedWorkerKey = targetKey
                    }
                },
                onUp: { _ in
                    selectedWorkerKey = nil
                },
                displayMode: .taskWorker(
                    originSender: detail.originSender(forWorkerKey: workerKey, in: hub.fleet)
                )
            )
            .id(workerKey)
        }
        .accessibilityIdentifier("workerSheet.conversation")
    }
}
