import CoreImage.CIFilterBuiltins
import SwiftUI

// The first run (docs/layout.md §12.3): no hub yet, a hub and no machine;
// and adding machines and devices from the app with a code the hub makes
// (docs/protocol.md §9.7). A machine's checklist is §5.8's.

/// Where the project lives; the deploy guide is its docs/deploy.md.
enum ProjectLinks {
    static let repo = URL(string: "https://github.com/YukiagoTpf/bonfire")!
    static let deploy = repo.appending(path: "blob/main/docs/deploy.md")
}

// MARK: - No hub yet

/// The first screen with no hub paired: what Bonfire is, and the two ways
/// to pair, with the way to a hub for those without one.
struct WelcomeView: View {
    let hubs: Hubs
    /// A link that came in from outside (a scanned code opened the app).
    var incoming: KindleLink?
    var incomingUnmatchedApprove = false
    let onDone: () -> Void
    var onApproveConsumed: () -> Void = {}

    @State private var link: KindleLink?
    @State private var scanning = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 24) {
                Spacer(minLength: 24)
                VStack(spacing: 12) {
                    Image(systemName: "flame.fill")
                        .resizable()
                        .scaledToFit()
                        .frame(width: 56, height: 56)
                        .foregroundStyle(Color.ember.gradient)
                        .accessibilityHidden(true)
                    Text("Bonfire").font(.largeTitle.bold())
                    Text("在手机上看各台电脑上的 coding agent 在做什么，替它们拿主意。")
                        .font(.body).foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: 360)
                }
                Spacer(minLength: 24)
                VStack(spacing: 12) {
                    Button { scan() } label: {
                        Label("扫码配对", systemImage: "qrcode.viewfinder").frame(maxWidth: .infinity)
                    }
                    .answerStyle(primary: true)
                    Button { paste() } label: {
                        Label("粘贴配对链接", systemImage: BonfireIcon.pastePairing.systemName).frame(maxWidth: .infinity)
                    }
                    .answerStyle(primary: false)
                    if let error {
                        NoticeLine(kind: .error, text: error).font(.subheadline)
                    }
                    Link(destination: ProjectLinks.deploy) {
                        Text("还没有 Firelink？").font(.subheadline).frame(minHeight: 44)
                    }
                    .accessibilityHint("打开部署说明")
                }
                .controlSize(.large)
                .frame(maxWidth: 360)
            }
            .padding(.horizontal, 24)
            .padding(.bottom, 16)
            .frame(maxWidth: .infinity)
            .motion(Motion.snappy, value: error)
            .navigationDestination(item: $link) { k in
                PairView(hubs: hubs, incoming: k, onDone: onDone)
            }
            .fullScreenCover(isPresented: $scanning) {
                NavigationStack {
                    Scanner { code in
                        scanning = false
                        take(code)
                    }
                    .ignoresSafeArea()
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) { Button("取消", role: .cancel) { scanning = false } }
                    }
                }
            }
        }
        .onAppear {
            if let incoming { link = incoming }
            if incomingUnmatchedApprove {
                error = PairRequestMatcher.noMatchingSpaceMessage
                onApproveConsumed()
            }
        }
        .onChange(of: incoming) { _, k in if let k { link = k } }
        .onChange(of: incomingUnmatchedApprove) { _, hit in
            if hit {
                error = PairRequestMatcher.noMatchingSpaceMessage
                onApproveConsumed()
            }
        }
    }

    private func scan() {
        error = nil
        if Scanner.available { scanning = true } else { error = "这台设备用不了相机扫码，粘贴链接试试" }
    }

    /// The system asks before the app reads what was copied.
    private func paste() {
        take(UIPasteboard.general.string ?? "")
    }

    private func take(_ s: String) {
        let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if let k = Pairing.parse(trimmed) {
            error = nil
            link = k
        } else if Pairing.parseApprove(trimmed) != nil {
            error = PairRequestMatcher.noMatchingSpaceMessage
        } else {
            error = trimmed.isEmpty ? "剪贴板里没有链接，先复制 Firelink 给的配对链接" : "这不是 Bonfire 的配对链接，应该是 bonfire://kindle?hub=…&code=…"
        }
    }
}

// MARK: - Adding a machine

/// What the first machine's page ends with: tell a keeper, start a session
/// there, or come back to it later.
enum FirstStep {
    case keeper
    case session(NewSessionSeed)
    case later
}

/// A machine joins: pick its system and name it, run the one line shown on
/// it, and the page waits for it to come up; then what its doctor found,
/// and the ways on (docs/protocol.md §9.7).
struct AddMachineView: View {
    let hubs: Hubs
    let hubId: String
    /// The first machine of all: the app's first screen, not a page.
    var first = false
    /// The first run's way on; else the app's actions.
    var onFinish: ((FirstStep) -> Void)?

    private enum System: String, CaseIterable { case unix = "macOS · Linux", windows = "Windows" }

    @Environment(\.appActions) private var actions
    @State private var system = System.unix
    @State private var name = ""
    @State private var invite: Bonfire_V1_Invite?
    @State private var known: Set<String> = []
    @State private var joined: String?
    @State private var busy = false
    @State private var error: String?
    @State private var copied = 0

    var body: some View {
        Group {
            if let hub = hubs.hub(hubId) {
                if let joined, let m = hub.fleet.machines[joined] {
                    joinedPage(hub, m)
                } else {
                    form(hub)
                }
            } else {
                ContentUnavailableView("这个 Firelink 已经移除了", systemImage: "circle.dashed")
            }
        }
        .navigationTitle(joined != nil ? "" : first ? "添加第一台电脑" : "添加电脑")
        .navigationBarTitleDisplayMode(first ? .large : .inline)
        .toolbar {
            if first, joined == nil, let onFinish {
                ToolbarItem(placement: .cancellationAction) { Button("以后再说") { onFinish(.later) } }
            }
        }
        .motion(Motion.sheet, value: joined)
        .motion(Motion.snappy, value: invite?.code)
        .sensoryFeedback(.success, trigger: joined)
        .sensoryFeedback(.success, trigger: copied)
        // A machine not there when the code was made is the one it brought.
        .onChange(of: hubs.hub(hubId).map { Set($0.fleet.machines.keys) } ?? []) { _, ids in
            guard invite != nil, joined == nil else { return }
            joined = ids.subtracting(known).sorted().first
        }
    }

    private func form(_ hub: Hub) -> some View {
        Form {
            if first {
                Section {
                    Text("在电脑上运行一行命令，它就装好 bonfire、连上 \(hub.name)。")
                        .font(.subheadline).foregroundStyle(.secondary)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4))
                }
            }
            Section {
                Picker("系统", selection: $system) {
                    ForEach(System.allCases, id: \.self) { Text($0.rawValue) }
                }
                .pickerStyle(.segmented)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            }
            Section {
                TextField("名字，比如 home-mac", text: $name)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(invite != nil)
                    .onSubmit { make() }
            } header: {
                Text("电脑的名字")
            }
            if let invite {
                command(invite)
                Section {
                    NoticeLine(kind: .progress, text: "等电脑连上…").font(.subheadline)
                }
            } else {
                Section {
                    Button { make() } label: {
                        HStack {
                            Text("生成命令")
                            Spacer()
                            if busy { ProgressView() }
                        }
                    }
                    .disabled(busy || cleanName.isEmpty)
                }
            }
            if let error {
                Section { NoticeLine(kind: .error, text: error).font(.subheadline) }
            }
        }
    }

    private var cleanName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The line to run, to copy or share; how long the code lasts.
    private func command(_ inv: Bonfire_V1_Invite) -> some View {
        let line = system == .windows ? inv.installPs1 : inv.installSh
        return Section {
            Text(line)
                .font(.mono)
                .textSelection(.enabled)
                .lineLimit(6)
                .padding(.vertical, 4)
                .listRowSeparator(.hidden)
            HStack(spacing: 12) {
                Button {
                    UIPasteboard.general.string = line
                    copied += 1
                } label: {
                    Label(copied > 0 ? "已复制" : "复制命令", systemImage: copied > 0 ? "checkmark" : "doc.on.doc")
                        .frame(maxWidth: .infinity)
                }
                .answerStyle(primary: true)
                ShareLink(item: line) {
                    Label("分享命令", systemImage: "square.and.arrow.up").frame(maxWidth: .infinity)
                }
                .answerStyle(primary: false)
            }
            .buttonStyle(.borderless)
            .padding(.bottom, 4)
            .listRowSeparator(.hidden)
        } header: {
            Text(system == .windows ? "在电脑的 PowerShell 里运行" : "在电脑的终端里运行")
        } footer: {
            Countdown(until: inv.expiresAtMs) {
                Button("重新生成命令") { renew() }.font(.footnote)
            }
        }
    }

    private func make() {
        guard !cleanName.isEmpty, !busy else { return }
        busy = true
        error = nil
        Task {
            let r = await hubs.createInvite(hubId, kind: .machine, name: cleanName)
            busy = false
            switch r {
            case .success(let inv):
                known = Set(hubs.hub(hubId).map { Array($0.fleet.machines.keys) } ?? [])
                invite = inv
            case .failure(let f):
                error = "没生成命令：" + f.text
            }
        }
    }

    private func renew() {
        invite = nil
        make()
    }

    // MARK: Joined

    private func joinedPage(_ hub: Hub, _ m: Bonfire_V1_Machine) -> some View {
        List {
            Section {
                VStack(spacing: 8) {
                    Image(systemName: BonfireIcon.completeFilled.systemName)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 48, height: 48)
                        .foregroundStyle(StateTone.unread.dot)
                        .accessibilityHidden(true)
                    Text("\(m.name) 连上了").font(.title2.bold())
                    Text([osName(m.os), m.daemonBuild > 0 ? "build \(m.daemonBuild)" : m.daemonVersion]
                        .filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.subheadline).foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
            }
            if let setup = hub.fleet.setup(of: m.machineID) {
                SetupChecklist(setup: setup)
            } else {
                Section {
                    NoticeLine(kind: .progress, text: "正在看这台电脑上装了什么…").font(.subheadline)
                }
            }
            Section {
                VStack(spacing: 12) {
                    if hub.canSteer {
                        Button { finish(.keeper) } label: {
                            Text("跟 Keeper 说第一件事").frame(maxWidth: .infinity)
                        }
                        .answerStyle(primary: true)
                    }
                    Button {
                        // R2: start in the joined machine's runtime; with no
                        // usable runtime pass an empty env so NewSessionSheet
                        // selects the disabled R3 row and explains enablement.
                        let runtimeEnv = MachineGroups.startableRuntime(in: hub.fleet, machineId: m.machineID)?.envID ?? ""
                        finish(.session(NewSessionSeed(hubId: hub.id, machineId: m.machineID, envId: runtimeEnv)))
                    } label: {
                        Text("自己开一个会话").frame(maxWidth: .infinity)
                    }
                    .answerStyle(primary: !hub.canSteer)
                }
                .controlSize(.large)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            }
        }
        .listStyle(.insetGrouped)
    }

    private func finish(_ step: FirstStep) {
        if let onFinish { return onFinish(step) }
        switch step {
        case .keeper: actions.askKeeper(KeeperAsk())
        case .session(let seed): actions.newSession?(seed)
        case .later: break
        }
    }
}

/// A machine's checklist on a page of its own (Machines → a machine).
struct SetupPage: View {
    let hubs: Hubs
    let hubId: String
    let machineId: String

    var body: some View {
        Group {
            if let hub = hubs.hub(hubId), let setup = hub.fleet.setup(of: machineId) {
                List {
                    SetupChecklist(setup: setup)
                }
                .listStyle(.insetGrouped)
                .navigationTitle(hub.fleet.machines[machineId]?.name ?? "就绪情况")
            } else {
                ContentUnavailableView("这台电脑没报就绪情况", systemImage: "checklist",
                                       description: Text("bonfire 更新以后才会报"))
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await hubs.refresh() }
    }
}

/// herdr ✓, Claude ✓, Codex –, a fix under each ✗ (docs/protocol.md §5.8).
struct SetupChecklist: View {
    let setup: Bonfire_V1_SetupCheck

    var body: some View {
        Section {
            ForEach(setup.items) { item in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    mark(item.state)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(item.name)
                            Spacer(minLength: 8)
                            Text(item.detail).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                        }
                        if let fix = item.fix {
                            Text(fix).font(isCommand(fix) ? .mono : .footnote).foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                    }
                }
                .padding(.vertical, 2)
                .accessibilityElement(children: .combine)
                .accessibilityLabel(spoken(item))
            }
        } header: {
            Text("就绪情况")
        } footer: {
            if setup.checkedAtMs > 0 { Text("\(ago(setup.checkedAtMs))查的") }
        }
    }

    @ViewBuilder private func mark(_ s: SetupItem.State) -> some View {
        switch s {
        case .ok: Image(systemName: BonfireIcon.ready.systemName).foregroundStyle(StateTone.unread.dot)
        case .missing: Image(systemName: BonfireIcon.missing.systemName).foregroundStyle(.secondary)
        case .failed: Image(systemName: BonfireIcon.notReady.systemName).foregroundStyle(Color.danger)
        }
    }

    private func isCommand(_ s: String) -> Bool { s.hasPrefix("herdr ") || s.hasPrefix("bonfire ") }

    private func spoken(_ item: SetupItem) -> String {
        let state = switch item.state {
        case .ok: "就绪"
        case .missing: "没装"
        case .failed: "没就绪"
        }
        return [item.name, state, item.detail, item.fix.map { "修法：\($0)" } ?? ""].filter { !$0.isEmpty }.joined(separator: "，")
    }
}

// MARK: - Adding a device

/// A phone, tablet or command line joins: a QR code for its app to scan,
/// owner or limited (docs/architecture.md §13.2).
struct AddDeviceView: View {
    let hubs: Hubs
    let hubId: String

    @State private var name = ""
    @State private var limited = false
    @State private var copiedCLI = 0
    @State private var invite: Bonfire_V1_Invite?
    @State private var busy = false
    @State private var error: String?
    @State private var copied = 0

    var body: some View {
        Form {
            Section {
                TextField("名字，比如 ipad", text: $name)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(invite != nil)
                Toggle("受限设备", isOn: $limited).disabled(invite != nil)
            } header: {
                Text("设备的名字")
            } footer: {
                Text(limited ? "能看、回答、发消息；不能新建、结束会话，不能接管终端、转发端口" : "和这台设备一样，什么都能做")
            }
            if let invite {
                Section {
                    VStack(spacing: 12) {
                        QRCode(text: invite.link)
                            .frame(width: 220, height: 220)
                            .accessibilityLabel("配对二维码")
                        Text("在另一台设备上打开 Bonfire，点「扫码配对」").font(.subheadline).foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 8)
                    Button {
                        UIPasteboard.general.string = invite.link
                        copied += 1
                    } label: {
                        Label(copied > 0 ? "已复制" : "复制配对链接", systemImage: copied > 0 ? "checkmark" : "doc.on.doc")
                    }
                    if !invite.cli.isEmpty {
                        Button {
                            UIPasteboard.general.string = invite.cli
                            copiedCLI += 1
                        } label: {
                            Label(copiedCLI > 0 ? "已复制" : "复制命令行客户端的命令", systemImage: copiedCLI > 0 ? "checkmark" : "terminal")
                        }
                        .sensoryFeedback(.success, trigger: copiedCLI)
                    }
                } footer: {
                    Countdown(until: invite.expiresAtMs) {
                        Button("重新生成二维码") { renew() }.font(.footnote)
                    }
                }
            } else {
                Section {
                    Button { make() } label: {
                        HStack {
                            Text("生成二维码")
                            Spacer()
                            if busy { ProgressView() }
                        }
                    }
                    .disabled(busy || cleanName.isEmpty)
                }
            }
            if let error {
                Section { NoticeLine(kind: .error, text: error).font(.subheadline) }
            }
        }
        .navigationTitle("添加设备")
        .navigationBarTitleDisplayMode(.inline)
        .motion(Motion.snappy, value: invite?.code)
        .sensoryFeedback(.success, trigger: copied)
    }

    private var cleanName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func make() {
        guard !cleanName.isEmpty, !busy else { return }
        busy = true
        error = nil
        Task {
            let r = await hubs.createInvite(hubId, kind: .device, name: cleanName, limited: limited)
            busy = false
            switch r {
            case .success(let inv): invite = inv
            case .failure(let f): error = "没生成二维码：" + f.text
            }
        }
    }

    private func renew() {
        invite = nil
        make()
    }
}

/// "9:41 后失效", then "已失效" and the way to a new one.
private struct Countdown<Renew: View>: View {
    let until: Int64
    @ViewBuilder let renew: () -> Renew

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            let left = Int((Double(until) / 1000 - ctx.date.timeIntervalSince1970).rounded(.down))
            if left > 0 {
                Text("\(left / 60):\(String(format: "%02d", left % 60)) 后失效，只能用一次")
                    .monospacedDigit()
            } else {
                HStack(spacing: 8) {
                    Text("已失效")
                    renew()
                }
            }
        }
    }
}

/// A QR code drawn sharp at any size.
struct QRCode: View {
    let text: String

    var body: some View {
        if let image = Self.make(text) {
            Image(uiImage: image)
                .interpolation(.none)
                .resizable()
                .scaledToFit()
                .padding(12)
                .background(.white, in: .rect(cornerRadius: 12))
        }
    }

    static func make(_ text: String) -> UIImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(text.utf8)
        f.correctionLevel = "M"
        guard let out = f.outputImage, let cg = CIContext().createCGImage(out, from: out.extent) else { return nil }
        return UIImage(cgImage: cg)
    }
}
