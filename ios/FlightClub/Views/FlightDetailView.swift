import SwiftUI
import Flightcore

/// One flight: countdown and progress first, aircraft data below.
struct FlightDetailView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let tracked: Tracked
    @State private var editingRoute = false

    var body: some View {
        let s = tracked.status
        List {
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text(routeText(s)).font(.title2.weight(.semibold))
                        Spacer()
                        PhaseBadge(status: s)
                    }
                    arrival(s)
                    if s.hasProgress {
                        ProgressView(value: s.progress)
                            .accessibilityLabel("Route progress")
                            .accessibilityValue(progressCaption(s))
                        Text(progressCaption(s)).font(.caption).foregroundStyle(.secondary)
                    }
                }
                .padding(.vertical, 6)
            }

            if let error = tracked.lastError {
                Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.orange) }
            }

            Section("Aircraft") {
                if s.found {
                    LabeledContent("Callsign", value: s.callsign)
                    LabeledContent("Altitude", value: s.onGround ? "On the ground" : "\(Int(s.altitudeFt)) ft")
                    LabeledContent("Ground speed", value: "\(Int(s.speedKts)) kts")
                    if abs(s.climbFPM) > 100 {
                        LabeledContent("Vertical", value: "\(s.climbFPM > 0 ? "+" : "")\(Int(s.climbFPM)) fpm")
                    }
                    if s.distanceNM > 0 {
                        LabeledContent("To \(s.destCode)", value: "\(Int(s.distanceNM)) nm \(s.compass)")
                    }
                    LabeledContent("Data age", value: ageText(s))
                } else {
                    Text("No position yet.").foregroundStyle(.secondary)
                }
            }

            Section {
                Toggle("Auto-refresh", isOn: Binding(
                    get: { tracked.autoRefresh },
                    set: { store.setAutoRefresh(tracked, $0) }))
                Toggle("Refresh faster near arrival", isOn: Binding(
                    get: { tracked.progressive },
                    set: { store.setProgressive(tracked, $0) }))
                if tracked.autoRefresh && !s.done {
                    LabeledContent("Next refresh") {
                        Text(tracked.nextRefresh, style: .relative)
                    }
                }
            } footer: {
                Text("\(store.creditsText). Faster refresh near arrival costs more credits.")
            }

            if !tracked.log.isEmpty {
                Section("Events") {
                    ForEach(tracked.log) { line in
                        HStack(alignment: .top) {
                            Text(line.at, style: .time).font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                            Text(line.text).font(.callout)
                        }
                    }
                }
            }

            Section {
                Button("Change route") { editingRoute = true }
                Button("Stop tracking", role: .destructive) {
                    store.untrack(tracked)
                    dismiss()
                }
            }
        }
        .navigationTitle(s.flight)
        .refreshable { await store.refresh(tracked) }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                if tracked.refreshing {
                    ProgressView()
                } else {
                    Button { Task { await store.refresh(tracked) } } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .accessibilityLabel("Refresh now")
                }
            }
        }
        .sheet(isPresented: $editingRoute) { RouteEditor(tracked: tracked) }
    }

    @ViewBuilder
    private func arrival(_ s: FlightcoreStatus) -> some View {
        if s.landed {
            Text(s.onGround ? "Landed" : "Probably landed")
                .font(.largeTitle.weight(.bold)).foregroundStyle(.green)
        } else if s.etaValid {
            Text(s.countdown)
                .font(.system(.largeTitle, design: .rounded, weight: .bold).monospacedDigit())
                .foregroundStyle(countdownColor(s.countdownSec))
            let arrival = Date(timeIntervalSince1970: TimeInterval(s.arrivalUnix))
            HStack(spacing: 6) {
                Text("ETA \(arrival.formatted(date: .omitted, time: .shortened))")
                Text("[\(s.etaQuality)]").foregroundStyle(.secondary)
            }
            .font(.subheadline)
            Text(s.etaReason).font(.caption).foregroundStyle(.secondary)
        } else {
            Text(s.etaReason.isEmpty ? "No estimate yet" : s.etaReason)
                .font(.subheadline).foregroundStyle(.secondary)
        }
    }

    private func progressCaption(_ s: FlightcoreStatus) -> String {
        let pct = Int((s.progress * 100).rounded())
        return s.progressRoute
            ? "\(Int(s.flownNM)) of \(Int(s.totalNM)) nm · \(pct)%"
            : "\(pct)% since tracking began (set an origin for route progress)"
    }

    private func ageText(_ s: FlightcoreStatus) -> String {
        let m = s.dataAgeSec / 60
        let text = m < 1 ? "under a minute" : "\(m) min"
        return s.fromCache ? "\(text) (saved)" : text
    }
}

struct RouteEditor: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let tracked: Tracked
    @State private var origin: FlightcoreAirport?
    @State private var dest: FlightcoreAirport?
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                AirportField(title: "From (optional)", selection: $origin)
                AirportField(title: "To", selection: $dest)
                if let error { Text(error).foregroundStyle(.red) }
            }
            .navigationTitle("Route")
            .navigationBarTitleDisplayMode(.inline)
            .onAppear {
                let s = tracked.status
                origin = s.originCode.isEmpty ? nil : try? goCall { FlightcoreLookupAirport(s.originCode, $0) }
                dest = s.destCode.isEmpty ? nil : try? goCall { FlightcoreLookupAirport(s.destCode, $0) }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        do {
                            try store.setRoute(tracked, origin: origin?.code ?? "", dest: dest?.code ?? "")
                            dismiss()
                        } catch { self.error = error.localizedDescription }
                    }
                    .disabled(dest == nil)
                }
            }
        }
    }
}
