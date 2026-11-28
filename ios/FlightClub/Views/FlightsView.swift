import SwiftUI
import Flightcore

/// Home: the flights being followed, with their countdowns.
struct FlightsView: View {
    @Environment(AppStore.self) private var store
    @State private var adding = false

    var body: some View {
        NavigationStack {
            Group {
                if store.flights.isEmpty {
                    ContentUnavailableView {
                        Label("No flights", systemImage: "airplane.departure")
                    } description: {
                        Text("Add the flight number from a ticket to follow it and get a notification when it lands.")
                    } actions: {
                        Button("Add flight") { adding = true }.buttonStyle(.borderedProminent)
                    }
                } else {
                    List {
                        ForEach(store.flights) { t in
                            NavigationLink(value: t.id) { FlightRow(tracked: t) }
                                .swipeActions(edge: .trailing) {
                                    Button(role: .destructive) { store.untrack(t) } label: {
                                        Label("Stop tracking", systemImage: "trash")
                                    }
                                }
                                .swipeActions(edge: .leading) {
                                    Button { Task { await store.refresh(t) } } label: {
                                        Label("Refresh", systemImage: "arrow.clockwise")
                                    }
                                    .tint(.blue)
                                }
                        }
                    }
                    .refreshable { await store.refreshAll() }
                }
            }
            .navigationTitle("Flights")
            .navigationDestination(for: ObjectIdentifier.self) { id in
                if let t = store.flights.first(where: { $0.id == id }) {
                    FlightDetailView(tracked: t)
                }
            }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button { adding = true } label: { Image(systemName: "plus") }
                        .accessibilityLabel("Add flight")
                }
            }
            .sheet(isPresented: $adding) { AddFlightView() }
        }
    }
}

struct FlightRow: View {
    let tracked: Tracked

    var body: some View {
        let s = tracked.status
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(s.flight).font(.headline)
                if !s.originCode.isEmpty || !s.destCode.isEmpty {
                    Text(routeText(s)).font(.subheadline).foregroundStyle(.secondary)
                }
                Spacer()
                PhaseBadge(status: s)
            }
            if s.etaValid && !s.landed {
                Text(s.countdown).font(.title3.monospacedDigit())
                    .foregroundStyle(countdownColor(s.countdownSec))
            }
            if s.hasProgress {
                ProgressView(value: s.progress)
                    .accessibilityLabel("Route progress")
                    .accessibilityValue("\(Int((s.progress * 100).rounded())) percent")
            }
        }
        .padding(.vertical, 4)
    }
}

func routeText(_ s: FlightcoreStatus) -> String {
    let from = s.originCode.isEmpty ? "?" : s.originCode
    let to = s.destCode.isEmpty ? "?" : s.destCode
    return "\(from) → \(to)"
}

func countdownColor(_ seconds: Int64) -> Color {
    switch seconds {
    case ..<0: .red
    case ..<(15 * 60): .orange
    default: .primary
    }
}

struct PhaseBadge: View {
    let status: FlightcoreStatus

    var body: some View {
        let (text, color): (String, Color) = switch status.phase {
        case "landed": (status.found && status.onGround ? "Landed" : "Probably landed", .green)
        case "air": ("Airborne", .blue)
        case "ground": ("On ground", .secondary)
        default:
            // Phase is unknown until the first live refresh; fall back to
            // what the last position says rather than a vague "Tracking".
            status.found ? (status.onGround ? ("On ground", .secondary) : ("Airborne", .blue))
                         : ("Not seen yet", .secondary)
        }
        Text(text)
            .font(.caption.weight(.semibold))
            .padding(.horizontal, 8).padding(.vertical, 3)
            .background(color.opacity(0.15), in: Capsule())
            .foregroundStyle(color)
    }
}
