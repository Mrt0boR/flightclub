import SwiftUI
import Flightcore

/// Flight number, then origin (optional) and destination, then track.
struct AddFlightView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var number = ""
    @State private var found: FlightcoreFlight?
    @State private var origin: FlightcoreAirport?
    @State private var dest: FlightcoreAirport?
    @State private var searching = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Flight number, e.g. BA117", text: $number)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                        .submitLabel(.search)
                        .onSubmit { Task { await search() } }
                        .disabled(found != nil)
                    if found == nil {
                        Button {
                            Task { await search() }
                        } label: {
                            if searching {
                                HStack { ProgressView(); Text("Searching the sky…") }
                            } else {
                                Text("Find flight")
                            }
                        }
                        .disabled(number.trimmingCharacters(in: .whitespaces).isEmpty || searching)
                    }
                } footer: {
                    Text("The flight has to be airborne and in ADS-B coverage to be found. A search downloads the whole live feed, so it uses mobile data.")
                }

                if let error {
                    Section { Text(error).foregroundStyle(.red) }
                }

                if let found, let status = found.status() {
                    Section("Found") {
                        LabeledContent("Callsign", value: status.callsign)
                        LabeledContent("Status", value: status.onGround ? "On the ground" : "Airborne")
                    }
                    Section {
                        AirportField(title: "From (optional)", selection: $origin)
                        AirportField(title: "To", selection: $dest)
                    } header: {
                        Text("Route")
                    } footer: {
                        Text("OpenSky does not know where a flight is going, so the destination is needed for the ETA and the landing alert. The origin enables the route progress bar.")
                    }
                }
            }
            .navigationTitle("Add flight")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Track") { track() }.disabled(found == nil || dest == nil)
                }
            }
        }
    }

    private func search() async {
        let input = number.trimmingCharacters(in: .whitespaces)
        guard !input.isEmpty, !searching else { return }
        error = nil
        do {
            _ = try goCall { FlightcoreNormalizeFlight(input, $0) } // cheap check before the download
        } catch {
            self.error = error.localizedDescription
            return
        }
        searching = true
        defer { searching = false }
        do {
            found = try await store.find(input)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func track() {
        guard let found, let dest else { return }
        do {
            try found.setOrigin(origin?.code ?? "")
            try found.setDest(dest.code)
            store.track(found)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

/// A search-as-you-type airport picker over the embedded airport table.
struct AirportField: View {
    let title: String
    @Binding var selection: FlightcoreAirport?
    @State private var query = ""

    var body: some View {
        if let selection {
            HStack {
                VStack(alignment: .leading) {
                    Text(title).font(.caption).foregroundStyle(.secondary)
                    Text(selection.label)
                }
                Spacer()
                Button("Change") { self.selection = nil; query = "" }.font(.callout)
            }
        } else {
            TextField(title, text: $query)
                .textInputAutocapitalization(.characters)
                .autocorrectionDisabled()
            ForEach(Airports.search(query, limit: 6), id: \.code) { airport in
                Button {
                    selection = airport
                } label: {
                    VStack(alignment: .leading) {
                        Text(airport.code).font(.headline)
                        Text(airport.label).font(.caption).foregroundStyle(.secondary)
                    }
                }
                .tint(.primary)
            }
        }
    }
}
