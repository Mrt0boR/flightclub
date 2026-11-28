import SwiftUI

enum AppTab: Hashable { case history, flights, settings }

struct RootView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        @Bindable var store = store
        TabView(selection: $store.tab) {
            HistoryView()
                .tabItem { Label("History", systemImage: "clock.arrow.circlepath") }
                .tag(AppTab.history)
            FlightsView()
                .tabItem { Label("Flights", systemImage: "airplane") }
                .tag(AppTab.flights)
            SettingsView()
                .tabItem { Label("Settings", systemImage: "gearshape") }
                .tag(AppTab.settings)
        }
    }
}
