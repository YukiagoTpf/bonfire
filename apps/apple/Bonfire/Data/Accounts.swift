import Foundation
import Security

/// A hub this device is paired with (docs/architecture.md §11).
struct HubAccount: Codable, Equatable, Identifiable {
    let url: String
    let hubId: String
    let hubName: String
    let deviceId: String
    let role: String
    let token: String
    /// The certificate pin of a self-signed hub (docs/architecture.md §13.1).
    var pin: String?

    var id: String { hubId }
}

/// The paired hubs, kept in the keychain (docs/architecture.md §13.3). Readable
/// after the first unlock, so a notification's answer works on a locked phone;
/// never synced or backed up to another device.
enum AccountStore {
    private static let service = "app.bonfire.hubs"
    private static let account = "hubs"

    private static var query: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: account]
    }

    static func load() -> [HubAccount] {
        var q = query
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let data = out as? Data else { return [] }
        return (try? JSONDecoder().decode([HubAccount].self, from: data)) ?? []
    }

    static func save(_ accounts: [HubAccount]) {
        guard let data = try? JSONEncoder().encode(accounts) else { return }
        let attrs: [String: Any] = [kSecValueData as String: data,
                                    kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]
        if SecItemUpdate(query as CFDictionary, attrs as CFDictionary) == errSecItemNotFound {
            SecItemAdd(query.merging(attrs) { $1 } as CFDictionary, nil)
        }
    }
}
