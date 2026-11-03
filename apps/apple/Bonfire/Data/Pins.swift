import Foundation
import Observation

/// The projects pinned on this device, in the order they were pinned
/// (docs/layout.md §3.2). Kept here for now; later on the hub, the same on
/// every device.
@Observable
final class PinnedProjects {
    private(set) var names: [String]
    @ObservationIgnored private let defaults: UserDefaults
    private static let key = "projects.pinned"

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        names = defaults.stringArray(forKey: Self.key) ?? []
    }

    func contains(_ name: String) -> Bool { names.contains(name) }

    func toggle(_ name: String) {
        if let i = names.firstIndex(of: name) { names.remove(at: i) } else { names.append(name) }
        defaults.set(names, forKey: Self.key)
    }
}
