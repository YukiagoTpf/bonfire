import SwiftUI

/// Layout mode for a question whose options carry previews (docs/ui-guidelines.md 8.7, 3.5).
enum QuestionPreviewLayout: Equatable {
    /// Regular width (iPad / wide window): option list left, single preview pane right.
    case sideBySide
    /// Compact width (iPhone / narrow split / accessibility type): single preview below the list,
    /// collapsed by default behind 「看预览」.
    case stackedCollapsed

    static let sideBySideMinWidth: CGFloat = 560

    static func resolve(
        horizontalSizeClass: UserInterfaceSizeClass?,
        availableWidth: CGFloat? = nil,
        isAccessibilitySize: Bool = false
    ) -> QuestionPreviewLayout {
        guard !isAccessibilitySize, horizontalSizeClass == .regular else {
            return .stackedCollapsed
        }
        if let availableWidth, availableWidth < sideBySideMinWidth {
            return .stackedCollapsed
        }
        return .sideBySide
    }
}

/// Pure state machine for `QuestionsForm`: option ordering, preview selection,
/// pick-vs-submit rules, optional note handling, and resolution building
/// (docs/protocol.md §7.4, docs/ui-guidelines.md 8.12).
struct QuestionFormState: Equatable {
    enum PickOutcome: Equatable {
        case none
        case submit
        case advance
    }

    let questions: [Bonfire_V1_Question]
    var picked: [[String]]
    var texts: [String]
    var writing: [Bool]
    /// Pointer-hovered original option index per question (iPad).
    var hovered: [Int?]
    /// Last picked/toggled original option index per question.
    var peeked: [Int?]
    /// Compact-width preview disclosure state per question (collapsed by default).
    var previewExpanded: [Bool]
    /// Current question index; `questions.count` is the multi-question summary page.
    var page: Int = 0
    var forward: Bool = true

    init(questions: [Bonfire_V1_Question]) {
        self.questions = questions
        self.picked = questions.map { _ in [] }
        self.texts = questions.map { _ in "" }
        self.writing = questions.map { _ in false }
        self.hovered = questions.map { _ in nil }
        self.peeked = questions.map { _ in nil }
        self.previewExpanded = questions.map { _ in false }
    }

    static func hasPreviews(_ q: Bonfire_V1_Question) -> Bool {
        q.options.contains { !$0.preview.isEmpty }
    }

    /// Preview questions accept no standalone free-text answer: words go with
    /// the picked option as an optional note (docs/protocol.md §7.4).
    static func notesOnly(_ q: Bonfire_V1_Question) -> Bool {
        hasPreviews(q)
    }

    /// Recommended options come first; answers still carry the original label.
    static func orderedIndices(for q: Bonfire_V1_Question) -> [Int] {
        q.options.indices.filter { isRecommended(q.options[$0].label) }
            + q.options.indices.filter { !isRecommended(q.options[$0].label) }
    }

    /// Option label with "(Recommended)" stripped for display beside the 「推荐」 tag
    /// or inside preview captions.
    static func cleanOptionTitle(_ label: String) -> String {
        isRecommended(label) ? String(displayLabel(label).dropLast(4)) : label
    }

    var paged: Bool { questions.count > 1 }

    /// One single-choice question without previews: a tap answers it immediately.
    var oneTap: Bool {
        questions.count == 1 && !questions[0].multiSelect && !Self.hasPreviews(questions[0])
    }

    func isAnswered(_ i: Int) -> Bool {
        guard questions.indices.contains(i) else { return false }
        if Self.notesOnly(questions[i]) {
            return !picked[i].isEmpty
        }
        return !picked[i].isEmpty || !texts[i].trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var canSubmitAll: Bool {
        questions.indices.allSatisfy(isAnswered)
    }

    /// Original option index whose preview is shown for question `i`:
    /// pointer hover -> picked / last toggled -> first in display order.
    func previewOptionIndex(for i: Int) -> Int? {
        guard questions.indices.contains(i) else { return nil }
        let q = questions[i]
        guard !q.options.isEmpty else { return nil }
        if let h = hovered[i], q.options.indices.contains(h) { return h }
        if let p = peeked[i], q.options.indices.contains(p) { return p }
        return Self.orderedIndices(for: q).first
    }

    /// Explicit action button title for the current page, or nil when one-tap hides it.
    var actionLabel: String? {
        guard !questions.isEmpty else { return nil }
        if !paged {
            let q = questions[0]
            if Self.hasPreviews(q) {
                return q.multiSelect ? "提交回答" : "就选这个"
            }
            if !oneTap || !texts[0].isEmpty {
                return "提交回答"
            }
            return nil
        } else if page < questions.count {
            return page == questions.count - 1 ? "看一下再提交" : "继续"
        } else {
            return "提交回答"
        }
    }

    var actionEnabled: Bool {
        guard !questions.isEmpty else { return false }
        if !paged {
            return isAnswered(0)
        } else if page < questions.count {
            return isAnswered(page)
        } else {
            return canSubmitAll
        }
    }

    func noteRowLabel(for i: Int) -> String {
        guard questions.indices.contains(i) else { return "其他回答…" }
        return Self.notesOnly(questions[i]) ? "加备注…" : "其他回答…"
    }

    func noteFieldPlaceholder(for i: Int) -> String {
        guard questions.indices.contains(i) else { return "自己写答案" }
        return Self.notesOnly(questions[i]) ? "加备注…" : "自己写答案"
    }

    /// Handles tapping an option at `displayIndex` (index into `orderedIndices(for:)`).
    /// Preview options never auto-submit or auto-advance on pick.
    @discardableResult
    mutating func pick(questionIndex i: Int, displayIndex k: Int) -> PickOutcome {
        guard questions.indices.contains(i) else { return .none }
        let q = questions[i]
        let order = Self.orderedIndices(for: q)
        guard order.indices.contains(k) else { return .none }
        let orig = order[k]
        let label = q.options[orig].label
        let previews = Self.hasPreviews(q)

        if q.multiSelect {
            if let at = picked[i].firstIndex(of: label) {
                picked[i].remove(at: at)
                if let last = picked[i].last, let lastIdx = q.options.firstIndex(where: { $0.label == last }) {
                    peeked[i] = lastIdx
                } else {
                    peeked[i] = orig
                }
            } else {
                picked[i].append(label)
                peeked[i] = orig
            }
            return .none
        }

        picked[i] = [label]
        peeked[i] = orig
        guard !previews, texts[i].isEmpty else { return .none }
        if oneTap { return .submit }
        if paged { return .advance }
        return .none
    }

    mutating func setHover(questionIndex i: Int, originalIndex: Int?, hovering: Bool) {
        guard hovered.indices.contains(i) else { return }
        if hovering {
            hovered[i] = originalIndex
        } else if hovered[i] == originalIndex {
            hovered[i] = nil
        }
    }

    mutating func togglePreview(for i: Int) {
        guard previewExpanded.indices.contains(i) else { return }
        previewExpanded[i].toggle()
    }

    mutating func go(_ p: Int) {
        forward = p > page
        page = p
    }

    func buildResolution() -> Resolution {
        .with {
            $0.answers = .with {
                $0.answers = questions.enumerated().map { i, q in
                    .with {
                        $0.question = q.question
                        if !q.id.isEmpty { $0.questionID = q.id }
                        $0.selected = picked[i]
                        $0.text = texts[i].trimmingCharacters(in: .whitespacesAndNewlines)
                    }
                }
            }
        }
    }
}

/// A card answered in full on the session page: several questions, multiple
/// choice and own answers, plan feedback, typed dialog answers
/// (docs/protocol.md §7).
struct InteractionPanel: View {
    let ix: Interaction
    let agent: String
    var onOpenTerminal: (() -> Void)? = nil
    /// Shown quietly when the hub accepted an answer but kept the card pending past 30 s.
    var slowConfirmNote: Bool = false
    /// Optional per-card draft bindings (used by `SessionCardDockView` across 1/N paging).
    var permissionDraft: Binding<PermissionCardDraft>? = nil
    var questionDraft: Binding<QuestionFormState>? = nil
    var planDraft: Binding<String>? = nil
    var dialogDraft: Binding<String>? = nil
    /// Optional external failure binding so failed answers survive 1/N paging (R9).
    var externalFailure: Binding<CardAnswerFailure?>? = nil
    /// Reports in-flight sending state to the dock so paging can lock while sending (R9).
    var onBusyChange: ((Bool) -> Void)? = nil
    /// When true, renders without its own outer card chrome because the dock card supplies it.
    var embeddedInDock: Bool = false
    /// Optional headline override (e.g. Task mode 「「写迁移脚本」申请运行命令」; layout 13.5).
    var headlineOverride: String? = nil
    /// Optional quiet leading action on the card action bar (e.g. 「看对话」; layout 13.5).
    var leadingAction: (label: String, action: () -> Void)? = nil
    let onAnswer: (Resolution) async -> CardAnswerFailure?

    @State private var busy = false
    @State private var localFailure: CardAnswerFailure?
    @State private var answered = 0
    @State private var failed = 0

    private var activeFailure: CardAnswerFailure? {
        externalFailure?.wrappedValue ?? localFailure
    }

    var body: some View {
        let currentFailure = activeFailure
        let content = VStack(alignment: .leading, spacing: Space.lg) {
            HStack(spacing: Space.md) {
                HStateMark(kind: .asks, size: 10, slot: true)
                Text(headlineOverride ?? cardTitle(ix, agent: agent))
                    .font(.dsBaseMedium)
                    .foregroundStyle(Color.textPrimary)
                Spacer(minLength: 0)
                if let leadingAction, !isPermissionCard {
                    Button(leadingAction.label, action: leadingAction.action)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                        .buttonStyle(.plain)
                        .frame(minHeight: 32)
                }
            }
            if slowConfirmNote {
                NoticeLine(kind: .info, text: "还在等电脑确认")
                    .font(.dsXs)
            }
            if let currentFailure {
                CardFailureBanner(
                    failure: currentFailure,
                    onOpenTerminal: currentFailure.offerTerminal ? onOpenTerminal : nil
                )
                .motionTransition(.blurReplace)
            }
            switch ix.content {
            case .question(let q):
                QuestionsForm(
                    questions: q.questions,
                    busy: busy,
                    externalDraft: questionDraft,
                    submit: answer
                )
                .id(ix.id)
            case .plan(let p):
                PlanForm(plan: p.planMarkdown, busy: busy, externalDraft: planDraft, submit: answer)
            case .permission(let p):
                PermissionForm(
                    request: p,
                    via: ix.via,
                    busy: busy,
                    embeddedInDock: embeddedInDock,
                    externalDraft: permissionDraft,
                    leadingAction: leadingAction,
                    submit: answer
                )
            case .dialog(let d):
                DialogForm(dialog: d, busy: busy, externalDraft: dialogDraft, submit: answer)
            case .form(let f):
                VStack(alignment: .leading, spacing: Space.sm) {
                    if !f.title.isEmpty { Text(f.title).font(.dsBaseMedium) }
                    if !f.message.isEmpty { Text(f.message).font(.dsBase) }
                    Text("在新版里回答").font(.dsSm).foregroundStyle(Color.textSecondary)
                }
            case nil:
                if !ix.title.isEmpty {
                    Text(ix.title).font(.dsBase)
                }
                if ix.via == .runtime {
                    Text("在新版里回答").font(.dsSm).foregroundStyle(Color.textSecondary)
                }
            }
            if ix.via != .runtime {
                Button("交给电脑处理") { answer(.with { $0.handBack = .init() }) }
                    .font(.dsXs)
                    .foregroundStyle(Color.textSecondary)
                    .buttonStyle(.plain)
                    .frame(minHeight: 32)
                    .disabled(busy)
            }
        }
        .motion(Motion.snappy, value: currentFailure)
        .sensoryFeedback(.success, trigger: answered)
        .sensoryFeedback(.error, trigger: failed)

        if embeddedInDock {
            content
        } else {
            content
                .padding(Space.xl)
                .bonfireCard(cornerRadius: Radius.sheet)
        }
    }

    private var isPermissionCard: Bool {
        if case .permission = ix.content { return true }
        return false
    }

    private func answer(_ r: Resolution) {
        busy = true
        onBusyChange?(true)
        localFailure = nil
        externalFailure?.wrappedValue = nil
        Task {
            let result = await onAnswer(r)
            localFailure = result
            externalFailure?.wrappedValue = result
            if result == nil {
                answered += 1
            } else {
                failed += 1
                if let msg = result?.message {
                    AccessibilityNotification.Announcement("出错：\(msg)").post()
                }
            }
            busy = false
            onBusyChange?(false)
        }
    }
}

/// Top-of-card failure banner shown right where the user is looking, with a
/// 「看终端」 button on NOT_CONFIRMED refusals when the session has a terminal
/// (docs/ui-guidelines.md 1.6, 1.7, 3.5, 4.6, 5.7, 5.10).
private struct CardFailureBanner: View {
    let failure: CardAnswerFailure
    let onOpenTerminal: (() -> Void)?

    var body: some View {
        Group {
            if let onOpenTerminal {
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .center, spacing: 10) {
                        labelView
                        Spacer(minLength: 4)
                        terminalButton(onOpenTerminal)
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        labelView
                        terminalButton(onOpenTerminal)
                    }
                }
            } else {
                labelView
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, Space.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
        .overlay {
            RoundedRectangle(cornerRadius: 12)
                .strokeBorder(Color(uiColor: .separator).opacity(0.45))
        }
    }

    private var labelView: some View {
        HStack(alignment: .center, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(Color.danger)
                .accessibilityHidden(true)
            Text(failure.message)
                .font(.footnote)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("出错：\(failure.message)")
    }

    private func terminalButton(_ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text("看终端")
                .lineLimit(1)
                .fixedSize()
        }
        .buttonStyle(.bordered)
        .buttonBorderShape(.capsule)
        .controlSize(.small)
        .tint(.primary)
        .accessibilityLabel("看终端")
    }
}

/// Choices in one rounded box, each behind a numbered circle (single choice) or
/// rounded checkbox (multi-select). "(Recommended)" becomes a small muted tag
/// while the answer keeps the original words (docs/ui-guidelines.md 8.12).
private struct OptionBox<Footer: View>: View {
    struct Option { let label: String; var detail = "" }

    let options: [Option]
    var picked: Set<Int> = []
    /// Display index currently shown in a sibling preview pane (subtle highlight).
    var highlighted: Int?
    var multiSelect = false
    let enabled: Bool
    /// Rows a thumb hits easily: for questions taken one at a time.
    var tall = false
    let onPick: (Int) -> Void
    var onHover: ((Int, Bool) -> Void)?
    @ViewBuilder var footer: Footer

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(options.enumerated()), id: \.offset) { i, o in
                if i > 0 { Divider().padding(.leading, 48) }
                Button { onPick(i) } label: {
                    HStack(spacing: 12) {
                        indicator(index: i, isPicked: picked.contains(i))
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(QuestionFormState.cleanOptionTitle(o.label))
                                    .font(.subheadline).foregroundStyle(.primary)
                                    .multilineTextAlignment(.leading)
                                    .fixedSize(horizontal: false, vertical: true)
                                if isRecommended(o.label) {
                                    Tag("推荐")
                                }
                            }
                            if !o.detail.isEmpty {
                                // Long descriptions wrap in full rather than cut short.
                                Text(o.detail).font(.footnote).foregroundStyle(.secondary)
                                    .multilineTextAlignment(.leading)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 12).padding(.vertical, tall ? 14 : 10)
                    .frame(minHeight: tall ? 52 : 44)
                    .background(highlighted == i ? Color.primary.opacity(0.05) : Color.clear)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(!enabled)
                .onHover { hovering in onHover?(i, hovering) }
                .accessibilityAddTraits(picked.contains(i) ? .isSelected : [])
            }
            footer
        }
        .background(Color.surface, in: .rect(cornerRadius: Radius.card))
        .overlay {
            RoundedRectangle(cornerRadius: Radius.card)
                .strokeBorder(Color.line, lineWidth: 0.5)
        }
        .clipShape(.rect(cornerRadius: Radius.card))
        .motion(Motion.snappy, value: picked)
    }

    @ViewBuilder
    private func indicator(index i: Int, isPicked: Bool) -> some View {
        if multiSelect {
            ZStack {
                if isPicked {
                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                        .fill(Color.ink)
                    Image(systemName: "checkmark")
                        .font(.caption.weight(.bold))
                        .foregroundStyle(Color(uiColor: .systemBackground))
                        .transition(.scale.combined(with: .opacity))
                } else {
                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                        .strokeBorder(Color(uiColor: .tertiaryLabel), lineWidth: 1.5)
                }
            }
            .frame(width: 22, height: 22)
        } else {
            ZStack {
                Circle().fill(isPicked ? Color.ink : Color(uiColor: .tertiarySystemFill))
                if isPicked {
                    Image(systemName: "checkmark").font(.caption.weight(.bold))
                        .foregroundStyle(Color(uiColor: .systemBackground))
                        .transition(.scale.combined(with: .opacity))
                } else {
                    Text("\(i + 1)").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                }
            }
            .frame(width: 24, height: 24)
        }
    }
}

extension OptionBox where Footer == EmptyView {
    init(options: [Option], picked: Set<Int> = [], enabled: Bool, tall: Bool = false, onPick: @escaping (Int) -> Void) {
        self.init(options: options, picked: picked, enabled: enabled, tall: tall, onPick: onPick) { EmptyView() }
    }
}

/// Monospace preview body: no wrap, no truncation, scrolls both ways inside a
/// bounded height; shows muted 「这个选项没有预览」 when empty.
private struct PreviewScrollContent: View {
    let text: String
    let minHeight: CGFloat
    let maxHeight: CGFloat

    @State private var measuredHeight: CGFloat = 140

    var body: some View {
        if text.isEmpty {
            Text("这个选项没有预览")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, minHeight: minHeight, alignment: .center)
                .padding(12)
        } else {
            ScrollView([.horizontal, .vertical]) {
                Text(text)
                    .font(.mono)
                    .foregroundStyle(.primary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: true, vertical: true)
                    .padding(12)
                    .frame(minWidth: 1, alignment: .topLeading)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                        if h > 0 { measuredHeight = h }
                    }
            }
            .scrollIndicators(.automatic)
            .frame(height: min(max(measuredHeight, minHeight), maxHeight))
            .accessibilityHint("预览")
        }
    }
}

/// Side-by-side preview pane for regular-width windows (iPad / wide split).
private struct QuestionPreviewPane: View {
    let optionTitle: String
    let preview: String

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                Text("预览")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                if !optionTitle.isEmpty {
                    Text("·")
                        .font(.caption)
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                    Text(optionTitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, Space.md)
            Divider()
            PreviewScrollContent(text: preview, minHeight: 140, maxHeight: 300)
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
        .overlay {
            RoundedRectangle(cornerRadius: 14)
                .strokeBorder(Color(uiColor: .separator).opacity(0.35))
        }
    }
}

/// Compact-width single preview row below the option list, collapsed by default
/// behind 「看预览」; expanded it scrolls inside itself (never all options at once).
private struct CompactPreviewDisclosure: View {
    let optionTitle: String
    let preview: String
    let expanded: Bool
    let onToggle: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button(action: onToggle) {
                HStack(spacing: 8) {
                    Text("看预览")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                        .fixedSize()
                    if !optionTitle.isEmpty {
                        Text(optionTitle)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                    Image(systemName: expanded ? "chevron.up" : "chevron.down")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, Space.md)
                .frame(minHeight: 44)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(optionTitle.isEmpty ? "看预览" : "看预览，\(optionTitle)")
            .accessibilityValue(expanded ? "已展开" : "已收起")

            if expanded {
                Divider()
                PreviewScrollContent(text: preview, minHeight: 64, maxHeight: 240)
                    .transition(.opacity)
            }
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
        .overlay {
            RoundedRectangle(cornerRadius: 14)
                .strokeBorder(Color(uiColor: .separator).opacity(0.35))
        }
        .motion(Motion.snappy, value: expanded)
    }
}

/// Questions one at a time (docs/ui-polish.md U4, docs/ui-guidelines.md 8.12):
/// a pick on a single choice without previews moves on (or answers when alone);
/// with previews, a pick only picks and the explicit button answers.
private struct QuestionsForm: View {
    let questions: [Bonfire_V1_Question]
    let busy: Bool
    var externalDraft: Binding<QuestionFormState>? = nil
    let submit: (Resolution) -> Void

    @State private var localForm: QuestionFormState
    @State private var availableWidth: CGFloat?
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    init(
        questions: [Bonfire_V1_Question],
        busy: Bool,
        externalDraft: Binding<QuestionFormState>? = nil,
        submit: @escaping (Resolution) -> Void
    ) {
        self.questions = questions
        self.busy = busy
        self.externalDraft = externalDraft
        self.submit = submit
        _localForm = State(initialValue: externalDraft?.wrappedValue ?? QuestionFormState(questions: questions))
    }

    private var form: QuestionFormState {
        get { externalDraft?.wrappedValue ?? localForm }
        nonmutating set {
            if let externalDraft {
                externalDraft.wrappedValue = newValue
            } else {
                localForm = newValue
            }
        }
    }

    private var formBinding: Binding<QuestionFormState> {
        externalDraft ?? $localForm
    }

    private var previewLayout: QuestionPreviewLayout {
        QuestionPreviewLayout.resolve(
            horizontalSizeClass: sizeClass,
            availableWidth: availableWidth,
            isAccessibilitySize: dynamicTypeSize.isAccessibilitySize
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if form.picked.count == questions.count {
                if form.paged { progress }
                Group {
                    if form.page < questions.count {
                        question(form.page, questions[form.page])
                    } else {
                        summary
                    }
                }
                .id(form.page)
                .transition(.asymmetric(
                    insertion: .move(edge: form.forward ? .trailing : .leading).combined(with: .opacity),
                    removal: .opacity
                ))
                actions
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { w in
            if w > 0 { availableWidth = w }
        }
        .motion(Motion.snappy, value: form.page)
        .contentShape(.rect)
        .gesture(DragGesture(minimumDistance: 30).onEnded { v in
            guard form.paged, abs(v.translation.width) > abs(v.translation.height) else { return }
            if v.translation.width < -60, form.page < questions.count, form.isAnswered(form.page) { form.go(form.page + 1) }
            if v.translation.width > 60, form.page > 0 { form.go(form.page - 1) }
        })
    }

    private var progress: some View {
        HStack(spacing: 8) {
            if form.page > 0 {
                Button("上一题", systemImage: "chevron.left") { form.go(form.page - 1) }
                    .labelStyle(.iconOnly).font(.footnote.weight(.semibold)).disabled(busy)
                    .frame(width: 44, height: 44).contentShape(.rect)
                    .padding(.vertical, -12).padding(.leading, -14)
            }
            // "1/3 · 骨架": where in the questions, and what this one is about.
            Text(form.page < questions.count ? progressLabel(form.page) : "看一下再提交")
                .font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                .lineLimit(1)
                .contentTransition(.numericText())
            Spacer()
            HStack(spacing: 4) {
                ForEach(0...questions.count, id: \.self) { i in
                    Capsule()
                        .fill(i <= form.page ? Color.ink : Color(uiColor: .tertiarySystemFill))
                        .frame(width: i == form.page ? 16 : 6, height: 6)
                }
            }
        }
    }

    @ViewBuilder private var actions: some View {
        if let label = form.actionLabel {
            let isSubmit = !form.paged || form.page >= questions.count
            Button {
                if isSubmit {
                    submit(form.buildResolution())
                } else {
                    form.go(form.page + 1)
                }
            } label: {
                Text(label)
                    .lineLimit(1)
                    .opacity(busy && isSubmit ? 0 : 1)
                    .overlay { if busy && isSubmit { ProgressView().controlSize(.small) } }
            }
            .answerStyle(primary: false)
            .disabled(!form.actionEnabled || busy)
            .accessibilityLabel(label)
        }
    }

    /// Each question with its answer; a tap goes back to change it.
    private var summary: some View {
        VStack(spacing: 0) {
            ForEach(Array(questions.enumerated()), id: \.offset) { i, q in
                if i > 0 { Divider().padding(.leading, 12) }
                Button { form.go(i) } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(q.header.isEmpty ? q.question : q.header)
                                .font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                            Text(answerText(i)).font(.subheadline).foregroundStyle(.primary)
                        }
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .padding(.horizontal, 12).padding(.vertical, Space.md)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain).disabled(busy)
            }
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
    }

    private func answerText(_ i: Int) -> String {
        (form.picked[i].map(displayLabel) + [form.texts[i].trimmingCharacters(in: .whitespacesAndNewlines)].filter { !$0.isEmpty })
            .joined(separator: "、")
    }

    private func progressLabel(_ i: Int) -> String {
        let h = questions[i].header
        return "\(i + 1)/\(questions.count)" + (h.isEmpty ? "" : " · \(h)")
    }

    @ViewBuilder private func question(_ i: Int, _ q: Bonfire_V1_Question) -> some View {
        let order = QuestionFormState.orderedIndices(for: q)
        let previews = QuestionFormState.hasPreviews(q)
        let previewOrig = previews ? form.previewOptionIndex(for: i) : nil
        let previewDisplay = previewOrig.flatMap { order.firstIndex(of: $0) }
        let previewOption = previewOrig.map { q.options[$0] }
        let previewTitle = previewOption.map { QuestionFormState.cleanOptionTitle($0.label) } ?? ""
        let previewText = previewOption?.preview ?? ""

        VStack(alignment: .leading, spacing: 10) {
            // Several questions carry the header in the progress line.
            if !q.header.isEmpty && !form.paged {
                Text(q.header).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
            }
            Text(q.question).font(.body).fixedSize(horizontal: false, vertical: true)

            if previews && previewLayout == .sideBySide {
                HStack(alignment: .top, spacing: 12) {
                    optionList(i, q, order: order, highlighted: previewDisplay)
                        .frame(maxWidth: .infinity)
                    QuestionPreviewPane(optionTitle: previewTitle, preview: previewText)
                        .frame(maxWidth: .infinity)
                }
            } else {
                optionList(i, q, order: order, highlighted: nil)
                if previews {
                    CompactPreviewDisclosure(
                        optionTitle: previewTitle,
                        preview: previewText,
                        expanded: form.previewExpanded[i],
                        onToggle: { form.togglePreview(for: i) }
                    )
                }
            }
        }
    }

    private func optionList(_ i: Int, _ q: Bonfire_V1_Question, order: [Int], highlighted: Int?) -> some View {
        let chosen = Set(order.indices.filter { form.picked[i].contains(q.options[order[$0]].label) })
        let previews = QuestionFormState.hasPreviews(q)
        return OptionBox(
            options: order.map { .init(label: q.options[$0].label, detail: q.options[$0].description_p) },
            picked: chosen,
            highlighted: highlighted,
            multiSelect: q.multiSelect,
            enabled: !busy,
            tall: true,
            onPick: { k in
                let outcome = form.pick(questionIndex: i, displayIndex: k)
                switch outcome {
                case .none:
                    break
                case .submit:
                    submit(form.buildResolution())
                case .advance:
                    // Let the check show, then move on.
                    Task {
                        try? await Task.sleep(for: .milliseconds(250))
                        if form.page == i { form.go(i + 1) }
                    }
                }
            },
            onHover: previews ? { k, hovering in
                form.setHover(questionIndex: i, originalIndex: order[k], hovering: hovering)
            } : nil
        ) {
            Divider().padding(.leading, 48)
            // "Something else": a row that turns into a field. With previews
            // the words are an optional note sent with the pick (protocol §7.4).
            if form.writing[i] {
                TextField(form.noteFieldPlaceholder(for: i), text: formBinding.texts[i], axis: .vertical)
                    .font(.dsBase)
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, Space.lg)
                    .frame(minHeight: 44)
                    .accessibilityIdentifier("question.otherField")
            } else {
                Button { Motion.animate(Motion.snappy) { formBinding.wrappedValue.writing[i] = true } } label: {
                    Text(form.noteRowLabel(for: i))
                        .font(.dsBase).foregroundStyle(Color.textSecondary)
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                        .padding(.leading, 48).padding(.trailing, Space.lg)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain).disabled(busy)
            }
        }
    }
}

private struct PlanForm: View {
    let plan: String
    let busy: Bool
    var externalDraft: Binding<String>? = nil
    let submit: (Resolution) -> Void

    @State private var localFeedback = ""
    @State private var rejecting = false

    private var feedbackBinding: Binding<String> {
        externalDraft ?? $localFeedback
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.lg) {
            ScrollView {
                Markdown(text: plan, font: .dsBase).padding(Space.lg)
            }
            .frame(maxHeight: 260)
            .bonfireSunken(cornerRadius: Radius.control)

            if rejecting {
                VStack(alignment: .leading, spacing: Space.md) {
                    TextField("修改意见", text: feedbackBinding, axis: .vertical)
                        .font(.dsBase)
                        .padding(.horizontal, Space.lg)
                        .padding(.vertical, Space.md)
                        .bonfireSunken(cornerRadius: Radius.control)
                    HStack(spacing: Space.md) {
                        Button("取消") {
                            Motion.animate(Motion.snappy) { rejecting = false }
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        Spacer(minLength: 0)
                        Button("提交意见") {
                            submit(.with { $0.plan = .with { $0.approve = false; $0.feedback = feedbackBinding.wrappedValue } })
                        }
                        .answerStyle(primary: false)
                        .disabled(busy || feedbackBinding.wrappedValue.trimmed.isEmpty)
                    }
                }
            } else {
                // One consistent order (design-system 6, 7.2, layout 13.5): feedback left, approve right; light buttons only.
                HStack(spacing: Space.md) {
                    Button("提意见") {
                        Motion.animate(Motion.snappy) { rejecting = true }
                    }
                    .answerStyle(primary: false)
                    .disabled(busy)

                    Spacer(minLength: 0)

                    Menu {
                        Button("批准，accept edits") {
                            submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .acceptEdits } })
                        }
                        Button("批准，逐个确认") {
                            submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .default } })
                        }
                    } label: {
                        HStack(spacing: Space.xs) {
                            Text("批准计划")
                            Image(systemName: "chevron.down").font(.ds2xsMedium)
                        }
                    }
                    .answerStyle(primary: false)
                    .disabled(busy)
                }
            }
        }
        .motion(Motion.snappy, value: rejecting)
    }
}

/// Permission card form (docs/design-system.md 6, 7.2; docs/ui-guidelines.md 6.4):
/// - Shows the command itself (`permissionSubject`) in a sunken mono box, with optional note below.
/// - One button order everywhere: 「拒绝」 on the left, 「允许这一次」 on the right.
/// - All buttons stay light; wider scopes are opt-in via 「范围：只这一次 ▾」 and never offered for destructive commands.
/// - Destructive permissions use an inline two-step confirmation (「核对并允许…」 -> 「取消」 / 「确认允许这一次」).
private struct PermissionForm: View {
    let request: Bonfire_V1_PermissionRequest
    var via: Bonfire_V1_InteractionVia = .unspecified
    let busy: Bool
    var embeddedInDock: Bool = false
    var externalDraft: Binding<PermissionCardDraft>? = nil
    var leadingAction: (label: String, action: () -> Void)? = nil
    let submit: (Resolution) -> Void

    @State private var localDraft = PermissionCardDraft()

    private var draftBinding: Binding<PermissionCardDraft> {
        externalDraft ?? $localDraft
    }

    var body: some View {
        let p = request
        let destructive = isDestructive(p)
        let grants = destructive ? [] : permissionGrants(p)
        let once = offersOnce(p, via: via)
        let display = PermissionDisplayModel.build(from: p)
        let note = permissionNote(p)
        let allowedScopes: [Bonfire_V1_PermissionScope] = (once ? [.once] : []) + grants.map(\.scope)
        let selectedScope: Bonfire_V1_PermissionScope = {
            if destructive { return .once }
            let picked = draftBinding.wrappedValue.scope
            if allowedScopes.contains(picked) { return picked }
            return once ? .once : (grants.first?.scope ?? .once)
        }()
        let hasScopeMenu = !destructive && allowedScopes.count > 1

        VStack(alignment: .leading, spacing: Space.lg) {
            VStack(alignment: .leading, spacing: Space.sm) {
                if !p.toolName.isEmpty && display.subject.trimmed.isEmpty {
                    Text(p.toolName)
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                }
                // Full command visibility (ui-guidelines 6.4, R3, N5): short commands render in full;
                // commands past 6 lines / 240 chars offer an explicit expand toggle.
                // When embedded in the dock, expanded text renders directly so the dock's single ScrollView scrolls (no nested scroll).
                VStack(alignment: .leading, spacing: Space.xs) {
                    if display.isSubjectLong && draftBinding.wrappedValue.expandedCommand && !embeddedInDock {
                        ScrollView(.vertical) {
                            Text(display.subject)
                                .font(.mono)
                                .foregroundStyle(Color.textPrimary)
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(maxHeight: 220)
                    } else {
                        Text(display.subject)
                            .font(.mono)
                            .foregroundStyle(Color.textPrimary)
                            .lineLimit((display.isSubjectLong && !draftBinding.wrappedValue.expandedCommand) ? PermissionDisplayModel.collapsedLineCap : nil)
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if display.isSubjectLong {
                        Button(draftBinding.wrappedValue.expandedCommand ? "收起" : "展开完整命令") {
                            Motion.animate(Motion.snappy) {
                                draftBinding.wrappedValue.expandedCommand.toggle()
                            }
                        }
                        .font(.dsXsMedium)
                        .foregroundStyle(Color.textSecondary)
                        .buttonStyle(.plain)
                        .frame(minHeight: 28)
                    }
                }
                .padding(Space.lg)
                .bonfireSunken(cornerRadius: Radius.control)

                // Full tool input when it differs from the summary (ACP / headless Edit/Write; ui-guidelines 6.4, R3, N5).
                if let extra = display.extraInput {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        Text("详细输入")
                            .font(.ds2xsMedium)
                            .foregroundStyle(Color.textTertiary)
                        if display.isExtraInputLong && draftBinding.wrappedValue.expandedInput && !embeddedInDock {
                            ScrollView(.vertical) {
                                Text(extra)
                                    .font(.mono)
                                    .foregroundStyle(Color.textSecondary)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .textSelection(.enabled)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .frame(maxHeight: 180)
                        } else {
                            Text(extra)
                                .font(.mono)
                                .foregroundStyle(Color.textSecondary)
                                .lineLimit((display.isExtraInputLong && !draftBinding.wrappedValue.expandedInput) ? PermissionDisplayModel.collapsedLineCap : nil)
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        if display.isExtraInputLong {
                            Button(draftBinding.wrappedValue.expandedInput ? "收起" : "展开完整输入") {
                                Motion.animate(Motion.snappy) {
                                    draftBinding.wrappedValue.expandedInput.toggle()
                                }
                            }
                            .font(.dsXsMedium)
                            .foregroundStyle(Color.textSecondary)
                            .buttonStyle(.plain)
                            .frame(minHeight: 28)
                        }
                    }
                    .padding(Space.lg)
                    .bonfireSunken(cornerRadius: Radius.control)
                }

                if let note {
                    Text(note)
                        .font(.dsSm)
                        .foregroundStyle(Color.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !p.reason.isEmpty && p.reason != note {
                    Text(p.reason)
                        .font(.dsSm)
                        .foregroundStyle(Color.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            if destructive {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Image(systemName: BonfireIcon.alert.systemName)
                        .font(.dsXs)
                        .foregroundStyle(Color.warning)
                        .accessibilityHidden(true)
                    Text(once ? destructiveLine(p) : "\(destructiveLine(p)) · 这里只能拒绝")
                        .font(.dsSm)
                        .foregroundStyle(Color.warning)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
            }

            if hasScopeMenu && !draftBinding.wrappedValue.explaining {
                Menu {
                    if once {
                        Choice(title: "只这一次", on: selectedScope == .once) {
                            draftBinding.wrappedValue.scope = .once
                        }
                    }
                    ForEach(Array(grants.enumerated()), id: \.offset) { _, g in
                        Choice(
                            title: scopeMenuTitle(g.scope),
                            subtitle: g.note,
                            on: selectedScope == g.scope
                        ) {
                            draftBinding.wrappedValue.scope = g.scope
                        }
                    }
                } label: {
                    HStack(spacing: Space.xs) {
                        Text("范围：\(scopeMenuTitle(selectedScope))")
                            .foregroundStyle(selectedScope == .always ? Color.warning : Color.textSecondary)
                        Image(systemName: "chevron.down")
                            .font(.ds2xsMedium)
                            .foregroundStyle(Color.textTertiary)
                    }
                    .font(.dsSmMedium)
                    .padding(.horizontal, Space.lg)
                    .padding(.vertical, Space.sm)
                    .frame(minHeight: 36)
                    .background(Color.sunken, in: Capsule())
                }
                .disabled(busy)
                .accessibilityLabel("选择允许范围")
                .accessibilityValue(scopeMenuTitle(selectedScope))
            }

            if draftBinding.wrappedValue.explaining {
                VStack(alignment: .leading, spacing: Space.md) {
                    TextField("拒绝的理由（可选）", text: draftBinding.reason, axis: .vertical)
                        .font(.dsBase)
                        .padding(.horizontal, Space.lg)
                        .padding(.vertical, Space.md)
                        .bonfireSunken(cornerRadius: Radius.control)
                    HStack(spacing: Space.md) {
                        Button("取消") {
                            Motion.animate(Motion.snappy) { draftBinding.wrappedValue.explaining = false }
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        Spacer(minLength: 0)
                        let why = draftBinding.wrappedValue.reason.trimmed
                        Button(why.isEmpty ? "拒绝" : "拒绝并说明") {
                            submit(.with { $0.permission = .with { $0.allow = false; $0.message = why } })
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                    }
                }
            } else if destructive && draftBinding.wrappedValue.confirmingDestructive {
                VStack(alignment: .leading, spacing: Space.md) {
                    Text("确认执行不可逆操作？")
                        .font(.dsSmMedium)
                        .foregroundStyle(Color.danger)
                    Text(destructiveConfirm(p))
                        .font(.dsXs)
                        .foregroundStyle(Color.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: Space.md) {
                        Button("取消") {
                            Motion.animate(Motion.snappy) { draftBinding.wrappedValue.confirmingDestructive = false }
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        Spacer(minLength: 0)
                        Button {
                            submit(.with { $0.permission = .with { $0.allow = true; $0.scope = .once } })
                        } label: {
                            Text("确认允许这一次")
                                .opacity(busy ? 0 : 1)
                                .overlay { if busy { ProgressView().controlSize(.small) } }
                        }
                        .buttonStyle(.bordered)
                        .tint(Color.danger)
                        .buttonBorderShape(.capsule)
                        .disabled(busy)
                    }
                }
            } else {
                // Unified action order (design-system 6, 7.2, layout 13.5): [看对话] + 拒绝 left, 允许 right; light buttons only.
                HStack(spacing: Space.sm) {
                    if let leadingAction {
                        Button(action: leadingAction.action) {
                            Text(leadingAction.label)
                                .lineLimit(1)
                                .fixedSize()
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        Spacer(minLength: 0)
                    }
                    Menu {
                        Button("拒绝") {
                            submit(.with { $0.permission = .with { $0.allow = false } })
                        }
                        Button("拒绝并说明…") {
                            Motion.animate(Motion.snappy) { draftBinding.wrappedValue.explaining = true }
                        }
                    } label: {
                        Text("拒绝")
                            .lineLimit(1)
                            .fixedSize()
                    } primaryAction: {
                        submit(.with { $0.permission = .with { $0.allow = false } })
                    }
                    .answerStyle(primary: false)
                    .disabled(busy)
                    .accessibilityLabel("拒绝")
                    .accessibilityIdentifier("拒绝这个操作")

                    if leadingAction == nil {
                        Spacer(minLength: 0)
                    }

                    if destructive {
                        if once {
                            Button {
                                Motion.animate(Motion.snappy) { draftBinding.wrappedValue.confirmingDestructive = true }
                            } label: {
                                Text("核对并允许…")
                                    .lineLimit(1)
                                    .fixedSize()
                            }
                            .answerStyle(primary: false)
                            .disabled(busy)
                        }
                    } else if !allowedScopes.isEmpty {
                        Button {
                            submit(.with { $0.permission = .with { $0.allow = true; $0.scope = selectedScope } })
                        } label: {
                            Text(grantLabel(selectedScope))
                                .lineLimit(1)
                                .fixedSize()
                                .opacity(busy ? 0 : 1)
                                .overlay { if busy { ProgressView().controlSize(.small) } }
                        }
                        .answerStyle(primary: false)
                        .disabled(busy)
                        .accessibilityLabel(grantLabel(selectedScope))
                    }
                }
            }
        }
        .motion(Motion.snappy, value: draftBinding.wrappedValue.explaining)
        .motion(Motion.snappy, value: draftBinding.wrappedValue.confirmingDestructive)
    }

    private func scopeMenuTitle(_ scope: Bonfire_V1_PermissionScope) -> String {
        switch scope {
        case .once: "只这一次"
        case .session: "这个会话里都允许"
        case .always: "以后都允许"
        default: "这个会话里都允许"
        }
    }
}

private struct DialogForm: View {
    let dialog: Bonfire_V1_Dialog
    let busy: Bool
    var externalDraft: Binding<String>? = nil
    let submit: (Resolution) -> Void

    @State private var localTyped = ""

    private var typedBinding: Binding<String> {
        // Secret prompts never persist into shared dock drafts (ui-guidelines 6.5, R8).
        dialog.secret ? $localTyped : (externalDraft ?? $localTyped)
    }

    var body: some View {
        let d = dialog
        let choices = d.options.filter { $0.kind != "type_something" }
        if !d.header.isEmpty { Text(d.header).font(.dsSmMedium).foregroundStyle(Color.textSecondary) }
        if !d.question.isEmpty { Text(d.question).font(.dsBase) }
        if !d.detail.isEmpty {
            ScrollView { Text(d.detail).font(.mono).foregroundStyle(Color.textSecondary).frame(maxWidth: .infinity, alignment: .leading).padding(Space.lg) }
                .frame(maxHeight: 200)
                .bonfireSunken(cornerRadius: Radius.control)
        }
        OptionBox(options: choices.map { .init(label: $0.label, detail: $0.detail) }, enabled: !busy) { i in
            submit(.with { $0.dialog = .with { $0.optionKey = choices[i].key; $0.rev = d.rev } })
        }
        if let typeIn = d.options.first(where: { $0.kind == "type_something" }) {
            HStack(spacing: Space.md) {
                Group {
                    // A password prompt: never shown, never kept.
                    if d.secret { SecureField(typeIn.label, text: typedBinding) } else { TextField(typeIn.label, text: typedBinding) }
                }
                .padding(.horizontal, Space.lg).padding(.vertical, Space.md)
                .bonfireSunken(cornerRadius: Radius.control)
                Button("发送回答", systemImage: "arrow.up") {
                    submit(.with { $0.dialog = .with { $0.optionKey = typeIn.key; $0.text = typedBinding.wrappedValue; $0.rev = d.rev } })
                }
                .labelStyle(.iconOnly)
                .font(.dsBaseMedium)
                .frame(width: 32, height: 32)
                .buttonStyle(.bordered)
                .buttonBorderShape(.circle)
                .disabled(busy || typedBinding.wrappedValue.isEmpty)
            }
        }
    }
}
