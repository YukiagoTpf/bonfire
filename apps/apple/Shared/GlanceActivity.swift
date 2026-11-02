import ActivityKit
import Foundation

/// The phone's one Live Activity (docs/protocol.md §13.5). It has nothing
/// of its own: all it shows is the glance. Hubs start it by this type's
/// name ("attributes-type").
nonisolated struct BonfireActivityAttributes: ActivityAttributes, Sendable {
    typealias ContentState = Glance
}
