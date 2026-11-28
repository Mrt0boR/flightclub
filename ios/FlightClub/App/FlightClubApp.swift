import SwiftUI
import BackgroundTasks

@main
struct FlightClubApp: App {
    @Environment(\.scenePhase) private var scenePhase
    private let store = AppStore.shared

    init() {
        Notifier.shared.configure()
        // Must be registered before launch finishes.
        BGTaskScheduler.shared.register(forTaskWithIdentifier: AppStore.refreshTaskID, using: .main) { task in
            guard let task = task as? BGAppRefreshTask else { return }
            MainActor.assumeIsolated { AppStore.shared.runBackgroundRefresh(task) }
        }
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(store)
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .active:
                store.startClock()
            case .background:
                store.stopClock()
                store.scheduleBackgroundRefresh()
            default:
                break
            }
        }
    }
}
