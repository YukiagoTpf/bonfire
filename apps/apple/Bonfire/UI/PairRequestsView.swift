import SwiftUI

// MARK: - Home card & compact Fire Keeper notice (docs/protocol.md §9.8)

/// Compact top notice on crowded pages (e.g. Fire Keeper chat) that opens the
/// full sign-in approval sheet on tap (ui-guidelines 5.10).
struct PairRequestNoticeButton: View {
    let hub: Hub
    let onOpen: (Bonfire_V1_PairRequest) -> Void

    var body: some View {
        let items = hub.visiblePairRequests
        if let text = PairRequestStore.noticeText(items), let first = items.first {
            Button { onOpen(first) } label: {
                NoticeLine(kind: .warning, text: text, goes: true)
            }
            .buttonStyle(.plain)
        }
    }
}

/// Inline pending sign-in request card for a space's home (docs/protocol.md §9.8;
/// ui-guidelines 1.6, 1.8, 3.3, 3.5, 5.7, 5.10, 5.11).
struct PairRequestCard: View {
    let hub: Hub
    let request: Bonfire_V1_PairRequest
    var showSpaceName = false
    let onDetails: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var limited = false
    @State private var busyAction: Bool?
    @State private var error: String?
    @State private var answered = 0

    private var busy: Bool { busyAction != nil }
    private var deviceName: String { PairRequestDisplay.deviceName(request) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            headerRow
            Text(PairRequestDisplay.originLine(request))
                .font(.subheadline)
                .foregroundStyle(.secondary)
            if PairRequestDisplay.requiresInPersonWarning(request) {
                NoticeLine(kind: .warning, text: PairRequestDisplay.networkWarning)
                    .font(.footnote)
            }
            matchCodeRow
            Toggle("受限设备", isOn: $limited)
                .font(.subheadline)
                .disabled(busy)
            if let error {
                NoticeLine(kind: .error, text: error)
                    .font(.footnote)
                    .contentShape(.rect)
                    .onTapGesture { self.error = nil }
                    .accessibilityAction(named: "关掉提示") { self.error = nil }
            }
            actionButtons
        }
        .padding(.vertical, 4)
        .sensoryFeedback(.success, trigger: answered)
        .onChange(of: request.requestID) { _, _ in
            limited = false
            busyAction = nil
            error = nil
        }
    }

    private var headerRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "desktopcomputer")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(deviceName)
                    .font(.body.weight(.medium))
                    .foregroundStyle(Color.primary)
                    .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                let meta = [PairRequestDisplay.osLabel(request.os), showSpaceName ? hub.name : ""]
                    .filter { !$0.isEmpty }
                    .joined(separator: " · ")
                if !meta.isEmpty {
                    Text(meta)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: 4)
            Button("详情", action: onDetails)
                .font(.footnote)
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .frame(minWidth: 44, minHeight: 32, alignment: .trailing)
                .contentShape(.rect)
                .accessibilityLabel("查看 \(deviceName) 的登录请求详情")
        }
    }

    @ViewBuilder
    private var matchCodeRow: some View {
        let code = request.matchCode
        if !code.isEmpty {
            Group {
                if typeSize.isAccessibilitySize {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("核对电脑上的 4 位数字")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        codeText(code)
                    }
                } else {
                    HStack(alignment: .center, spacing: 12) {
                        Text("核对电脑上的 4 位数字")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Spacer(minLength: 4)
                        codeText(code)
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(Color(uiColor: .tertiarySystemGroupedBackground), in: .rect(cornerRadius: 10, style: .continuous))
            .accessibilityElement(children: .combine)
            .accessibilityLabel("核对电脑上的 4 位数字，\(PairRequestDisplay.spokenCode(code))")
        }
    }

    private func codeText(_ code: String) -> some View {
        Text(code)
            .font(.title3.monospaced().weight(.semibold))
            .monospacedDigit()
            .kerning(3)
            .foregroundStyle(Color.primary)
            .fixedSize()
    }

    @ViewBuilder
    private var actionButtons: some View {
        if typeSize.isAccessibilitySize {
            VStack(spacing: 8) {
                allowButton.frame(maxWidth: .infinity)
                denyButton.frame(maxWidth: .infinity)
            }
        } else {
            HStack(spacing: 10) {
                allowButton
                denyButton
            }
        }
    }

    private var allowButton: some View {
        Button { Task { await decide(approve: true) } } label: {
            BusyButtonLabel("允许", spinning: busyAction == true)
                .frame(maxWidth: typeSize.isAccessibilitySize ? .infinity : nil)
        }
        .answerStyle(primary: false)
        .disabled(busy)
        .accessibilityLabel("允许 \(deviceName) 登录")
    }

    private var denyButton: some View {
        Button { Task { await decide(approve: false) } } label: {
            BusyButtonLabel("拒绝", spinning: busyAction == false)
                .frame(maxWidth: typeSize.isAccessibilitySize ? .infinity : nil)
        }
        .buttonStyle(.bordered)
        .buttonBorderShape(.capsule)
        .tint(.secondary)
        .disabled(busy)
        .accessibilityLabel("拒绝 \(deviceName) 登录")
    }

    private func decide(approve: Bool) async {
        guard !busy else { return }
        busyAction = approve
        error = nil
        let result = await hub.answerPairRequest(id: request.requestID, approve: approve, limited: limited)
        busyAction = nil
        switch result {
        case .done:
            answered += 1
        case .gone(let msg), .maybeDone(let msg), .failed(let msg):
            error = msg
        }
    }
}

/// Preserves button width while spinning (ui-guidelines 1.8).
private struct BusyButtonLabel: View {
    let title: String
    let spinning: Bool

    init(_ title: String, spinning: Bool) {
        self.title = title
        self.spinning = spinning
    }

    var body: some View {
        ZStack {
            Text(title)
                .fixedSize()
                .opacity(spinning ? 0 : 1)
            if spinning {
                ProgressView()
                    .controlSize(.small)
                    .accessibilityHidden(true)
            }
        }
    }
}

// MARK: - Sign-in approval sheet (QR scan, openURL, push tap, or home details)

/// Modal sheet wrapping `PairApprovalBody` in its own `NavigationStack`.
struct PairApprovalSheet: View {
    let hubs: Hubs
    let target: PairApprovalTarget
    let onDone: () -> Void

    @State private var locked = false

    var body: some View {
        NavigationStack {
            PairApprovalBody(hubs: hubs, target: target, onBusyChange: { locked = $0 }, onDone: onDone)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("关闭", action: onDone)
                            .disabled(locked)
                    }
                }
        }
        .interactiveDismissDisabled(locked)
    }
}

/// Reusable approval body used by `PairApprovalSheet`, `ApproveScanSheet`, and
/// `PairView` (when a `bonfire://approve` QR code is scanned there) so no two
/// sheets ever stack (ui-guidelines 8.3).
struct PairApprovalBody: View {
    let hubs: Hubs
    let target: PairApprovalTarget
    var onBusyChange: (Bool) -> Void = { _ in }
    let onDone: () -> Void

    private enum Phase {
        case loading
        case ready(hubId: String, request: Bonfire_V1_PairRequest, fromScan: Bool)
        case failed(String, retryable: Bool)
    }

    @State private var phase: Phase = .loading
    @State private var loadNonce = 0
    @State private var limited = false
    @State private var busyAction: Bool?
    @State private var actionError: String?
    @State private var answered = 0

    private var busy: Bool { busyAction != nil }

    var body: some View {
        Group {
            switch phase {
            case .loading:
                loadingView
            case .failed(let message, let retryable):
                errorView(message: message, retryable: retryable)
            case .ready(let hubId, let request, let fromScan):
                if let hub = hubs.hub(hubId) {
                    approvalForm(hub: hub, request: request, fromScan: fromScan)
                } else {
                    errorView(message: PairRequestMatcher.noMatchingSpaceMessage, retryable: false)
                }
            }
        }
        .navigationTitle("批准登录")
        .navigationBarTitleDisplayMode(.inline)
        .sensoryFeedback(.success, trigger: answered)
        .task(id: "\(target.id)|\(loadNonce)") {
            await load()
        }
        .onChange(of: busy) { _, now in
            onBusyChange(now)
        }
    }

    private var loadingView: some View {
        VStack(spacing: 12) {
            ProgressView()
            Text("正在获取登录请求…")
                .font(.subheadline)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, minHeight: 220)
        .padding(24)
    }

    private func errorView(message: String, retryable: Bool) -> some View {
        Form {
            Section {
                NoticeLine(kind: .error, text: message)
            }
            Section {
                if retryable {
                    Button("再试一次") {
                        phase = .loading
                        loadNonce += 1
                    }
                }
                Button("完成", action: onDone)
            }
        }
    }

    private func approvalForm(hub: Hub, request: Bonfire_V1_PairRequest, fromScan: Bool) -> some View {
        let name = PairRequestDisplay.deviceName(request)
        let os = PairRequestDisplay.osLabel(request.os)
        return Form {
            Section {
                VStack(spacing: 12) {
                    Image(systemName: "desktopcomputer")
                        .font(.system(size: 36))
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text(name)
                        .font(.title3.weight(.semibold))
                        .multilineTextAlignment(.center)
                    if !request.matchCode.isEmpty {
                        Text(request.matchCode)
                            .font(.system(.largeTitle, design: .monospaced).weight(.semibold))
                            .monospacedDigit()
                            .kerning(6)
                            .padding(.horizontal, 20)
                            .padding(.vertical, 10)
                            .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 12, style: .continuous))
                            .overlay {
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(Color(uiColor: .separator), lineWidth: 0.5)
                            }
                            .accessibilityLabel(PairRequestDisplay.spokenCode(request.matchCode))
                        Text(PairRequestDisplay.codeCheckStress)
                            .font(.subheadline)
                            .foregroundStyle(fromScan || PairRequestDisplay.requiresInPersonWarning(request) ? Color.warning : .secondary)
                            .multilineTextAlignment(.center)
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
                .listRowBackground(Color.clear)
            }

            Section("请求信息") {
                LabeledContent("来源", value: PairRequestDisplay.originLine(request))
                if !os.isEmpty {
                    LabeledContent("系统", value: os)
                }
                if hubs.hubs.count > 1 || !hub.name.isEmpty {
                    LabeledContent("空间", value: hub.name)
                }
                if PairRequestDisplay.requiresInPersonWarning(request) {
                    NoticeLine(kind: .warning, text: PairRequestDisplay.networkWarning)
                        .font(.subheadline)
                }
            }

            Section {
                Toggle("受限设备", isOn: $limited)
                    .disabled(busy)
            } footer: {
                Text(limited ? PairRequestDisplay.limitedSummaryOn : PairRequestDisplay.limitedSummaryOff)
            }

            if let actionError {
                Section {
                    NoticeLine(kind: .error, text: actionError)
                }
            }

            Section {
                VStack(spacing: 10) {
                    Button {
                        Task { await decide(hub: hub, request: request, approve: true) }
                    } label: {
                        BusyButtonLabel("允许", spinning: busyAction == true)
                            .frame(maxWidth: .infinity)
                    }
                    .answerStyle(primary: true)
                    .controlSize(.large)
                    .disabled(busy)
                    .accessibilityLabel("允许 \(name) 登录")

                    Button {
                        Task { await decide(hub: hub, request: request, approve: false) }
                    } label: {
                        BusyButtonLabel("拒绝", spinning: busyAction == false)
                            .frame(maxWidth: .infinity)
                    }
                    .answerStyle(primary: false)
                    .controlSize(.large)
                    .disabled(busy)
                    .accessibilityLabel("拒绝 \(name) 登录")
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
            }
        }
    }

    private func load() async {
        actionError = nil
        switch target {
        case .approveLink(let link):
            switch hubs.matchSpace(for: link) {
            case .notFound:
                phase = .failed(PairRequestMatcher.noMatchingSpaceMessage, retryable: false)
                return
            case .notOwner:
                phase = .failed(PairRequestMatcher.notOwnerMessage, retryable: false)
                return
            case .matched(let hub):
                if AppLayout.current == .h {
                    hubs.selectSpace(hub.id)
                }
                let fetched = await hub.fetchPairRequest(id: link.requestID, expectedCode: link.code)
                switch fetched {
                case .loaded(let req):
                    phase = .ready(hubId: hub.id, request: req, fromScan: true)
                case .failed(let msg, let retryable):
                    phase = .failed(msg, retryable: retryable)
                }
            }

        case .hubRequest(let hubId, let requestId, let prefetched):
            guard let hub = hubs.hub(hubId) else {
                phase = .failed(PairRequestMatcher.noMatchingSpaceMessage, retryable: false)
                return
            }
            guard hub.account.role == "owner" else {
                phase = .failed(PairRequestMatcher.notOwnerMessage, retryable: false)
                return
            }
            if let existing = prefetched ?? hub.pairRequests.request(id: requestId) {
                phase = .ready(hubId: hub.id, request: existing, fromScan: false)
                return
            }
            let fetched = await hub.fetchPairRequest(id: requestId)
            switch fetched {
            case .loaded(let req):
                phase = .ready(hubId: hub.id, request: req, fromScan: false)
            case .failed(let msg, let retryable):
                phase = .failed(msg, retryable: retryable)
            }
        }
    }

    private func decide(hub: Hub, request: Bonfire_V1_PairRequest, approve: Bool) async {
        guard !busy else { return }
        busyAction = approve
        actionError = nil
        let result = await hub.answerPairRequest(id: request.requestID, approve: approve, limited: limited)
        busyAction = nil
        switch result {
        case .done:
            answered += 1
            onDone()
        case .gone(let msg):
            phase = .failed(msg, retryable: false)
        case .maybeDone(let msg), .failed(let msg):
            actionError = msg
        }
    }
}

// MARK: - "扫码登录电脑" sheet (owner only, next to "添加设备")

/// Dedicated scanner sheet for owner devices to approve a desktop sign-in QR code
/// (`bonfire://approve?...`, docs/protocol.md §9.8). Transitions in-place to
/// `PairApprovalBody` once a valid link matches a paired space.
struct ApproveScanSheet: View {
    let hubs: Hubs
    let onDone: () -> Void

    @State private var matchedLink: ApproveLink?
    @State private var manualMode = !Scanner.available
    @State private var manualText = ""
    @State private var error: String?
    @State private var scanAttempt = 0
    @State private var locked = false

    var body: some View {
        NavigationStack {
            Group {
                if let link = matchedLink {
                    PairApprovalBody(hubs: hubs, target: .approveLink(link), onBusyChange: { locked = $0 }, onDone: onDone)
                } else if manualMode || !Scanner.available {
                    manualForm
                } else {
                    cameraScanner
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", role: .cancel, action: onDone)
                        .disabled(locked)
                }
                if matchedLink == nil, Scanner.available {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button(manualMode ? "相机扫码" : "手动输入") {
                            error = nil
                            manualMode.toggle()
                        }
                    }
                }
            }
        }
        .interactiveDismissDisabled(locked)
    }

    private var cameraScanner: some View {
        ZStack(alignment: .bottom) {
            Scanner { code in
                take(code)
            }
            .id(scanAttempt)
            .ignoresSafeArea()

            VStack(spacing: 12) {
                if let error {
                    NoticeLine(kind: .error, text: error, action: NoticeAction(label: "重新扫码", symbol: "arrow.clockwise") {
                        self.error = nil
                        scanAttempt += 1
                    })
                    .font(.footnote)
                    .noticeSurface()
                }
                VStack(spacing: 8) {
                    Text("扫描电脑屏幕上的登录二维码")
                        .font(.subheadline)
                        .foregroundStyle(.primary)
                        .multilineTextAlignment(.center)
                    PasteButton(payloadType: String.self) { strings in
                        let s = strings.first ?? ""
                        Task { @MainActor in take(s) }
                    }
                    .buttonBorderShape(.capsule)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .frame(maxWidth: .infinity)
                .background(.ultraThinMaterial, in: .rect(cornerRadius: 16, style: .continuous))
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 20)
        }
        .navigationTitle("扫码登录电脑")
        .navigationBarTitleDisplayMode(.inline)
    }

    private var manualForm: some View {
        Form {
            Section {
                Text("在电脑端打开 Bonfire 登录页，扫描或复制它给出的登录链接。")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                PasteButton(payloadType: String.self) { strings in
                    let s = strings.first ?? ""
                    Task { @MainActor in take(s) }
                }
                .buttonBorderShape(.capsule)
            }
            Section("或者手动输入") {
                TextField("bonfire://approve?…", text: $manualText, axis: .vertical)
                    .font(.mono)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .onSubmit { take(manualText) }
                Button("继续") { take(manualText) }
                    .disabled(manualText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            if let error {
                Section {
                    NoticeLine(kind: .error, text: error)
                }
            }
        }
        .navigationTitle("扫码登录电脑")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func take(_ raw: String) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            error = "剪贴板里没有链接"
            return
        }
        if let approve = Pairing.parseApprove(trimmed) {
            switch hubs.matchSpace(for: approve) {
            case .notFound:
                error = PairRequestMatcher.noMatchingSpaceMessage
            case .notOwner:
                error = PairRequestMatcher.notOwnerMessage
            case .matched:
                error = nil
                matchedLink = approve
            }
            return
        }
        if Pairing.parse(trimmed) != nil {
            error = "这是添加新 Firelink 的配对链接，请到「添加 Firelink」扫描"
            return
        }
        error = "这不是电脑登录二维码，应该是 bonfire://approve?hub=…&req=…&code=…"
    }
}
