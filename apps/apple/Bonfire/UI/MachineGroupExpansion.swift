import SwiftUI

/// Persisted expand/collapse overrides for the R4 machine-first groups.
/// The default (no override) expands the most recent machine; the first
/// manual toggle of a group is stored in UserDefaults so the state survives
/// launches and follows the hub/space the group id is scoped to.
@Observable
final class MachineGroupExpansion {
    private let defaults: UserDefaults
    private var overrides: [String: Bool]

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        self.overrides = defaults.dictionary(forKey: Self.storeKey) as? [String: Bool] ?? [:]
    }

    func isExpanded(_ groupId: String, defaultExpanded: Bool) -> Bool {
        overrides[groupId] ?? defaultExpanded
    }

    func toggle(_ groupId: String, defaultExpanded: Bool) {
        overrides[groupId] = isExpanded(groupId, defaultExpanded: defaultExpanded) ? false : true
        defaults.set(overrides, forKey: Self.storeKey)
    }

    /// Removes all stored overrides (used by tests and future reset entry).
    func reset() {
        overrides = [:]
        defaults.removeObject(forKey: Self.storeKey)
    }

    static let storeKey = "bonfire.machineGroups.expanded.v1"
}
