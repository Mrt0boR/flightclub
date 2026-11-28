import SwiftUI
import Flightcore

/// Past searches. Nothing here is being followed: it is a shortcut for
/// tracking the same flight number again (a regular commute, a return leg).
struct HistoryView: View {
    @Environment(AppStore.self) private var store
    @State private var confirmClear = false
    @State private var opening: Int?
    @State private var error: String?

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Section { Text(error).foregroundStyle(.red) }
                }
                if !store.recents.isEmpty {
                    Section {
                        ForEach(Array(store.recents.enumerated()), id: \.offset) { index, r in
                            row(index, r)
                        }
                    } footer: {
                        Text("Your last five searches. Tracking one again looks it up live, so it has to be airborne.")
                    }
                }
            }
            .overlay {
                if store.recents.isEmpty {
                    ContentUnavailableView("No history yet", systemImage: "clock",
                                           description: Text("Flights you search for appear here, so you can track them again."))
                }
            }
            .navigationTitle("History")
            .toolbar {
                if !store.recents.isEmpty {
                    Button("Clear", role: .destructive) { confirmClear = true }
                }
            }
            .confirmationDialog("Clear search history?", isPresented: $confirmClear, titleVisibility: .visible) {
                Button("Clear history", role: .destructive) { store.clearRecents() }
            } message: {
                Text("Flights you are tracking are not affected.")
            }
        }
    }

    @ViewBuilder
    private func row(_ index: Int, _ r: FlightcoreRecent) -> some View {
        let tracked = store.isTracked(r.flight)
        HStack {
            VStack(alignment: .leading, spacing: 2) {
                Text(r.flight).font(.headline)
                Text(routeLine(r)).font(.subheadline).foregroundStyle(.secondary)
                Text(lastSearched(r)).font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            if opening == index {
                ProgressView()
            } else if tracked {
                Button("View") { store.tab = .flights }
                    .buttonStyle(.bordered)
            } else {
                Button("Track") { Task { await track(index) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(opening != nil)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func track(_ index: Int) async {
        opening = index
        defer { opening = nil }
        error = nil
        do { try await store.trackRecent(at: index) } catch { self.error = error.localizedDescription }
    }

    private func routeLine(_ r: FlightcoreRecent) -> String {
        switch (r.origin.isEmpty, r.dest.isEmpty) {
        case (false, false): "\(r.origin) → \(r.dest)"
        case (true, false): "to \(r.dest)"
        default: "no route set"
        }
    }

    private func lastSearched(_ r: FlightcoreRecent) -> String {
        guard r.lastUsed > 0 else { return "" }
        let date = Date(timeIntervalSince1970: TimeInterval(r.lastUsed))
        return "Searched " + date.formatted(.relative(presentation: .named))
    }
}
