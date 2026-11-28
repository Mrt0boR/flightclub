import Foundation

/// The tracked flights on disk: one saved Go session per flight, plus the
/// app-side settings for it. Read at launch and by every background refresh,
/// written after every change, so a cold background launch picks up exactly
/// where the app left off.
struct TrackedRecord: Codable {
    var session: String       // FlightcoreFlight.save()
    var autoRefresh: Bool
    var progressive: Bool
}

enum TrackedFile {
    static var dataDirectory: URL {
        let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("flightclub", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    private static var url: URL { dataDirectory.appendingPathComponent("tracked.json") }

    static func load() -> [TrackedRecord] {
        guard let data = try? Data(contentsOf: url) else { return [] }
        return (try? JSONDecoder().decode([TrackedRecord].self, from: data)) ?? []
    }

    static func save(_ records: [TrackedRecord]) {
        guard let data = try? JSONEncoder().encode(records) else { return }
        try? data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
    }
}
