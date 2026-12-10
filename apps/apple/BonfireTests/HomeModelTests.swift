import Foundation
import Testing
@testable import Bonfire

private final class HomeModelFixtureBundle {}

struct HomeModelTests {
    @Test func sharedFleetVectors() throws {
        let bundle = Bundle(for: HomeModelFixtureBundle.self)
        let url = try #require(bundle.url(forResource: "vectors", withExtension: "json"))
        let data = try Data(contentsOf: url)
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let now = try #require(vector["now"] as? Int64)
            let spaces = (vector["otherSpace"] as? [String: Any]).map { [vector, $0] } ?? [vector]
            var snapshots = try spaces.map { space in
                let fleet = try #require(space["fleet"] as? [String: Any])
                let update = try Bonfire_V1_FleetUpdate(jsonUTF8Bytes: JSONSerialization.data(withJSONObject: fleet))
                let expected = try #require(space["expected"] as? NSDictionary)
                return (fleet: Fleet().applying(update), expected: expected)
            }
            if spaces.count > 1 { snapshots.append(snapshots[0]) }

            for (index, snapshot) in snapshots.enumerated() {
                let model = buildHomeModel(
                    snapshot.fleet, now: now, localMachineId: vector["localMachineId"] as? String,
                    ledger: true, owner: true, worktrees: true, trouble: true
                )
                let actual = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(model)) as? NSDictionary)
                #expect(actual == snapshot.expected, "\(name) [\(index)]: \(actual)")
            }
        }
    }
}
