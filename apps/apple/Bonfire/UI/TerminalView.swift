import SwiftUI
import UIKit

private let termBG = Color.terminalBackground
private let termFG = Color.terminalText
/// Font size when driving; the grid follows the screen at this size.
private let driveFont: CGFloat = 13
private let minFont: CGFloat = 6
private let maxFont: CGFloat = 16

/// A cell's size at a font size, from 100 characters for sub-pixel precision.
private func cellSize(_ size: CGFloat) -> CGSize {
    let font = UIFont.monospacedSystemFont(ofSize: size, weight: .regular)
    let w = (String(repeating: "M", count: 100) as NSString).size(withAttributes: [.font: font]).width / 100
    return CGSize(width: w, height: ceil(font.lineHeight))
}

/// A session's terminal (docs/architecture.md §8.4): a mirror by default;
/// after "接管" the pane takes this screen's size and keys go to it.
struct TerminalView: View {
    let hub: Hub
    let key: String

    @State private var model: TerminalModel
    @State private var note: String?
    /// The grid size this screen fits when driving.
    @State private var want: (cols: Int, rows: Int)?
    @State private var resumeOnReturn = false
    @Environment(\.scenePhase) private var phase

    init(hub: Hub, key: String) {
        self.hub = hub
        self.key = key
        _model = State(initialValue: TerminalModel(link: hub.link, key: key))
    }

    private var canDrive: Bool { hub.account.role == "owner" }

    var body: some View {
        GeometryReader { geo in
            Screen(model: model, version: model.version, area: geo.size)
                .onChange(of: geo.size, initial: true) { _, size in fit(size) }
        }
        .background(termBG)
        .safeAreaBar(edge: .top) { banner }
        .safeAreaBar(edge: .bottom) {
            if model.driving { KeyBar(model: model).transition(.move(edge: .bottom).combined(with: .opacity)) }
        }
        .motion(Motion.sheet, value: model.driving)
        .navigationTitle(hub.fleet.sessions[key]?.displayTitle ?? model.ref.sessionID)
        .navigationSubtitle(modeLabel)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            // Icons, named for what they do (docs/ui-guidelines.md 1.1, 1.2).
            ToolbarItem(placement: .topBarTrailing) {
                if model.driving {
                    Button("交还终端", systemImage: BonfireIcon.releaseTerminal.systemName) { model.release() }
                } else if canDrive {
                    Button("接管终端", systemImage: BonfireIcon.takeTerminal.systemName) { takeOver() }.buttonStyle(.glassProminent)
                }
            }
        }
        .environment(\.colorScheme, .dark)
        .task { await model.run() }
        // In the background for a while: give the pane back (docs/protocol.md §9.3).
        .onChange(of: phase) { _, p in
            switch p {
            case .background where model.driving:
                resumeOnReturn = true
                model.release(after: 25)
            case .active where resumeOnReturn:
                resumeOnReturn = false
                takeOver()
            default:
                break
            }
        }
    }

    private func fit(_ size: CGSize) {
        let cell = cellSize(driveFont)
        let cols = max(20, Int(size.width / cell.width))
        let rows = max(5, Int(size.height / cell.height))
        want = (cols, rows)
        model.resize(cols: cols, rows: rows)
    }

    private func takeOver(force: Bool = false) {
        guard let want else { return }
        Task { note = await model.takeControl(cols: want.cols, rows: want.rows, force: force) }
    }

    private var modeLabel: String {
        switch model.mode {
        case .mirror: model.driver.isEmpty ? "镜像" : "镜像 · \(model.driver) 在操作"
        case .control: "接管中"
        case .busy: "电脑上有程序占着"
        case .taken: model.reason == "program" ? "被电脑上的程序接管了" : "被 \(model.driver) 接管了"
        case .unsupported: "这台电脑不支持终端流"
        case .ended: "已结束"
        default: "连接中"
        }
    }

    @ViewBuilder private var banner: some View {
        let text: String? = switch model.mode {
        case .busy: "电脑上有程序占着这个终端。现在是镜像。"
        case .ended:
            switch model.reason {
            case "session_gone": "会话已经不在了。"
            case "env_offline": "那台电脑离线了。"
            case "pane_unverified": "无法确认会话所在的窗格，终端已关闭。"
            case "terminal_input_failed": "终端输入失败，连接已关闭。"
            case "lease_expired": "连接超时，终端已关闭。"
            default: "终端已结束。"
            }
        case .unsupported: "这台电脑上的 herdr 不支持终端流。"
        default: note ?? model.error
        }
        if let text {
            // One notice line (docs/ui-guidelines.md 5.10), its one action at the end.
            let action: NoticeAction? = if model.mode == .busy {
                NoticeAction(label: "强制接管终端", symbol: BonfireIcon.takeTerminal.systemName) { takeOver(force: true) }
            } else if model.mode == .ended && model.reason != "session_gone" {
                NoticeAction(label: "重新连接终端") { Task { await model.reopen() } }
            } else {
                nil
            }
            NoticeLine(kind: model.mode == .ended || model.mode == .unsupported || model.mode == .busy ? .info : .warning,
                       text: text, action: action)
                .font(.footnote)
                .noticeSurface()
                .padding(.horizontal, 12).padding(.top, 4)
                .transition(.blurReplace)
        }
    }
}

/// The grid on screen. Watching, the font shrinks to fit the width (and
/// scrolls past the smallest size); driving, it stays readable and a drag
/// scrolls the pane.
private struct Screen: View {
    let model: TerminalModel
    let version: Int
    let area: CGSize

    @State private var dragged: CGFloat = 0

    var body: some View {
        let grid = model.grid
        let driving = model.driving
        let size = driving ? driveFont : fitSize(grid.cols)
        let cell = cellSize(size)
        let canvas = GridCanvas(grid: grid, version: version, fontSize: size, cell: cell)
            .frame(width: CGFloat(grid.cols) * cell.width, height: CGFloat(grid.rows) * cell.height)
        if driving {
            canvas
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .contentShape(.rect)
                .gesture(DragGesture(minimumDistance: 4)
                    .onChanged { g in
                        let lines = Int((g.translation.height - dragged) / cell.height)
                        if lines != 0 {
                            model.scroll(-lines)
                            dragged += CGFloat(lines) * cell.height
                        }
                    }
                    .onEnded { _ in dragged = 0 })
        } else {
            ScrollView([.horizontal, .vertical]) { canvas }
                .scrollBounceBehavior(.basedOnSize, axes: [.horizontal, .vertical])
        }
    }

    /// The largest size whose grid fits the width.
    private func fitSize(_ cols: Int) -> CGFloat {
        let w0 = cellSize(driveFont).width
        var s = min(max(driveFont * area.width / (CGFloat(cols) * w0), minFont), maxFont)
        for _ in 0..<3 {
            let w = cellSize(s).width
            if CGFloat(cols) * w <= area.width || s <= minFont { break }
            s = max(s * area.width / (CGFloat(cols) * w) * 0.995, minFont)
        }
        return s
    }
}

/// Draws the cells: runs of plain narrow text in one go, wide and other
/// characters one cell at a time.
private struct GridCanvas: View {
    let grid: Grid
    let version: Int
    let fontSize: CGFloat
    let cell: CGSize

    var body: some View {
        Canvas { ctx, _ in
            _ = version
            for r in 0..<grid.rows {
                var c = 0
                while c < grid.cols {
                    let st = grid.style(r, c)
                    let txt = grid.text(r, c)
                    let wide = !txt.isEmpty && c + 1 < grid.cols && grid.text(r, c + 1).isEmpty
                    var end = c + 1
                    if !wide && isPlain(txt) {
                        while end < grid.cols && grid.style(r, end) == st && isPlain(grid.text(r, end)) { end += 1 }
                    }
                    let span = wide ? 2 : end - c
                    var fg = TermColor.toRGB(st.fg).map { Color(hex: $0) } ?? termFG
                    var bg = TermColor.toRGB(st.bg).map { Color(hex: $0) }
                    if st.inverse {
                        let f = fg
                        fg = bg ?? termBG
                        bg = f
                    }
                    let origin = CGPoint(x: CGFloat(c) * cell.width, y: CGFloat(r) * cell.height)
                    if let bg {
                        ctx.fill(Path(CGRect(origin: origin, size: CGSize(width: CGFloat(span) * cell.width, height: cell.height))), with: .color(bg))
                    }
                    let s = wide ? txt : (c..<end).map { grid.text(r, $0) }.joined()
                    if !st.hidden && !s.allSatisfy({ $0 == " " }) {
                        var t = Text(s).font(.system(size: fontSize, weight: st.bold ? .bold : .regular, design: .monospaced))
                            .foregroundStyle(st.dim ? fg.opacity(0.6) : fg)
                        if st.italic { t = t.italic() }
                        if st.underline { t = t.underline() }
                        if st.strike { t = t.strikethrough() }
                        ctx.draw(t, at: origin, anchor: .topLeading)
                    }
                    c += span
                }
            }
            if grid.cursorVisible {
                let rect = CGRect(x: CGFloat(grid.cursorCol) * cell.width, y: CGFloat(grid.cursorRow) * cell.height,
                                  width: cell.width, height: cell.height)
                ctx.stroke(Path(rect), with: .color(termFG), lineWidth: 1.5)
            }
        }
        .background(termBG)
    }

    private func isPlain(_ s: String) -> Bool {
        s.unicodeScalars.count == 1 && s.unicodeScalars.first!.isASCII
    }
}

/// Keys a phone keyboard lacks, and a line to type into (composed text goes
/// in one piece; return sends it with Enter). Ctrl applies to the next
/// letter: tap once for one key, twice to keep it on (docs/architecture.md
/// §5.5).
private struct KeyBar: View {
    let model: TerminalModel

    @State private var text = ""
    /// 0 off, 1 once, 2 locked.
    @State private var ctrl = 0
    @State private var taps = 0
    @FocusState private var typing: Bool

    /// Each key: what it shows, what it sends, whether holding repeats it,
    /// and what VoiceOver calls it (docs/ui-guidelines.md 10.1).
    private static let keys: [(String, String, Bool, String)] = [
        ("Esc", "\u{1B}", false, "Esc"), ("Tab", "\t", false, "Tab"), ("⇧Tab", "\u{1B}[Z", false, "Shift Tab"),
        ("↑", "\u{1B}[A", true, "上箭头"), ("↓", "\u{1B}[B", true, "下箭头"), ("←", "\u{1B}[D", true, "左箭头"), ("→", "\u{1B}[C", true, "右箭头"),
        ("^C", "\u{03}", false, "Control C"), ("⌫", "\u{7F}", true, "退格"), ("↵", "\r", false, "回车"),
    ]

    var body: some View {
        VStack(spacing: 8) {
            ScrollView(.horizontal, showsIndicators: false) {
                GlassEffectContainer(spacing: 6) {
                    HStack(spacing: 6) {
                        Button { ctrl = (ctrl + 1) % 3 } label: {
                            Label("Ctrl", systemImage: ctrl == 2 ? "lock.fill" : "control")
                                .labelStyle(.titleAndIcon)
                        }
                        .buttonStyle(.glassProminent)
                        .tint(ctrl > 0 ? Color.ink : Color.clear)
                        .accessibilityLabel("Control")
                        .accessibilityValue(["关", "下一个键", "锁定"][ctrl])
                        ForEach(Self.keys, id: \.0) { label, seq, repeats, name in
                            Button(label) {
                                taps += 1
                                model.input(seq)
                            }
                            .buttonStyle(.glass)
                            .buttonRepeatBehavior(repeats ? .enabled : .disabled)
                            .accessibilityLabel(name)
                        }
                    }
                    .font(.callout.monospaced())
                    .padding(.horizontal, 12)
                }
            }
            TextField(ctrl > 0 ? "Ctrl + 一个字母" : "输入，回车发到终端", text: $text)
                .font(.body.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.send)
                .focused($typing)
                .padding(.horizontal, 16).padding(.vertical, Space.lg)
                .glassEffect(.regular.interactive(), in: .capsule)
                .padding(.horizontal, 12)
                .onSubmit {
                    model.input(text + "\r")
                    text = ""
                    taps += 1
                    typing = true
                }
                .onChange(of: text) { _, t in
                    // Ctrl+letter is the letter's code & 0x1F.
                    guard ctrl > 0, let ch = t.lowercased().unicodeScalars.first else { return }
                    if ("a"..."z").contains(ch) || "@[\\]^_".unicodeScalars.contains(ch) {
                        model.input(String(UnicodeScalar(UInt8(ch.value & 0x1F))))
                        taps += 1
                    }
                    text = ""
                    if ctrl == 1 { ctrl = 0 }
                }
        }
        .padding(.bottom, 6)
        .sensoryFeedback(.impact(weight: .light), trigger: taps)
        .motion(Motion.snappy, value: ctrl)
    }
}
