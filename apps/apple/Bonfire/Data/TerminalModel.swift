import Foundation
import Observation

typealias TerminalMode = Bonfire_V1_TerminalMode
typealias TerminalSize = Bonfire_V1_TerminalSize

/// One open terminal (docs/protocol.md §9): follows terminal/<key>, applies
/// frames in order and resubscribes from a full frame on any gap.
@Observable
final class TerminalModel {
    private(set) var mode: TerminalMode = .unspecified
    private(set) var driver = ""
    private(set) var reason = ""
    /// Bumps on every applied frame; the grid itself is mutable.
    private(set) var version = 0
    private(set) var error: String?

    @ObservationIgnored let grid = Grid(cols: 80, rows: 24)
    let ref: SessionRef
    @ObservationIgnored private let link: HubLink
    @ObservationIgnored private var epoch = ""
    @ObservationIgnored private var seq: UInt64 = 0
    /// The size we drive at, or nil to watch.
    @ObservationIgnored private var control: TerminalSize?
    @ObservationIgnored private var force = false

    var driving: Bool { mode == .control }
    private var topic: String { "terminal/\(ref.key)" }

    init(link: HubLink, key: String) {
        self.link = link
        ref = SessionRef(key: key)
    }

    /// Follows the terminal until cancelled; gives it back when done.
    func run() async {
        async let events: Void = pump(link.events())
        async let statuses: Void = follow(link.statuses())
        _ = await (events, statuses)
        if driving { link.notify(.with { $0.terminalRelease = .with { $0.session = ref } }) }
        link.send(.with { $0.unsubscribe = .with { $0.topic = topic } })
    }

    private func pump(_ events: AsyncStream<Envelope>) async {
        for await ev in events {
            switch ev.body {
            case .terminalFrame(let f) where f.session.key == ref.key: frame(f)
            case .terminalState(let s) where s.session.key == ref.key: state(s)
            default: break
            }
        }
    }

    private func follow(_ statuses: AsyncStream<LinkStatus>) async {
        for await st in statuses where st.isOnline { await subscribe() }
    }

    private func subscribe(fresh: Bool = false) async {
        if fresh {
            epoch = ""
            seq = 0
        }
        do {
            _ = try await link.call(.with {
                $0.subscribe = .with {
                    $0.topic = topic
                    $0.since = seq
                    $0.terminal = .with {
                        $0.epoch = epoch
                        if let control { $0.control = control }
                        $0.force = force
                    }
                }
            })
            force = false
        } catch {
            self.error = failure("没连上终端", error, next: "退回去再进来试试")
        }
    }

    private func frame(_ f: Bonfire_V1_TerminalFrame) {
        let next = f.epoch == epoch && f.seq == seq + 1
        if !next && !f.full {
            if f.epoch == epoch && f.seq <= seq { return } // already have it
            // A gap: start again from a full frame (docs/protocol.md §9.1).
            Task { await subscribe(fresh: true) }
            return
        }
        if f.full { grid.resize(cols: Int(f.cols), rows: Int(f.rows)) }
        grid.feed(String(decoding: f.data, as: UTF8.self))
        epoch = f.epoch
        seq = f.seq
        version += 1
        error = nil
    }

    private func state(_ s: Bonfire_V1_TerminalState) {
        mode = s.mode
        driver = s.driverName
        reason = s.reason
        if s.mode != .control { control = nil }
    }

    /// Takes control at this size; force takes it from a program on the
    /// computer. Nil on success, else why not.
    func takeControl(cols: Int, rows: Int, force: Bool = false) async -> String? {
        let size = TerminalSize.with { $0.cols = UInt32(cols); $0.rows = UInt32(rows) }
        do {
            let r = try await link.call(.with {
                $0.terminalControl = .with { $0.session = ref; $0.size = size; $0.force = force }
            })
            control = size
            if case .terminalState(let s) = r.body { state(s) }
            return nil
        } catch let e as HubError {
            if e.code == "attach_busy" { mode = .busy }
            return plainReason(e) ?? "没接管成，再试一次"
        } catch {
            return failure("没接管成", error)
        }
    }

    /// Stops driving, now or after a while (the app went to the background).
    func release(after seconds: Int = 0) {
        guard driving else { return }
        link.notify(.with { $0.terminalRelease = .with { $0.session = ref; $0.afterSeconds = UInt32(seconds) } })
        if seconds == 0 { control = nil }
    }

    func input(_ s: String) {
        guard driving, !s.isEmpty else { return }
        link.notify(.with { $0.terminalInput = .with { $0.session = ref; $0.data = Data(s.utf8) } })
    }

    func resize(cols: Int, rows: Int) {
        guard driving else { return }
        let size = TerminalSize.with { $0.cols = UInt32(cols); $0.rows = UInt32(rows) }
        if size == control { return }
        control = size
        link.notify(.with { $0.terminalResize = .with { $0.session = ref; $0.size = size } })
    }

    func scroll(_ lines: Int) {
        if driving && lines != 0 { link.notify(.with { $0.terminalScroll = .with { $0.session = ref; $0.lines = Int32(lines) } }) }
    }

    /// Ended streams are picked up again by subscribing anew.
    func reopen() async { await subscribe(fresh: true) }
}
