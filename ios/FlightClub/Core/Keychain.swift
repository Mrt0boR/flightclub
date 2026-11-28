import Foundation
import Security

/// Secrets (OpenSky credentials, the Discord webhook URL) live in the
/// Keychain, never in UserDefaults or the Go data directory. Readable after
/// first unlock so a background refresh can use them.
enum Keychain {
    enum Key: String {
        case openSkyClientID = "opensky.client_id"
        case openSkyClientSecret = "opensky.client_secret"
        case discordWebhook = "discord.webhook"
    }

    private static let service = "com.jamesbailey.flightclub"

    static func get(_ key: Key) -> String {
        var query = base(key)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: AnyObject?
        guard SecItemCopyMatching(query as CFDictionary, &out) == errSecSuccess,
              let data = out as? Data,
              let value = String(data: data, encoding: .utf8) else { return "" }
        return value
    }

    static func set(_ key: Key, _ value: String) {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        SecItemDelete(base(key) as CFDictionary)
        guard !trimmed.isEmpty else { return }
        var item = base(key)
        item[kSecValueData as String] = Data(trimmed.utf8)
        item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(item as CFDictionary, nil)
    }

    private static func base(_ key: Key) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: key.rawValue]
    }
}
