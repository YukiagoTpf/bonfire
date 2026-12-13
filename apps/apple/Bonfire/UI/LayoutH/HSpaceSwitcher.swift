import SwiftUI

/// Rounded-square tinted badge showing a space's local icon and colour
/// (docs/spaces.md §2.1).
struct SpaceBadge: View {
    let appearance: SpaceAppearance
    var size: CGFloat = 32
    var active: Bool = true

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
                .fill(appearance.color.opacity(active ? 1 : 0.16))
            Image(systemName: appearance.symbol)
                .resizable()
                .scaledToFit()
                .frame(width: size * 0.46, height: size * 0.46)
                .foregroundStyle(active ? Color.white : appearance.color)
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// Small relay indicator placed beside the space name when connected through
/// the personal hub's HTTPS relay (docs/spaces.md §3.2).
struct RelayMark: View {
    let transport: SpaceTransport

    var body: some View {
        if let spoken = transport.accessibilityLabel {
            Image(systemName: BonfireIcon.spaceRelay.systemName)
                .font(.caption.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, 2)
                .background(Color(uiColor: .tertiarySystemFill), in: .capsule)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(spoken)
        }
    }
}

/// Space switcher at the top of Layout H's sidebar on both iPhone and iPad
/// (docs/spaces.md §3.1–3.2). Hidden when only a single hub is paired.
struct HSpaceSwitcher: View {
    let hubs: Hubs
    let active: Hub
    let onSelect: (String) -> Void
    var onEditAppearance: ((String) -> Void)? = nil

    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var switched = 0

    private var others: [Hub] {
        hubs.hubs.filter { $0.id != active.id }
    }

    var body: some View {
        if SpaceRules.shouldShowSwitcher(hubCount: hubs.hubs.count) {
            Group {
                if typeSize.isAccessibilitySize {
                    VStack(alignment: .leading, spacing: 10) {
                        currentHeader
                        otherButtons
                    }
                } else {
                    HStack(spacing: 10) {
                        currentHeader
                        Spacer(minLength: 4)
                        otherButtons
                    }
                }
            }
            .padding(.vertical, 2)
            .sensoryFeedback(.selection, trigger: switched)
        }
    }

    private var currentHeader: some View {
        HStack(spacing: 10) {
            SpaceBadge(appearance: hubs.appearance(for: active), size: 34, active: true)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 5) {
                    Text(active.name)
                        .font(.headline)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                    RelayMark(transport: active.transport)
                }
                Text(statusCaption)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(currentSpokenLabel)
        .contextMenu {
            if let onEditAppearance {
                Button("空间外观", systemImage: "paintbrush") { onEditAppearance(active.id) }
            }
        }
    }

    private var otherButtons: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                ForEach(others) { other in
                    let hasDot = SpaceRules.hasWaiting(hub: other, hubs: hubs)
                    Button {
                        switched += 1
                        onSelect(other.id)
                    } label: {
                        ZStack(alignment: .topTrailing) {
                            SpaceBadge(appearance: hubs.appearance(for: other), size: 30, active: false)
                            if hasDot {
                                Circle()
                                    .fill(StateTone.needsYou.dot)
                                    .frame(width: 9, height: 9)
                                    .overlay {
                                        Circle().stroke(Color(uiColor: .systemGroupedBackground), lineWidth: 1.5)
                                    }
                                    .offset(x: 2, y: -2)
                            }
                        }
                        // Minimum 44 pt touch target without crowding visual badges (ui-guidelines 2.2).
                        .frame(width: 44, height: 44)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("切换到 \(other.name) 空间" + (hasDot ? "，有待处理事项" : ""))
                    .contextMenu {
                        if let onEditAppearance {
                            Button("编辑 \(other.name) 外观", systemImage: "paintbrush") { onEditAppearance(other.id) }
                        }
                    }
                }
            }
        }
        .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
        .fixedSize(horizontal: !typeSize.isAccessibilitySize && others.count <= 3, vertical: true)
    }

    private var statusCaption: String {
        if active.demo ? active.debugOffline : active.isStale {
            return "连不上"
        }
        if let relay = active.transport.shortLabel {
            return relay
        }
        if case .connecting = active.status, !active.demo {
            return "正在连接…"
        }
        return "当前空间"
    }

    private var currentSpokenLabel: String {
        var parts = ["当前空间 \(active.name)"]
        if let relay = active.transport.accessibilityLabel {
            parts.append(relay)
        } else if active.demo ? active.debugOffline : active.isStale {
            parts.append("连不上")
        }
        return parts.joined(separator: "，")
    }
}

/// Top status line shown when the active space cannot be reached
/// (docs/spaces.md §3.2; ui-guidelines 5.2, 5.6, 11.6).
struct HSpaceStatusBar: View {
    let banner: SpaceUnreachableBanner
    let onReconnect: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var retrying = false

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: 8) {
                    message
                    reconnectButton
                }
            } else {
                HStack(spacing: 10) {
                    message
                    Spacer(minLength: 4)
                    reconnectButton
                }
            }
        }
        .padding(.horizontal, Space.lg)
        .padding(.vertical, Space.md)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: .rect(cornerRadius: 12))
        .overlay {
            RoundedRectangle(cornerRadius: 12)
                .stroke(Color(uiColor: .separator).opacity(0.6), lineWidth: 0.5)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 6)
    }

    private var message: some View {
        HStack(spacing: 8) {
            Image(systemName: "wifi.slash")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(banner.text)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .monospacedDigit()
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var reconnectButton: some View {
        Button {
            retrying = true
            onReconnect()
            Task {
                try? await Task.sleep(for: .seconds(1.5))
                retrying = false
            }
        } label: {
            ZStack {
                Text("重连").opacity(retrying ? 0 : 1)
                if retrying { ProgressView().controlSize(.small) }
            }
            .font(.footnote.weight(.medium))
            .padding(.horizontal, Space.lg)
            .padding(.vertical, Space.sm)
        }
        .buttonStyle(.bordered)
        .controlSize(.small)
        .disabled(retrying)
        .accessibilityLabel("重连 \(banner.hubName)")
    }
}

/// Settings page to pick each space's local icon and colour (docs/spaces.md §2.1).
struct SpaceSettingsView: View {
    let hubs: Hubs
    var initialHubId: String? = nil

    @State private var selectedHubId: String = ""

    private var selectedHub: Hub? {
        hubs.hub(selectedHubId) ?? hubs.activeHub ?? hubs.hubs.first
    }

    var body: some View {
        Form {
            if hubs.hubs.count > 1 {
                Section("选择空间") {
                    Picker("空间", selection: $selectedHubId) {
                        ForEach(hubs.hubs) { h in
                            Text(h.name).tag(h.id)
                        }
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                }
            }

            if let hub = selectedHub {
                let current = hubs.appearance(for: hub)
                Section {
                    HStack(spacing: 14) {
                        SpaceBadge(appearance: current, size: 48, active: true)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.name).font(.headline)
                            Text("仅保存在这台设备上").font(.footnote).foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.vertical, 4)
                }

                Section("图标") {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 48), spacing: 10)], spacing: 10) {
                        ForEach(SpaceAppearance.symbols, id: \.self) { sym in
                            let on = current.symbol == sym
                            Button {
                                var next = current
                                next.symbol = sym
                                hubs.setAppearance(next, for: hub.id)
                            } label: {
                                Image(systemName: sym)
                                    .font(.title3)
                                    .foregroundStyle(on ? Color.white : Color.primary)
                                    .frame(width: 46, height: 46)
                                    .background(on ? current.color : Color(uiColor: .tertiarySystemFill),
                                                in: .rect(cornerRadius: 12, style: .continuous))
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }
                    .padding(.vertical, 4)
                }

                Section("颜色") {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 48), spacing: 10)], spacing: 10) {
                        ForEach(SpaceAppearance.colors) { opt in
                            let on = current.colorName == opt.name
                            Button {
                                var next = current
                                next.colorName = opt.name
                                hubs.setAppearance(next, for: hub.id)
                            } label: {
                                ZStack {
                                    Circle()
                                        .fill(opt.color)
                                        .frame(width: 36, height: 36)
                                    if on {
                                        Image(systemName: "checkmark")
                                            .font(.footnote.weight(.bold))
                                            .foregroundStyle(.white)
                                    }
                                }
                                .frame(width: 46, height: 46)
                                .contentShape(.circle)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(opt.label)
                            .accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }
                    .padding(.vertical, 4)
                }
            }
        }
        .navigationTitle("空间外观")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear {
            if selectedHubId.isEmpty {
                selectedHubId = initialHubId ?? hubs.activeHub?.id ?? hubs.hubs.first?.id ?? ""
            }
        }
    }
}
