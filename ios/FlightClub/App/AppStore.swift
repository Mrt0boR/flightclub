import Foundation
import Observation
import BackgroundTasks
import Flightcore

/// One flight the user is following.
@MainActor @Observable
final class Tracked: Identifiable {
    let handle: FlightcoreFlight
    var status: FlightcoreStatus
    var autoRefresh: Bool
    var progressive: Bool
    var nextRefresh: Date
    var refreshing = false
    var lastError: String?
    var log: [LogLine] = []

    nonisolated var id: ObjectIdentifier { ObjectIdentifier(self) }
    var name: String { status.flight }

    init(handle: FlightcoreFlight, autoRefresh: Bool = true, progressive: Bool = false) {
        self.handle = handle
        self.status = handle.status()!
        self.autoRefresh = autoRefresh
        self.progressive = progressive
        handle.setProgressiveRefresh(progressive)
        self.nextRefresh = .now + TimeInterval(handle.nextRefreshSec())
    }

    var record: TrackedRecord {
        TrackedRecord(session: handle.save(), autoRefresh: autoRefresh, progressive: progressive)
    }
}

struct LogLine: Identifiable {
    let id = UUID()
    let at: Date
    let text: String
}

/// App state and the polling loop. Holds no flight logic: every rule (phase
/// changes, ETA, alerts, refresh interval) comes from the Go core; this only
/// schedules calls and moves results to the screen and to notifications.
@MainActor @Observable
final class AppStore {
    static let shared = AppStore()
    static let refreshTaskID = "com.jamesbailey.flightclub.refresh"

    let core: FlightcoreCore
    private(set) var flights: [Tracked] = []
    private(set) var recents: [FlightcoreRecent] = []
    private(set) var creditsText = ""
    var now = Date()
    var tab: AppTab = .flights

    private var timer: Timer?

    private init() {
        var err: NSError?
        core = FlightcoreNewCore(TrackedFile.dataDirectory.path,
                                 Keychain.get(.openSkyClientID),
                                 Keychain.get(.openSkyClientSecret), &err)!
        for record in TrackedFile.load() {
            guard let flight = try? core.restore(record.session) else { continue }
            flights.append(Tracked(handle: flight, autoRefresh: record.autoRefresh, progressive: record.progressive))
        }
        reloadRecents()
        updateCredits()
    }

    // MARK: Lifecycle

    func startClock() {
        guard timer == nil else { return }
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.tick() }
        }
    }

    func stopClock() {
        timer?.invalidate()
        timer = nil
    }

    /// Every second while the app is open: run the countdown and start any
    /// refresh that is due. Never touches the network itself.
    private func tick() {
        now = Date()
        for t in flights {
            let events = t.handle.tick().array
            if !events.isEmpty { handle(events, for: t) }
            t.status = t.handle.status()!
            if t.autoRefresh, !t.status.done, !t.refreshing, now >= t.nextRefresh {
                Task { await refresh(t) }
            }
        }
    }

    // MARK: Finding and tracking

    /// Looks a flight up. Downloads the full OpenSky feed, so foreground only.
    func find(_ flight: String) async throws -> FlightcoreFlight {
        let core = core
        defer { updateCredits() }
        return try await Task.detached(priority: .userInitiated) {
            try core.find(flight)
        }.value
    }

    func track(_ flight: FlightcoreFlight) {
        let t = Tracked(handle: flight)
        if isTracked(t.name) { return }
        flights.insert(t, at: 0)
        handle(flight.takeEvents().array, for: t)
        try? flight.remember()
        reloadRecents()
        Notifier.shared.scheduleReminder(for: t.status)
        persist()
        scheduleBackgroundRefresh()
        // Ask at the moment the value is obvious: the user just asked to be
        // told when this flight lands. iOS only shows the prompt once.
        Task { await Notifier.shared.requestPermission() }
    }

    func untrack(_ t: Tracked) {
        Notifier.shared.cancelReminder(flight: t.name)
        flights.removeAll { $0 === t }
        persist()
    }

    func isTracked(_ flight: String) -> Bool {
        flights.contains { $0.name.caseInsensitiveCompare(flight) == .orderedSame }
    }

    /// Tracks a past search again and switches to the Flights tab.
    func trackRecent(at index: Int) async throws {
        if let r = recents[safe: index], isTracked(r.flight) {
            tab = .flights
            return
        }
        try await openRecent(at: index)
        tab = .flights
    }

    private func openRecent(at index: Int) async throws {
        let core = core
        let flight = try await Task.detached(priority: .userInitiated) {
            try core.openRecent(index)
        }.value
        track(flight)
        updateCredits()
    }

    func clearRecents() {
        try? core.clearRecents()
        reloadRecents()
    }

    func setAutoRefresh(_ t: Tracked, _ on: Bool) {
        t.autoRefresh = on
        if on { t.nextRefresh = .now }
        persist()
    }

    func setProgressive(_ t: Tracked, _ on: Bool) {
        t.progressive = on
        t.handle.setProgressiveRefresh(on)
        t.nextRefresh = .now + TimeInterval(t.handle.nextRefreshSec())
        persist()
    }

    func setRoute(_ t: Tracked, origin: String, dest: String) throws {
        try t.handle.setOrigin(origin)
        try t.handle.setDest(dest)
        t.status = t.handle.status()!
        try? t.handle.remember()
        reloadRecents()
        Notifier.shared.scheduleReminder(for: t.status)
        persist()
    }

    // MARK: Refresh

    func refresh(_ t: Tracked) async {
        guard !t.refreshing else { return }
        t.refreshing = true
        defer { t.refreshing = false }

        let handle = t.handle
        do {
            let events = try await Task.detached(priority: .utility) {
                try handle.refresh()
            }.value
            t.lastError = nil
            self.handle(events.array, for: t)
        } catch {
            t.lastError = error.localizedDescription
            log(t, "refresh failed: \(error.localizedDescription)")
        }
        t.status = handle.status()!
        t.nextRefresh = .now + TimeInterval(handle.nextRefreshSec())
        if t.status.done, t.autoRefresh {
            t.autoRefresh = false
            log(t, "flight down, auto-refresh off")
        }
        Notifier.shared.scheduleReminder(for: t.status)
        try? handle.remember()
        reloadRecents()
        updateCredits()
        persist()
    }

    func refreshAll() async {
        await withTaskGroup(of: Void.self) { group in
            for t in flights where !t.status.done {
                group.addTask { await self.refresh(t) }
            }
        }
    }

    // MARK: Background refresh (best effort: iOS decides when it runs)

    func scheduleBackgroundRefresh() {
        guard flights.contains(where: { !$0.status.done }) else { return }
        let request = BGAppRefreshTaskRequest(identifier: Self.refreshTaskID)
        request.earliestBeginDate = .now + 15 * 60
        try? BGTaskScheduler.shared.submit(request)
    }

    func runBackgroundRefresh(_ task: BGAppRefreshTask) {
        scheduleBackgroundRefresh() // queue the next one first, in case this is cut short
        let core = core
        task.expirationHandler = { core.cancel() }
        Task {
            await refreshAll()
            task.setTaskCompleted(success: true)
        }
    }

    // MARK: Settings

    func setCredentials(id: String, secret: String) {
        Keychain.set(.openSkyClientID, id)
        Keychain.set(.openSkyClientSecret, secret)
        core.setCredentials(Keychain.get(.openSkyClientID), clientSecret: Keychain.get(.openSkyClientSecret))
        updateCredits()
    }

    // MARK: Helpers

    private func handle(_ events: [FlightcoreEvent], for t: Tracked) {
        guard !events.isEmpty else { return }
        for e in events { log(t, e.title) }
        Notifier.shared.post(events)
    }

    private func log(_ t: Tracked, _ text: String) {
        t.log.insert(LogLine(at: .now, text: text), at: 0)
        if t.log.count > 20 { t.log.removeLast(t.log.count - 20) }
    }

    private func reloadRecents() {
        recents = core.recents()?.array ?? []
    }

    private func updateCredits() {
        let remaining = core.creditsRemaining()
        creditsText = remaining >= 0
            ? "\(remaining) credits left today"
            : "\(core.creditsUsed()) / \(core.dailyCredits()) credits used this session"
    }

    private func persist() {
        TrackedFile.save(flights.map(\.record))
    }
}
