import Foundation
import Flightcore

// Swift conveniences over the gomobile-generated Flightcore API. gomobile
// cannot carry slices across, so lists arrive as Len/Get wrappers; these turn
// them into arrays. Nothing here holds flight logic: that lives in Go.

extension FlightcoreEventList {
    var array: [FlightcoreEvent] { (0..<len()).compactMap { get($0) } }
}

extension FlightcoreAirportList {
    var array: [FlightcoreAirport] { (0..<len()).compactMap { get($0) } }
}

extension FlightcoreRecentList {
    var array: [FlightcoreRecent] { (0..<len()).compactMap { get($0) } }
}

extension Optional where Wrapped == FlightcoreEventList {
    var array: [FlightcoreEvent] { self?.array ?? [] }
}

/// Wraps a package-level gomobile function that reports errors through an
/// NSError pointer, so it can be used with `try`.
func goCall<T>(_ body: (NSErrorPointer) -> T) throws -> T {
    var err: NSError?
    let value = body(&err)
    if let err { throw err }
    return value
}

extension Array {
    subscript(safe i: Int) -> Element? { indices.contains(i) ? self[i] : nil }
}

enum Airports {
    static func search(_ query: String, limit: Int = 8) -> [FlightcoreAirport] {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return [] }
        return FlightcoreSearchAirports(q, limit)?.array ?? []
    }
}

extension FlightcoreEvent {
    /// Kinds worth a notification. "tracking" is only an in-app log line.
    var shouldNotify: Bool { kind != "tracking" }
}

/// Go objects are internally synchronised (every Flight and Core method takes
/// a lock), so handing them to a background task is safe.
extension FlightcoreCore: @unchecked @retroactive Sendable {}
extension FlightcoreFlight: @unchecked @retroactive Sendable {}
extension FlightcoreEventList: @unchecked @retroactive Sendable {}
extension FlightcoreStatus: @unchecked @retroactive Sendable {}
