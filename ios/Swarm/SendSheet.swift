import Network
import SwiftUI

/// A Swarm or CanalPeer TV on the LAN, as it advertises itself (_canalpeer._tcp). DLNA
/// TVs are Android's only: finding them takes multicast, which iOS gives only
/// to apps Apple approved for it.
struct TV: Identifiable {
    let name: String
    let endpoint: NWEndpoint
    var id: String { name }
}

private final class TVFinder: ObservableObject {
    @Published var tvs: [TV] = []
    /// iOS refused the search: Local Network is off for the app.
    @Published var denied = false
    /// A while has passed with nothing found: searching on says nothing more.
    @Published var gaveUp = false
    private var browser: NWBrowser?
    private var timeout: DispatchWorkItem?

    func start() {
        denied = false
        gaveUp = false
        let b = NWBrowser(for: .bonjour(type: "_canalpeer._tcp", domain: nil), using: .tcp)
        b.browseResultsChangedHandler = { [weak self] results, _ in
            self?.tvs = results.compactMap { r in
                guard case let .service(name, _, _, _) = r.endpoint else { return nil }
                return TV(name: name, endpoint: r.endpoint)
            }.sorted { $0.name.lowercased() < $1.name.lowercased() }
        }
        b.stateUpdateHandler = { [weak self] state in
            // Local Network denied: the browser waits forever with this error.
            if case let .waiting(err) = state, case let .dns(code) = err, code == DNSServiceErrorType(kDNSServiceErr_PolicyDenied) {
                self?.denied = true
            } else if case .ready = state {
                self?.denied = false
            }
        }
        b.start(queue: .main)
        browser = b
        let w = DispatchWorkItem { [weak self] in self?.gaveUp = true }
        DispatchQueue.main.asyncAfter(deadline: .now() + 8, execute: w)
        timeout = w
    }

    func stop() {
        browser?.cancel()
        browser = nil
        timeout?.cancel()
    }
}

/// POSTs to the TV's receiver; true on 200. A plain connection, as Android's:
/// the receiver listens on IPv4 only, and the system's HTTP refuses cleartext.
func post(_ tv: TV, _ path: String, _ body: String = "") async -> Bool {
    await withCheckedContinuation { done in
        let params = NWParameters.tcp
        (params.defaultProtocolStack.internetProtocol as? NWProtocolIP.Options)?.version = .v4
        let c = NWConnection(to: tv.endpoint, using: params)
        var finished = false // every callback runs on the main queue
        func finish(_ ok: Bool) {
            guard !finished else { return }
            finished = true
            c.cancel()
            done.resume(returning: ok)
        }
        c.stateUpdateHandler = { state in
            switch state {
            case .ready:
                let b = Data(body.utf8)
                let head = "POST \(path) HTTP/1.0\r\nHost: canalpeer\r\nContent-Type: application/json\r\nContent-Length: \(b.count)\r\n\r\n"
                c.send(content: Data(head.utf8) + b, completion: .contentProcessed { _ in })
                c.receive(minimumIncompleteLength: 12, maximumLength: 512) { data, _, _, _ in
                    let status = data.flatMap { String(data: $0, encoding: .utf8) }?.split(separator: " ").dropFirst().first
                    finish(status == "200") // "HTTP/1.0 200 OK"
                }
            case .failed: finish(false)
            default: break
            }
        }
        c.start(queue: .main)
        DispatchQueue.main.asyncAfter(deadline: .now() + 4) { finish(false) }
    }
}

/// Send to TV: looks for Swarm and CanalPeer TVs while open; one that took the channel goes to sent.
struct SendSheet: View {
    let id: String
    let sent: (TV) -> Void
    @StateObject private var finder = TVFinder()
    @State private var busy = false
    @State private var failed: String?
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.bg.ignoresSafeArea()
            ScrollView { // large text does not fit half a screen
            VStack(alignment: .leading, spacing: 12) {
                Text(t("send_to_tv")).font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink)
                    .padding(.bottom, 8)
                if finder.denied {
                    Text(t("send_denied")).font(.outfit(.body)).foregroundStyle(Color.err)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(t("update_open_settings")) {
                        if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) }
                    }
                    .font(.outfit(.body, .semibold)).foregroundStyle(Color.accent)
                } else if finder.tvs.isEmpty {
                    Text(t(finder.gaveUp ? "send_none" : "send_searching")).font(.outfit(.body)).foregroundStyle(Color.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                ForEach(finder.tvs) { tv in
                    Button {
                        busy = true
                        failed = nil
                        Task {
                            let ok = await post(tv, "/play", "{\"id\":\"\(id)\"}")
                            busy = false
                            if ok { sent(tv) } else { failed = tv.name }
                        }
                    } label: {
                        HStack {
                            Text(tv.name).font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
                            Spacer()
                            Text(t("send_kind_canalpeer")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                        }
                        .padding(.horizontal, 14).frame(minHeight: 56)
                        .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
                    }
                    .disabled(busy)
                }
                if let failed {
                    Text(t("send_failed", failed)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                }
                // Any TV with AirPlay: iOS mirrors to it, and the player puts only the video there (TVScreen).
                Rectangle().fill(Color.line).frame(height: 1).padding(.vertical, 8)
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "airplayvideo").font(.system(size: 22)).foregroundStyle(Color.accent)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(t("airplay_title")).font(.outfit(.body, .semibold)).foregroundStyle(Color.text)
                        Text(t("airplay_how")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .presentationDetents([.medium, .large])
        .onAppear { finder.start() }
        .onDisappear { finder.stop() }
        // Back from Settings, maybe with Local Network on: a refused search does not try again by itself.
        .onChange(of: scenePhase) { phase in
            guard phase == .active, finder.denied else { return }
            finder.stop()
            finder.start()
        }
    }
}

/// The phone after sending the channel to a TV: which TV, and Stop. Closing
/// leaves the TV playing.
struct PlayingOn: View {
    let tv: TV
    let close: () -> Void
    @State private var busy = false
    @State private var failed = false

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            VStack(spacing: 20) {
                Image(systemName: "tv").font(.system(size: 44)).foregroundStyle(Color.accent).accessibilityHidden(true)
                Text(t("playing_on", tv.name)).font(.outfit(.title3)).foregroundStyle(Color.text)
                    .multilineTextAlignment(.center)
                Button(t("send_stop")) {
                    busy = true
                    failed = false
                    Task {
                        let ok = await post(tv, "/stop")
                        busy = false
                        if ok { close() } else { failed = true }
                    }
                }
                .buttonStyle(AccentButton()).disabled(busy)
                if failed {
                    Text(t("send_failed", tv.name)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                }
            }
            .frame(maxWidth: 420).padding(24)
        }
        .overlay(alignment: .topLeading) {
            Button(action: close) {
                Image(systemName: "xmark").font(.system(size: 24)).frame(width: 56, height: 56)
            }
            // Closes this screen only: the TV plays on (Stop is the button above).
            .foregroundStyle(Color.ink).padding(.horizontal).accessibilityLabel(t("close"))
        }
        .onTapGesture {} // the player's tap-for-controls stays under this screen
    }
}
