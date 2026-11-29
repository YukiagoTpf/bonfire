import PhotosUI
import SwiftUI

/// Picks a session's emoji (docs/layout.md §5): the agents' pick, a common
/// one, or any other. Shown on the session at once, taken back if the hub
/// says no; the same on every device.
struct EmojiSheet: View {
    let hub: Hub
    let key: String

    @Environment(\.dismiss) private var dismiss
    @State private var typed = ""
    /// The emoji on its way to the hub; "" for the agents' pick.
    @State private var sending: String?
    /// Why the hub did not take it.
    @State private var error: String?
    /// What was typed is not one emoji: said under the field.
    @State private var notOne: String?
    @State private var done = 0

    var body: some View {
        NavigationStack {
            Form {
                if let s = hub.fleet.sessions[key] {
                    Section {
                        header(s)
                        // At the top: the half-high sheet shows it.
                        if let error {
                            NoticeLine(kind: .error, text: error).font(.footnote)
                                .transition(.opacity)
                        }
                    }
                    .listRowBackground(Color.clear)
                    Section { agents(s) }
                    Section("常用") { grid(s) }
                    Section {
                        // Return uses it; beside the field an icon, not words (docs/ui-guidelines.md 1.1).
                        HStack {
                            TextField("其它 emoji", text: $typed)
                                .submitLabel(.done)
                                .onSubmit(useTyped)
                            Button("用这个 emoji", systemImage: "checkmark", action: useTyped)
                                .labelStyle(.iconOnly)
                                .frame(width: 44, height: 44).contentShape(.rect)
                                .buttonStyle(.borderless)
                                .disabled(typed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || sending != nil)
                        }
                    } footer: {
                        if let notOne {
                            Text(notOne).foregroundStyle(Color.danger)
                        } else {
                            Text("自己选的，agent 不再改；选「让 agent 挑」还给它。几台设备看到的一样。")
                        }
                    }
                } else {
                    ContentUnavailableView("会话不在了", systemImage: "circle.dashed")
                }
            }
            .navigationTitle("换头像")
            .navigationBarTitleDisplayMode(.inline)
            .animation(.snappy, value: error)
            .animation(.snappy, value: notOne)
            .onChange(of: typed) { notOne = nil }
            .sensoryFeedback(.selection, trigger: done)
        }
        .presentationDetents([.medium, .large])
    }

    /// The face as it is now, and whose it is.
    private func header(_ s: SessionSummary) -> some View {
        HStack(spacing: 14) {
            SessionFace(hubId: hub.id, session: s, project: projectName(s), size: 52)
            VStack(alignment: .leading, spacing: 2) {
                Text(s.displayTitle).font(.headline).lineLimit(2)
                Text(projectTitle(projectName(s))).font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
        }
    }

    /// Back to the agents' pick, or theirs from the start.
    private func agents(_ s: SessionSummary) -> some View {
        Button { choose("") } label: {
            HStack(spacing: 12) {
                Group {
                    if s.agentEmoji.isEmpty {
                        Image(systemName: "sparkles").font(.title3).foregroundStyle(.secondary)
                    } else {
                        Text(s.agentEmoji).font(.system(size: 26))
                    }
                }
                .frame(width: 40, height: 40)
                .background(Color(uiColor: .tertiarySystemFill), in: .rect(cornerRadius: 10))
                VStack(alignment: .leading, spacing: 2) {
                    Text("让 agent 挑").foregroundStyle(.primary)
                    Text(s.agentEmoji.isEmpty ? "还没挑，有了标题就挑" : "它挑的是 \(s.agentEmoji)")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Spacer()
                if sending == "" {
                    ProgressView()
                } else if !s.emojiByUser {
                    Image(systemName: "checkmark").fontWeight(.semibold).foregroundStyle(.tint)
                }
            }
        }
        .disabled(sending != nil)
    }

    private func grid(_ s: SessionSummary) -> some View {
        // One picked from the keyboard shows first.
        let options = (s.emojiByUser && !commonEmoji.contains(s.emoji) ? [s.emoji] : []) + commonEmoji
        return LazyVGrid(columns: [GridItem(.adaptive(minimum: 44), spacing: 6)], spacing: 6) {
            ForEach(options, id: \.self) { e in
                let on = s.emojiByUser && s.emoji == e
                Button { choose(e) } label: {
                    Text(e).font(.system(size: 28))
                        .frame(width: 44, height: 44)
                        .background(on ? Color.accentColor.opacity(0.18) : .clear, in: .rect(cornerRadius: 10))
                        .overlay {
                            if on { RoundedRectangle(cornerRadius: 10).strokeBorder(Color.accentColor, lineWidth: 2) }
                        }
                        .opacity(sending == e ? 0.4 : 1)
                }
                .buttonStyle(.plain)
                .disabled(sending != nil)
                .accessibilityLabel(e)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(.vertical, 4)
    }

    private func useTyped() {
        let e = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !e.isEmpty else { return }
        guard isOneEmoji(e) else {
            notOne = "只能填一个 emoji"
            return
        }
        notOne = nil
        choose(e)
    }

    /// Sends the choice; the sheet goes once the hub took it.
    private func choose(_ e: String) {
        guard sending == nil, let s = hub.fleet.sessions[key] else { return }
        if e.isEmpty ? !s.emojiByUser : (s.emojiByUser && s.emoji == e) {
            dismiss()
            return
        }
        sending = e
        error = nil
        Task {
            let why = await hub.setEmoji(key, e)
            sending = nil
            if let why {
                error = why
            } else {
                done += 1
                dismiss()
            }
        }
    }
}

/// The faces (docs/layout.md §5): which is the large one on this device,
/// and each hub's persona pictures, one per family of models. Owner
/// devices import, change and delete them; they stay on the user's hub.
struct AvatarSettings: View {
    let hubs: Hubs

    @Environment(Personas.self) private var personas: Personas?
    @AppStorage(AvatarMode.key) private var mode = AvatarMode.task

    /// A family of a hub.
    private struct Target: Identifiable, Equatable {
        let hubId: String
        let family: String
        var id: String { hubId + "|" + family }
    }

    /// Families added here before they have a picture, by hub.
    @State private var added: [String: [String]] = [:]
    @State private var target: Target?
    @State private var picking = false
    @State private var picked: PhotosPickerItem?
    @State private var busy: Set<String> = []
    @State private var deleting: Target?
    @State private var adding = false
    /// The hub a family is being added to.
    @State private var addingTo = ""
    @State private var newFamily = ""
    /// What did not work, in the hub's section until tapped away or the
    /// next try (docs/ui-guidelines.md 5.10: no alert).
    @State private var error: (hubId: String, text: String)?

    var body: some View {
        let visibleHubs = hubs.scopedHubs
        List {
            ForEach(visibleHubs) { h in fireKeeperSection(h) }
            Section {
                Picker("头像风格", selection: $mode) {
                    Text("任务").tag(AvatarMode.task)
                    Text("人设").tag(AvatarMode.persona)
                }
                .pickerStyle(.segmented)
                samples
            } header: {
                Text("头像风格")
            } footer: {
                Text(mode == .task
                     ? "大的是任务 emoji，还没有时是项目首字；右下角是谁在干：人设图，没有时是 agent 的符号。只改这台设备。"
                     : "大的是模型家族的人设图，没有导入时是家族首字；右下角是任务 emoji。只改这台设备。")
            }
            ForEach(visibleHubs) { h in hubSection(h) }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("头像")
        .navigationBarTitleDisplayMode(.inline)
        .animation(.smooth, value: mode)
        .photosPicker(isPresented: $picking, selection: $picked, matching: .images)
        .onChange(of: picked) { _, item in
            guard let item, let t = target else { return }
            picked = nil
            upload(item, t)
        }
        .confirmationDialog("删除 \(PersonaFamilies.name(deleting?.family ?? "")) 的人设图？",
                            isPresented: Binding { deleting != nil } set: { if !$0 { deleting = nil } },
                            titleVisibility: .visible, presenting: deleting) { t in
            Button("删除", role: .destructive) { delete(t) }
        } message: { _ in
            Text("连这个 Firelink 的设备都不再显示它")
        }
        .alert("添加家族", isPresented: $adding) {
            TextField("比如 mistral", text: $newFamily)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("添加", action: addFamily)
            Button("取消", role: .cancel) { newFamily = "" }
        } message: {
            Text("家族名：小写字母或数字开头，可以有 . _ -，最长 32 个字符，比如 mistral、llama、minimax、doubao。填 other 是给认不出的模型用的图。")
        }
    }

    /// Three sessions as the lists show them in the chosen mode.
    private var samples: some View {
        let examples: [(project: String, emoji: String, agent: String, model: String)] = [
            ("bonfire", "🧩", "claude", "claude-opus"),
            ("web", "🚨", "codex", "gpt-5"),
            ("notes", "☕", "pi", "deepseek-chat"),
        ]
        return HStack(spacing: 24) {
            ForEach(examples.indices, id: \.self) { i in
                let e = examples[i]
                let family = PersonaFamilies.family(model: e.model, agent: e.agent)
                let image = personas?.persona(family, hubId: hubs.hubs.first?.id ?? "")
                    .flatMap { personas?.image($0.persona, of: $0.hub) }
                SessionAvatar(project: e.project, emoji: e.emoji, agent: e.agent, model: e.model,
                              persona: image.map { Image(uiImage: $0) }, mode: mode, size: 44)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 6)
    }

    // MARK: - Fire Keeper avatar (docs/layout.md 12.3)

    @ViewBuilder private func fireKeeperSection(_ h: Hub) -> some View {
        let family = PersonaFamilies.fireKeeper
        let p = h.personas[family]
        let t = Target(hubId: h.id, family: family)
        let editable = h.canEditPersonas && h.hasAvatars
        let isBusy = busy.contains(t.id)
        Section {
            if let e = error, e.hubId == h.id, e.text.contains(HNames.fireKeeper) {
                NoticeLine(kind: .error, text: e.text)
                    .contentShape(.rect)
                    .onTapGesture { error = nil }
                    .accessibilityAction(named: "关掉提示") { error = nil }
            }
            HStack(spacing: 12) {
                FireKeeperAvatar(size: 48, hubId: h.id)
                VStack(alignment: .leading, spacing: 2) {
                    Text(HNames.fireKeeper)
                    Text(p.map(detail) ?? "默认应用图标")
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 8)
                if isBusy {
                    ProgressView()
                }
            }
            if editable {
                Button("更换头像", systemImage: "photo") { pick(t) }
                    .disabled(isBusy)
                if p != nil {
                    Button("恢复默认", systemImage: "arrow.uturn.backward") { delete(t) }
                        .disabled(isBusy)
                }
            }
        } header: {
            Text(hubs.hubs.count > 1 ? "\(HNames.fireKeeper) 头像 · \(h.name)" : "\(HNames.fireKeeper) 头像")
        } footer: {
            Text(fireKeeperFooter(h, editable: editable))
        }
    }

    private func fireKeeperFooter(_ h: Hub, editable: Bool) -> String {
        let kept = "默认使用应用图标，修改后存在你的 Firelink 上并同步到各设备。"
        if editable { return kept }
        if h.canEditPersonas && !h.status.isOnline && !h.demo { return "Firelink 连不上，连上了才能改。" + kept }
        if h.status.isOnline && !h.hasAvatars { return "这个 Firelink 的版本太旧，升级以后才能换头像。" }
        return "只有 owner 设备能换头像。" + kept
    }

    // MARK: - Persona pictures

    @ViewBuilder private func hubSection(_ h: Hub) -> some View {
        let editable = h.canEditPersonas && h.hasAvatars
        Section {
            if let e = error, e.hubId == h.id, !e.text.contains(HNames.fireKeeper) {
                NoticeLine(kind: .error, text: e.text)
                    .contentShape(.rect)
                    .onTapGesture { error = nil }
                    .accessibilityAction(named: "关掉提示") { error = nil }
            }
            if h.status.isOnline && !h.hasAvatars {
                Text("这个 Firelink 的版本太旧，还不能存人设图，升级以后再来。")
                    .font(.subheadline).foregroundStyle(.secondary)
            } else {
                ForEach(families(h), id: \.self) { f in row(h, f, editable: editable) }
                if editable {
                    Button("添加别的家族", systemImage: "plus") {
                        addingTo = h.id
                        adding = true
                    }
                }
            }
        } header: {
            Text(hubs.hubs.count > 1 ? "人设图 · \(h.name)" : "人设图")
        } footer: {
            Text(footer(h, editable: editable))
        }
    }

    private func footer(_ h: Hub, editable: Bool) -> String {
        let kept = "图存在你自己的 Firelink 上，连它的设备看到的一样，不经过别的服务器。"
        if editable { return "每个模型家族一张图，会话按它用的模型认家族。" + kept }
        if h.canEditPersonas && !h.status.isOnline { return "Firelink 连不上，连上了才能改。" + kept }
        return "只有 owner 设备能导入、换和删除。" + kept
    }

    /// The common families, then the hub's others ("other" last), then
    /// those added here. Excludes `fire_keeper`, which has its own section above.
    static func modelFamilies(hubPersonaKeys: [String], added: [String]) -> [String] {
        let other = PersonaFamilies.other
        let theirs = hubPersonaKeys
            .filter { $0 != PersonaFamilies.fireKeeper }
            .sorted { a, b in (a == other) != (b == other) ? b == other : a < b }
        var out = PersonaFamilies.common
        for f in theirs + added where f != PersonaFamilies.fireKeeper && !out.contains(f) { out.append(f) }
        return out
    }

    private func families(_ h: Hub) -> [String] {
        Self.modelFamilies(hubPersonaKeys: Array(h.personas.keys), added: added[h.id] ?? [])
    }

    private func row(_ h: Hub, _ f: String, editable: Bool) -> some View {
        let p = h.personas[f]
        let t = Target(hubId: h.id, family: f)
        return HStack(spacing: 12) {
            Group {
                if let p, let img = personas?.image(p, of: h) {
                    PersonaCircle(image: Image(uiImage: img))
                } else if p != nil {
                    Circle().fill(Color(uiColor: .tertiarySystemFill)).overlay { ProgressView().controlSize(.small) }
                } else {
                    FamilyCircle(label: PersonaFamilies.name(f), size: 44).opacity(0.35)
                }
            }
            .frame(width: 44, height: 44)
            VStack(alignment: .leading, spacing: 2) {
                Text(PersonaFamilies.name(f))
                Text(p.map(detail) ?? "没有图")
                    .font(.caption).foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            if busy.contains(t.id) {
                ProgressView()
            } else if editable {
                // One icon at the end (docs/ui-guidelines.md): a tap on the
                // row picks the picture; the menu has the rest.
                let name = PersonaFamilies.name(f)
                if p != nil {
                    Menu {
                        Button("换一张", systemImage: "photo") { pick(t) }
                        Button("删除", systemImage: "trash", role: .destructive) { deleting = t }
                    } label: {
                        Label("\(name) 的人设图", systemImage: "ellipsis.circle")
                            .labelStyle(.iconOnly).font(.title3).foregroundStyle(.secondary)
                            .frame(width: 44, height: 44).contentShape(.rect)
                    }
                } else {
                    Button { pick(t) } label: {
                        Label("导入 \(name) 的人设图", systemImage: "plus.circle")
                            .labelStyle(.iconOnly).font(.title3)
                            .frame(width: 44, height: 44).contentShape(.rect)
                    }
                    .buttonStyle(.borderless)
                }
            }
        }
        .contentShape(.rect)
        .onTapGesture { if editable && !busy.contains(t.id) { pick(t) } }
        .accessibilityAction(named: p == nil ? "导入" : "换一张") { if editable { pick(t) } }
        .swipeActions {
            if editable && p != nil && !busy.contains(t.id) {
                Button("删除", systemImage: "trash", role: .destructive) { deleting = t }
            }
        }
    }

    /// "48 KB · 3 分钟前导入".
    private func detail(_ p: Persona) -> String {
        let when = ago(p.updatedAtMs)
        return ["\(max(1, p.size / 1024)) KB", when.isEmpty ? "" : when + "导入"].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func pick(_ t: Target) {
        target = t
        picking = true
    }

    private func upload(_ item: PhotosPickerItem, _ t: Target) {
        guard let personas, let h = hubs.hub(t.hubId) else { return }
        busy.insert(t.id)
        error = nil
        Task {
            defer { busy.remove(t.id) }
            do {
                guard let data = try await item.loadTransferable(type: Data.self) else {
                    throw HubError(code: "invalid", message: "读不了这张图，换一张试试")
                }
                try await personas.upload(data, family: t.family, to: h)
            } catch {
                let what = t.family == PersonaFamilies.fireKeeper ? "没换上 \(HNames.fireKeeper) 头像" : "没传上 \(PersonaFamilies.name(t.family)) 的人设图"
                self.error = (t.hubId, failure(what, error))
            }
        }
    }

    private func delete(_ t: Target) {
        guard let personas, let h = hubs.hub(t.hubId) else { return }
        busy.insert(t.id)
        error = nil
        Task {
            defer { busy.remove(t.id) }
            do {
                try await personas.delete(t.family, on: h)
                added[t.hubId]?.removeAll { $0 == t.family }
            } catch {
                let what = t.family == PersonaFamilies.fireKeeper ? "没恢复 \(HNames.fireKeeper) 默认头像" : "没删除 \(PersonaFamilies.name(t.family)) 的人设图"
                self.error = (t.hubId, failure(what, error))
            }
        }
    }

    private func addFamily() {
        let f = newFamily.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        newFamily = ""
        guard PersonaFamilies.isValidKey(f) else {
            error = (addingTo, "没添加「\(f)」：家族名要小写字母或数字开头，可以有 . _ -，最长 32 个字符")
            return
        }
        added[addingTo, default: []].append(f)
    }
}
