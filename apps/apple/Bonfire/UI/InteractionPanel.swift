import SwiftUI

/// A card answered in full on the session page: several questions, multiple
/// choice and own answers, plan feedback, typed dialog answers
/// (docs/protocol.md §7).
struct InteractionPanel: View {
    let ix: Interaction
    let agent: String
    let onAnswer: (Resolution) async -> String?

    @State private var busy = false
    @State private var error: String?
    @State private var answered = 0
    @State private var failed = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 10) {
                CardIconTile(ix: ix, size: 28)
                Text(cardTitle(ix, agent: agent)).font(.headline)
            }
            switch ix.content {
            case .question(let q): QuestionsForm(questions: q.questions, busy: busy, submit: answer)
            case .plan(let p): PlanForm(plan: p.planMarkdown, busy: busy, submit: answer)
            case .permission(let p): PermissionForm(request: p, via: ix.via, busy: busy, submit: answer)
            case .dialog(let d): DialogForm(dialog: d, busy: busy, submit: answer)
            case .form(let f):
                VStack(alignment: .leading, spacing: 6) {
                    if !f.title.isEmpty { Text(f.title).font(.subheadline.weight(.semibold)) }
                    if !f.message.isEmpty { Text(f.message).font(.subheadline) }
                    Text("在新版里回答").font(.footnote).foregroundStyle(.secondary)
                }
            case nil:
                if !ix.title.isEmpty {
                    Text(ix.title).font(.subheadline)
                }
                if ix.via == .runtime {
                    Text("在新版里回答").font(.footnote).foregroundStyle(.secondary)
                }
            }
            if ix.via != .runtime {
                Button("交给电脑处理") { answer(.with { $0.handBack = .init() }) }
                    .font(.footnote).foregroundStyle(.secondary).buttonStyle(.plain).disabled(busy)
            }
            if let error {
                NoticeLine(kind: .error, text: error).font(.footnote)
                    .transition(.blurReplace)
            }
        }
        .padding(16)
        .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 22))
        .overlay { RoundedRectangle(cornerRadius: 22).strokeBorder(StateTone.needsYou.dot.opacity(0.3)) }
        .animation(.snappy, value: error)
        .sensoryFeedback(.success, trigger: answered)
        .sensoryFeedback(.error, trigger: failed)
    }

    private func answer(_ r: Resolution) {
        busy = true
        error = nil
        Task {
            error = await onAnswer(r)
            if error == nil { answered += 1 } else { failed += 1 }
            busy = false
        }
    }
}

/// Choices in one rounded box, each behind a numbered circle as in the
/// terminal; a picked one shows a check. "(Recommended)" becomes a small tag,
/// while the answer keeps the original words. An option with a preview
/// shows it under its row when it is the one previewing.
private struct OptionBox<Footer: View>: View {
    struct Option { let label: String; var detail = ""; var preview = "" }

    let options: [Option]
    var picked: Set<Int> = []
    /// The option whose preview shows.
    var previewing: Int?
    let enabled: Bool
    /// Rows a thumb hits easily: for questions taken one at a time.
    var tall = false
    let onPick: (Int) -> Void
    @ViewBuilder var footer: Footer

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(options.enumerated()), id: \.offset) { i, o in
                if i > 0 { Divider().padding(.leading, 48) }
                Button { onPick(i) } label: {
                    HStack(spacing: 12) {
                        ZStack {
                            Circle().fill(picked.contains(i) ? Color.ink : Color(uiColor: .tertiarySystemFill))
                            if picked.contains(i) {
                                Image(systemName: "checkmark").font(.caption.weight(.bold))
                                    .foregroundStyle(Color(uiColor: .systemBackground))
                                    .transition(.scale.combined(with: .opacity))
                            } else {
                                Text("\(i + 1)").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                            }
                        }
                        .frame(width: 24, height: 24)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(isRecommended(o.label) ? String(displayLabel(o.label).dropLast(4)) : o.label)
                                    .font(.subheadline).foregroundStyle(.primary)
                                    .multilineTextAlignment(.leading)
                                    .fixedSize(horizontal: false, vertical: true)
                                if isRecommended(o.label) {
                                    Tag("推荐", color: Color(uiColor: .systemBackground), fill: .ink)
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
                        if !o.preview.isEmpty && previewing != i {
                            Image(systemName: "eye").font(.caption).foregroundStyle(.tertiary)
                                .accessibilityLabel("有预览")
                        }
                    }
                    .padding(.horizontal, 12).padding(.vertical, tall ? 14 : 10)
                    .frame(minHeight: tall ? 52 : 44)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(!enabled)
                .accessibilityAddTraits(picked.contains(i) ? .isSelected : [])
                if previewing == i && !o.preview.isEmpty {
                    PreviewBox(text: o.preview)
                        .padding(.leading, 48).padding(.trailing, 12).padding(.bottom, 12)
                        .transition(.opacity.combined(with: .move(edge: .top)))
                }
            }
            footer
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
        .animation(.snappy, value: picked)
        .animation(.snappy, value: previewing)
    }
}

extension OptionBox where Footer == EmptyView {
    init(options: [Option], picked: Set<Int> = [], enabled: Bool, tall: Bool = false, onPick: @escaping (Int) -> Void) {
        self.init(options: options, picked: picked, enabled: enabled, tall: tall, onPick: onPick) { EmptyView() }
    }
}

/// What choosing an option looks like, as the agent drew it: monospace,
/// each line kept whole, scrolled sideways when wider than the card.
private struct PreviewBox: View {
    let text: String

    var body: some View {
        ScrollView(.horizontal) {
            Text(text).font(.mono).foregroundStyle(.primary)
                .fixedSize(horizontal: true, vertical: true)
                .padding(10)
        }
        .scrollIndicators(.automatic)
        .background(Color(uiColor: .secondarySystemBackground), in: .rect(cornerRadius: 10))
        // The preview's own text is what VoiceOver reads; that it is one, after.
        .accessibilityHint("预览")
    }
}

/// A question whose options come with previews takes no answer of its own
/// words: words go with the chosen option as a note (docs/protocol.md §7.4).
private func notesOnly(_ q: Bonfire_V1_Question) -> Bool {
    !q.multiSelect && hasPreviews(q)
}

private func hasPreviews(_ q: Bonfire_V1_Question) -> Bool {
    q.options.contains { !$0.preview.isEmpty }
}

/// Questions one at a time (docs/ui-polish.md U4): a pick on a single
/// choice moves on, "继续" or a swipe otherwise; after the last, a summary
/// to check and submit. One single-choice question is answered by a tap.
/// Options with previews show the picked one's under it, and a pick waits
/// for "继续": the previews are there to compare (F17).
private struct QuestionsForm: View {
    let questions: [Bonfire_V1_Question]
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var picked: [[String]] = []
    @State private var texts: [String] = []
    @State private var writing: [Bool] = []
    /// Per question, the option (index into its options) whose preview shows.
    @State private var peek: [Int?] = []
    /// The question showing; questions.count is the summary.
    @State private var page = 0
    @State private var forward = true

    /// One single-choice question: a tap answers it.
    private var oneTap: Bool { questions.count == 1 && !questions[0].multiSelect && !hasPreviews(questions[0]) }
    private var paged: Bool { questions.count > 1 }

    private func answered(_ i: Int) -> Bool {
        if notesOnly(questions[i]) { return !picked[i].isEmpty }
        return !picked[i].isEmpty || !texts[i].trimmingCharacters(in: .whitespaces).isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if picked.count == questions.count {
                if paged { progress }
                Group {
                    if page < questions.count {
                        question(page, questions[page])
                    } else {
                        summary
                    }
                }
                .id(page)
                .transition(.asymmetric(insertion: .move(edge: forward ? .trailing : .leading).combined(with: .opacity),
                                        removal: .opacity))
                actions
            }
        }
        .animation(.snappy, value: page)
        .contentShape(.rect)
        .gesture(DragGesture(minimumDistance: 30).onEnded { v in
            guard paged, abs(v.translation.width) > abs(v.translation.height) else { return }
            if v.translation.width < -60, page < questions.count, answered(page) { go(page + 1) }
            if v.translation.width > 60, page > 0 { go(page - 1) }
        })
        .onAppear {
            picked = questions.map { _ in [] }
            texts = questions.map { _ in "" }
            writing = questions.map { _ in false }
            // As in the terminal, the first option's preview shows at once.
            peek = questions.map { q in q.options.firstIndex { !$0.preview.isEmpty } }
        }
    }

    private func go(_ p: Int) {
        forward = p > page
        page = p
    }

    private var progress: some View {
        HStack(spacing: 8) {
            if page > 0 {
                Button("上一题", systemImage: "chevron.left") { go(page - 1) }
                    .labelStyle(.iconOnly).font(.footnote.weight(.semibold)).disabled(busy)
                    .frame(width: 44, height: 44).contentShape(.rect)
                    .padding(.vertical, -12).padding(.leading, -14)
            }
            // "1/3 · 骨架": where in the questions, and what this one is about.
            Text(page < questions.count ? progressLabel(page) : "看一下再提交")
                .font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                .lineLimit(1)
                .contentTransition(.numericText())
            Spacer()
            HStack(spacing: 4) {
                ForEach(0...questions.count, id: \.self) { i in
                    Capsule()
                        .fill(i <= page ? Color.ink : Color(uiColor: .tertiarySystemFill))
                        .frame(width: i == page ? 16 : 6, height: 6)
                }
            }
        }
    }

    @ViewBuilder private var actions: some View {
        if !paged {
            if !oneTap || !texts[0].isEmpty {
                Button("提交回答") { submit(resolution()) }
                    .answerStyle(primary: false).disabled(!answered(0) || busy)
            }
        } else if page < questions.count {
            Button(page == questions.count - 1 ? "看一下再提交" : "继续") { go(page + 1) }
                .answerStyle(primary: false).disabled(!answered(page) || busy)
        } else {
            Button("提交回答") { submit(resolution()) }
                .answerStyle(primary: false).disabled(!questions.indices.allSatisfy(answered) || busy)
        }
    }

    /// Each question with its answer; a tap goes back to change it.
    private var summary: some View {
        VStack(spacing: 0) {
            ForEach(Array(questions.enumerated()), id: \.offset) { i, q in
                if i > 0 { Divider().padding(.leading, 12) }
                Button { go(i) } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(q.header.isEmpty ? q.question : q.header)
                                .font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                            Text(answerText(i)).font(.subheadline).foregroundStyle(.primary)
                        }
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 10)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain).disabled(busy)
            }
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
    }

    private func answerText(_ i: Int) -> String {
        (picked[i].map(displayLabel) + [texts[i].trimmingCharacters(in: .whitespaces)].filter { !$0.isEmpty })
            .joined(separator: "、")
    }

    private func progressLabel(_ i: Int) -> String {
        let h = questions[i].header
        return "\(i + 1)/\(questions.count)" + (h.isEmpty ? "" : " · \(h)")
    }

    @ViewBuilder private func question(_ i: Int, _ q: Bonfire_V1_Question) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            // Several questions carry the header in the progress line.
            if !q.header.isEmpty && !paged { Text(q.header).font(.footnote.weight(.semibold)).foregroundStyle(.secondary) }
            Text(q.question).font(.body).fixedSize(horizontal: false, vertical: true)
            // The recommended one first; the answer keeps the words, not the place.
            let order = q.options.indices.filter { isRecommended(q.options[$0].label) }
                + q.options.indices.filter { !isRecommended(q.options[$0].label) }
            let chosen = Set(order.indices.filter { picked[i].contains(q.options[order[$0]].label) })
            let previews = hasPreviews(q)
            OptionBox(options: order.map { .init(label: q.options[$0].label, detail: q.options[$0].description_p, preview: q.options[$0].preview) },
                      picked: chosen, previewing: peek[i].flatMap { order.firstIndex(of: $0) },
                      enabled: !busy, tall: true) { k in
                let label = q.options[order[k]].label
                if !q.options[order[k]].preview.isEmpty { peek[i] = order[k] }
                if q.multiSelect {
                    if let at = picked[i].firstIndex(of: label) { picked[i].remove(at: at) } else { picked[i].append(label) }
                } else {
                    picked[i] = [label]
                    // With previews a pick shows its preview and waits; so does one with words.
                    guard !previews, texts[i].isEmpty else { return }
                    if oneTap {
                        submit(resolution())
                    } else if paged {
                        // Let the check show, then move on.
                        Task {
                            try? await Task.sleep(for: .milliseconds(250))
                            if page == i { go(i + 1) }
                        }
                    }
                }
            } footer: {
                Divider().padding(.leading, 48)
                // "Something else": a row that turns into a field. With
                // previews the words are a note on the chosen option.
                if writing[i] {
                    TextField(notesOnly(q) ? "备注，跟着选的那项一起发" : "自己写答案", text: $texts[i], axis: .vertical)
                        .font(.subheadline).padding(.horizontal, 12).padding(.vertical, 12)
                } else {
                    Button { withAnimation(.snappy) { writing[i] = true } } label: {
                        Text(notesOnly(q) ? "加一句备注…" : "其他回答…").font(.subheadline).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.leading, 48).padding(.vertical, 12)
                            .contentShape(.rect)
                    }
                    .buttonStyle(.plain).disabled(busy)
                }
            }
        }
    }

    private func resolution() -> Resolution {
        .with {
            $0.answers = .with {
                $0.answers = questions.enumerated().map { i, q in
                    .with { $0.question = q.question; $0.selected = picked[i]; $0.text = texts[i] }
                }
            }
        }
    }
}

private struct PlanForm: View {
    let plan: String
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var feedback = ""

    var body: some View {
        ScrollView {
            Markdown(text: plan, font: .subheadline).padding(12)
        }
        .frame(maxHeight: 360)
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
        FlowLayout(spacing: 8) {
            // The mode in the agent's own words (docs/ui-guidelines.md 11.2). On the
            // session page only the send key is filled (1.6).
            Button("批准，accept edits") { submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .acceptEdits } }) }
                .answerStyle(primary: false)
            Button("批准，逐个确认") { submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .default } }) }
                .answerStyle(primary: false)
        }
        .disabled(busy)
        HStack(spacing: 8) {
            TextField("打回的意见", text: $feedback, axis: .vertical)
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            Button("打回计划") { submit(.with { $0.plan = .with { $0.approve = false; $0.feedback = feedback } }) }
                .answerStyle(primary: false)
                .disabled(busy || feedback.trimmingCharacters(in: .whitespaces).isEmpty)
        }
    }
}

private struct PermissionForm: View {
    let request: Bonfire_V1_PermissionRequest
    var via: Bonfire_V1_InteractionVia = .unspecified
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var reason = ""
    /// A way to allow what cannot be undone, waiting for a yes (6.1, 6.4).
    @State private var confirming: Bonfire_V1_PermissionScope?

    var body: some View {
        let p = request
        let destructive = isDestructive(p)
        // What cannot be undone is allowed once at most (ui-guidelines 6.4):
        // a session rule would let the next one through without a card.
        let grants = destructive ? [] : permissionGrants(p)
        // 「允许」 is this once, when the agent offers it: one offering only
        // wider grants gets those (the daemon refuses once there, protocol 7.2).
        let once = offersOnce(p, via: via)
        VStack(alignment: .leading, spacing: 6) {
            Text(p.toolName).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
            Text(p.summary.isEmpty ? p.input : p.summary).font(.mono).lineLimit(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            if !p.reason.isEmpty {
                Text(p.reason).font(.footnote).foregroundStyle(.secondary)
            }
            if !p.input.isEmpty && !p.summary.isEmpty && p.input != p.summary {
                ScrollView { Text(p.input).font(.mono).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading) }
                    .frame(maxHeight: 160)
            }
        }
        // Each way to allow on its own row, with what it lets through.
        if destructive {
            NoticeLine(kind: .warning, text: destructiveLine(p) + (once ? "。允许前会再问一次" : "。这里只能拒绝")).font(.footnote)
        }
        OptionBox(options: (once ? [.init(label: "允许")] : []) + grants.map { .init(label: grantLabel($0.scope), detail: $0.note) }, enabled: !busy) { i in
            let scope: Bonfire_V1_PermissionScope = once ? (i == 0 ? .once : grants[i - 1].scope) : grants[i].scope
            // Cannot be undone: not one tap; a yes first.
            if destructive { confirming = scope } else { submit(.with { $0.permission = .with { $0.allow = true; $0.scope = scope } }) }
        }
        .confirmationDialog("允许这一步？", isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                            titleVisibility: .visible, presenting: confirming) { scope in
            Button(scope == .once ? "允许这一次" : grantLabel(scope), role: .destructive) {
                submit(.with { $0.permission = .with { $0.allow = true; $0.scope = scope } })
            }
            Button("取消", role: .cancel) {}
        } message: { _ in
            Text(destructiveConfirm(p))
        }
        // One field for the reason; the button says whether it goes along.
        HStack(spacing: 8) {
            TextField("拒绝的理由（可选）", text: $reason, axis: .vertical)
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            let why = reason.trimmingCharacters(in: .whitespacesAndNewlines)
            Button(why.isEmpty ? "拒绝这个操作" : "拒绝并说明") { submit(.with { $0.permission = .with { $0.allow = false; $0.message = why } }) }
                .answerStyle(primary: false)
                .contentTransition(.interpolate)
        }
        .disabled(busy)
        .animation(.snappy, value: reason.isEmpty)
    }
}

private struct DialogForm: View {
    let dialog: Bonfire_V1_Dialog
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var typed = ""

    var body: some View {
        let d = dialog
        let choices = d.options.filter { $0.kind != "type_something" }
        if !d.header.isEmpty { Text(d.header).font(.footnote.weight(.semibold)).foregroundStyle(.secondary) }
        if !d.question.isEmpty { Text(d.question) }
        if !d.detail.isEmpty {
            ScrollView { Text(d.detail).font(.mono).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading).padding(10) }
                .frame(maxHeight: 200)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
        }
        OptionBox(options: choices.map { .init(label: $0.label, detail: $0.detail) }, enabled: !busy) { i in
            submit(.with { $0.dialog = .with { $0.optionKey = choices[i].key; $0.rev = d.rev } })
        }
        if let typeIn = d.options.first(where: { $0.kind == "type_something" }) {
            HStack(spacing: 8) {
                Group {
                    // A password prompt: never shown, never kept.
                    if d.secret { SecureField(typeIn.label, text: $typed) } else { TextField(typeIn.label, text: $typed) }
                }
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
                // A round arrow as the box's own, not filled: on this page only the
                // box's key is (docs/ui-guidelines.md 1.1, 1.6).
                Button("发送回答", systemImage: "arrow.up") {
                    submit(.with { $0.dialog = .with { $0.optionKey = typeIn.key; $0.text = typed; $0.rev = d.rev } })
                }
                .labelStyle(.iconOnly)
                .font(.body.weight(.bold))
                .frame(width: 32, height: 32)
                .buttonStyle(.glass)
                .buttonBorderShape(.circle)
                .disabled(busy || typed.isEmpty)
            }
        }
    }
}
