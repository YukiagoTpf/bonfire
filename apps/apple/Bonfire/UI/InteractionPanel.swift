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
            case .permission(let p): PermissionForm(request: p, busy: busy, submit: answer)
            case .dialog(let d): DialogForm(dialog: d, busy: busy, submit: answer)
            case nil: EmptyView()
            }
            Button("交给电脑处理") { answer(.with { $0.handBack = .init() }) }
                .font(.footnote).foregroundStyle(.secondary).buttonStyle(.plain).disabled(busy)
            if let error {
                Label(error, systemImage: "exclamationmark.circle.fill")
                    .font(.footnote).foregroundStyle(StateTone.needsYou.text)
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
/// while the answer keeps the original words.
private struct OptionBox<Footer: View>: View {
    struct Option { let label: String; var detail = "" }

    let options: [Option]
    var picked: Set<Int> = []
    let enabled: Bool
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
                                if isRecommended(o.label) {
                                    Tag("推荐", color: Color(uiColor: .systemBackground), fill: .ink)
                                }
                            }
                            if !o.detail.isEmpty {
                                Text(o.detail).font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 10)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(!enabled)
            }
            footer
        }
        .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 14))
        .animation(.snappy, value: picked)
    }
}

extension OptionBox where Footer == EmptyView {
    init(options: [Option], picked: Set<Int> = [], enabled: Bool, onPick: @escaping (Int) -> Void) {
        self.init(options: options, picked: picked, enabled: enabled, onPick: onPick) { EmptyView() }
    }
}

private struct QuestionsForm: View {
    let questions: [Bonfire_V1_Question]
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var picked: [[String]] = []
    @State private var texts: [String] = []
    @State private var writing: [Bool] = []

    /// One single-choice question: a tap answers it.
    private var oneTap: Bool { questions.count == 1 && !questions[0].multiSelect }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if picked.count == questions.count {
                ForEach(Array(questions.enumerated()), id: \.offset) { i, q in question(i, q) }
                let ready = questions.indices.allSatisfy { !picked[$0].isEmpty || !texts[$0].trimmingCharacters(in: .whitespaces).isEmpty }
                if !oneTap || !texts[0].isEmpty {
                    Button("提交回答") { submit(resolution()) }
                        .answerStyle(primary: true).disabled(!ready || busy)
                }
            }
        }
        .onAppear {
            picked = questions.map { _ in [] }
            texts = questions.map { _ in "" }
            writing = questions.map { _ in false }
        }
    }

    @ViewBuilder private func question(_ i: Int, _ q: Bonfire_V1_Question) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if !q.header.isEmpty { Text(q.header).font(.footnote.weight(.semibold)).foregroundStyle(.secondary) }
            Text(q.question).font(.body)
            let chosen = Set(q.options.indices.filter { picked[i].contains(q.options[$0].label) })
            OptionBox(options: q.options.map { .init(label: $0.label, detail: $0.description_p) }, picked: chosen, enabled: !busy) { k in
                let label = q.options[k].label
                if q.multiSelect {
                    if let at = picked[i].firstIndex(of: label) { picked[i].remove(at: at) } else { picked[i].append(label) }
                } else {
                    picked[i] = [label]
                    if oneTap && texts[i].isEmpty { submit(resolution()) }
                }
            } footer: {
                Divider().padding(.leading, 48)
                // "Something else": a row that turns into a field.
                if writing[i] {
                    TextField("自己写答案", text: $texts[i], axis: .vertical)
                        .font(.subheadline).padding(.horizontal, 12).padding(.vertical, 10)
                } else {
                    Button { withAnimation(.snappy) { writing[i] = true } } label: {
                        Text("其他回答…").font(.subheadline).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.leading, 48).padding(.vertical, 10)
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
            Button("批准，自动接受编辑") { submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .acceptEdits } }) }
                .answerStyle(primary: true)
            Button("批准，逐个确认") { submit(.with { $0.plan = .with { $0.approve = true; $0.mode = .default } }) }
                .answerStyle(primary: false)
        }
        .disabled(busy)
        HStack(spacing: 8) {
            TextField("打回的意见", text: $feedback, axis: .vertical)
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            Button("打回") { submit(.with { $0.plan = .with { $0.approve = false; $0.feedback = feedback } }) }
                .answerStyle(primary: false)
                .disabled(busy || feedback.trimmingCharacters(in: .whitespaces).isEmpty)
        }
    }
}

private struct PermissionForm: View {
    let request: Bonfire_V1_PermissionRequest
    let busy: Bool
    let submit: (Resolution) -> Void

    @State private var reason = ""

    var body: some View {
        let p = request
        VStack(alignment: .leading, spacing: 6) {
            Text(p.toolName).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
            Text(p.summary.isEmpty ? p.input : p.summary).font(.mono).lineLimit(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(10)
                .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            if !p.input.isEmpty && !p.summary.isEmpty && p.input != p.summary {
                ScrollView { Text(p.input).font(.mono).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading) }
                    .frame(maxHeight: 160)
            }
        }
        FlowLayout(spacing: 8) {
            Button("允许") { submit(.with { $0.permission = .with { $0.allow = true; $0.scope = .once } }) }
                .answerStyle(primary: true)
            if p.scopes.contains(.session) {
                Button("本会话都允许") { submit(.with { $0.permission = .with { $0.allow = true; $0.scope = .session } }) }
                    .answerStyle(primary: false)
            }
            Button("拒绝") { submit(.with { $0.permission = .with { $0.allow = false; $0.message = reason } }) }
                .answerStyle(primary: false)
        }
        .disabled(busy)
        TextField("拒绝的理由（可选）", text: $reason, axis: .vertical)
            .padding(.horizontal, 12).padding(.vertical, 9)
            .background(Color(uiColor: .systemBackground), in: .rect(cornerRadius: 12))
            .disabled(busy)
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
        OptionBox(options: choices.map { .init(label: $0.label) }, enabled: !busy) { i in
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
                Button("发送") { submit(.with { $0.dialog = .with { $0.optionKey = typeIn.key; $0.text = typed; $0.rev = d.rev } }) }
                    .answerStyle(primary: true)
                    .disabled(busy || typed.isEmpty)
            }
        }
    }
}
