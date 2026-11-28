import Foundation
import UserNotifications
import Flightcore

/// Delivers flight alerts. Three layers, each independent of the others:
///
/// 1. Event notifications: posted immediately when a poll (foreground or
///    background) raises takeoff, landing, probable landing, lost contact or
///    arriving soon.
/// 2. ETA reminder: a local notification scheduled for estimated arrival plus
///    a margin, rescheduled on every refresh. iOS delivers it even if the app
///    never runs again, so the user hears something even when background
///    refresh does not fire. Cancelled once a landing is confirmed.
/// 3. Discord: if a webhook is set, every notified event is also posted there.
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notifier()

    /// How long after the estimated arrival the reminder fires. The ETA is a
    /// straight-line estimate that reads optimistic, so this errs late.
    static let reminderMargin: TimeInterval = 10 * 60

    private let center = UNUserNotificationCenter.current()

    func configure() {
        center.delegate = self
    }

    @discardableResult
    func requestPermission() async -> Bool {
        (try? await center.requestAuthorization(options: [.alert, .sound, .badge])) ?? false
    }

    func authorizationStatus() async -> UNAuthorizationStatus {
        await center.notificationSettings().authorizationStatus
    }

    // MARK: Events

    func post(_ events: [FlightcoreEvent]) {
        for event in events where event.shouldNotify {
            let content = UNMutableNotificationContent()
            content.title = event.title
            content.body = event.body
            content.sound = .default
            content.threadIdentifier = event.flight
            content.interruptionLevel = event.isLanding() ? .timeSensitive : .active
            let id = "event.\(event.flight).\(event.kind).\(event.timeUnix)"
            center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil))

            if event.isLanding() { cancelReminder(flight: event.flight) }
            forwardToDiscord(event)
        }
    }

    private func forwardToDiscord(_ event: FlightcoreEvent) {
        let url = Keychain.get(.discordWebhook)
        guard !url.isEmpty else { return }
        let kind = event.kind, title = event.title, body = event.body
        Task.detached(priority: .utility) {
            _ = try? goCall { FlightcoreSendDiscord(url, kind, title, body, $0) }
        }
    }

    // MARK: ETA reminder

    /// Schedules (or moves) the "should have landed" reminder for a flight.
    func scheduleReminder(for status: FlightcoreStatus) {
        let flight = status.flight
        guard status.etaValid, !status.landed, status.arrivalUnix > 0 else {
            if status.landed { cancelReminder(flight: flight) }
            return
        }
        let fireAt = Date(timeIntervalSince1970: TimeInterval(status.arrivalUnix)) + Self.reminderMargin
        let delay = fireAt.timeIntervalSinceNow
        guard delay > 60 else { return }

        let content = UNMutableNotificationContent()
        content.title = "\(flight) should be landing about now"
        content.body = status.destCode.isEmpty
            ? "Estimated from the last position. Open the app to check."
            : "Estimated arrival at \(status.destCode). Open the app to confirm."
        content.sound = .default
        content.threadIdentifier = flight
        content.interruptionLevel = .timeSensitive
        let trigger = UNTimeIntervalNotificationTrigger(timeInterval: delay, repeats: false)
        center.add(UNNotificationRequest(identifier: reminderID(flight), content: content, trigger: trigger))
    }

    func cancelReminder(flight: String) {
        center.removePendingNotificationRequests(withIdentifiers: [reminderID(flight)])
    }

    private func reminderID(_ flight: String) -> String { "eta.\(flight)" }

    // MARK: Delegate

    /// Show alerts as banners while the app is open, too.
    func userNotificationCenter(_ center: UNUserNotificationCenter,
                                willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }
}
