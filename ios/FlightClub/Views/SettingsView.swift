import SwiftUI
import UserNotifications
import Flightcore

struct SettingsView: View {
    @Environment(AppStore.self) private var store
    @State private var clientID = Keychain.get(.openSkyClientID)
    @State private var clientSecret = Keychain.get(.openSkyClientSecret)
    @State private var webhook = Keychain.get(.discordWebhook)
    @State private var webhookMessage: String?
    @State private var webhookOK = false
    @State private var notifications: UNAuthorizationStatus = .notDetermined

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LabeledContent("Status", value: notificationText)
                    if notifications == .notDetermined {
                        Button("Allow notifications") {
                            Task { await Notifier.shared.requestPermission(); await loadStatus() }
                        }
                    } else if notifications == .denied {
                        Button("Open iOS Settings") {
                            if let url = URL(string: UIApplication.openSettingsURLString) {
                                UIApplication.shared.open(url)
                            }
                        }
                    }
                } header: {
                    Text("Notifications")
                } footer: {
                    Text("Landing alerts arrive immediately while the app is open, and from background refresh when iOS allows it. A reminder is also scheduled for shortly after the estimated arrival, which iOS always delivers.")
                }

                Section {
                    TextField("Webhook URL", text: $webhook, axis: .vertical)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .font(.callout.monospaced())
                    HStack {
                        Button("Save") { saveWebhook() }
                        Spacer()
                        Button("Send test") { Task { await testWebhook() } }
                            .disabled(webhook.isEmpty)
                    }
                    if let webhookMessage {
                        Text(webhookMessage).font(.caption).foregroundStyle(webhookOK ? .green : .red)
                    }
                } header: {
                    Text("Discord (optional)")
                } footer: {
                    Text("Every alert is also posted to this channel. Treat the URL like a password. Leave it empty to turn this off.")
                }

                Section {
                    TextField("Client ID", text: $clientID)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                    SecureField("Client secret", text: $clientSecret)
                    Button("Save credentials") {
                        store.setCredentials(id: clientID, secret: clientSecret)
                    }
                    LabeledContent("Mode", value: store.core.authenticated() ? "API client" : "Anonymous")
                    Text(store.creditsText).font(.caption).foregroundStyle(.secondary)
                } header: {
                    Text("OpenSky API")
                } footer: {
                    Text("Anonymous access allows about 400 credits a day. A free account at opensky-network.org raises that to 4000. Stored in the Keychain on this device only.")
                }

                Section("About") {
                    Text("Positions come from the OpenSky Network. The ETA is a straight-line estimate from the current position and speed: it ignores winds, routing and the approach, so it reads optimistic. A flight has to be airborne and in coverage to be found.")
                        .font(.callout).foregroundStyle(.secondary)
                }
            }
            .navigationTitle("Settings")
            .task { await loadStatus() }
        }
    }

    private var notificationText: String {
        switch notifications {
        case .authorized, .provisional, .ephemeral: "On"
        case .denied: "Off in iOS Settings"
        default: "Not set up"
        }
    }

    private func loadStatus() async {
        notifications = await Notifier.shared.authorizationStatus()
    }

    private func saveWebhook() {
        let url = webhook.trimmingCharacters(in: .whitespacesAndNewlines)
        if url.isEmpty {
            Keychain.set(.discordWebhook, "")
            webhookOK = true
            webhookMessage = "Discord turned off."
            return
        }
        do {
            _ = try goCall { FlightcoreValidateDiscordWebhook(url, $0) }
            Keychain.set(.discordWebhook, url)
            webhookOK = true
            webhookMessage = "Saved."
        } catch {
            webhookOK = false
            webhookMessage = error.localizedDescription
        }
    }

    private func testWebhook() async {
        let url = webhook.trimmingCharacters(in: .whitespacesAndNewlines)
        webhookMessage = "Sending…"
        do {
            _ = try await Task.detached {
                try goCall { FlightcoreSendDiscord(url, "landing", "Test from FlightClub", "If this reached your phone, landing alerts will too.", $0) }
            }.value
            webhookOK = true
            webhookMessage = "Sent. Check Discord."
        } catch {
            webhookOK = false
            webhookMessage = error.localizedDescription
        }
    }
}
