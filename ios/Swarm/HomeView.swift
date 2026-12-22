import Mobile
import Network
import SwiftUI
import UniformTypeIdentifiers

/// The app: its tabs, the player over them, and links opened from elsewhere.
struct RootView: View {
    @StateObject private var app = AppModel()
    @State private var tab = Tab.lists
    @State private var notes: Notes?
    @StateObject private var updates = UpdateCheck()
    @Environment(\.scenePhase) private var phase

    enum Tab { case lists, watch, settings }

    var body: some View {
        TabView(selection: $tab) {
            // The notice takes its own room under the lists, where most viewers stay.
            VStack(spacing: 0) {
                ListsView()
                if let update = updates.found {
                    UpdateBanner(update: update).padding(.horizontal, 16).padding(.vertical, 8)
                }
            }
            .background(Color.bg.ignoresSafeArea())
            .tabItem { Label(t("lists_tab"), systemImage: "list.bullet.rectangle") }
            .tag(Tab.lists)
            HomeView()
                .tabItem { Label(t("watch_tab"), systemImage: "play.circle") }
                .tag(Tab.watch)
            SettingsTab()
                .tabItem { Label(t("settings"), systemImage: "gearshape") }
                .tag(Tab.settings)
        }
        .tint(.accent)
        .toolbarBackground(Color.panel, for: .tabBar)
        .toolbarBackground(.visible, for: .tabBar)
        .toolbarColorScheme(.dark, for: .tabBar)
        .environmentObject(app)
        .environmentObject(updates)
        .overlay(alignment: .bottom) {
            if let toast = app.toast {
                Text(toast).font(.outfit(.callout)).foregroundStyle(Color.text).multilineTextAlignment(.center)
                    .padding(.horizontal, 16).padding(.vertical, 10)
                    .background(Color.panel, in: Capsule())
                    .overlay(Capsule().stroke(Color.line, lineWidth: 1))
                    .padding(.horizontal, 24).padding(.bottom, 72)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                    .allowsHitTesting(false)
            }
        }
        .animation(.easeInOut(duration: 0.2), value: app.toast)
        .fullScreenCover(item: Binding(get: { app.playing.map(Channel.init) }, set: { app.playing = $0?.id })) { ch in
            PlayerScreen(id: ch.id).environmentObject(app)
        }
        .onOpenURL { url in
            if let id = normalize(url.absoluteString) { Task { await play(id) } }
        }
        .sheet(item: $notes) { WhatsNewSheet(notes: $0) }
        // Without lists yet, the tab to paste a link in comes first.
        .onAppear { if app.lists.isEmpty { tab = .watch } }
        .task { if app.playing == nil { notes = notesToShow() } } // else at the next start
        .task(id: phase) {
            if phase != .active { return }
            app.start()
            await updates.watch()
        }
    }

    /// Plays a link's channel. The player cannot open over a sheet (a list's, the
    /// share sheet, the notes), so whatever is up closes first.
    @MainActor private func play(_ id: String) async {
        // The player may be on another channel than the one it opened with: it decides.
        if app.playing != nil { return app.links.send(id) }
        notes = nil // it may be about to show
        let root = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            .first { $0.session.role == .windowApplication }?.keyWindow?.rootViewController
        // Again while it is there: one still opening ignores the first call.
        for _ in 0..<20 where root?.presentedViewController != nil {
            root?.dismiss(animated: false)
            try? await Task.sleep(nanoseconds: 100_000_000)
        }
        app.playing = id
    }
}

/// The Watch tab, as Android's launcher: paste an id when there is no link to
/// tap, or pick one of the channels this device played.
struct HomeView: View {
    @EnvironmentObject private var app: AppModel
    @EnvironmentObject private var updates: UpdateCheck
    @State private var input = ""
    @State private var bad = false
    @State private var recent: [Recent] = []
    @FocusState private var focused: Bool

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            ScrollView {
                VStack(spacing: 0) {
                    Image("Mark").resizable().frame(width: 88, height: 88).accessibilityHidden(true)
                        .padding(.top, 32)
                    Wordmark().padding(.bottom, 8)
                    Text(t("tagline")).font(.outfit(.subheadline)).foregroundStyle(Color.muted)
                        .padding(.bottom, 32)
                    VStack(spacing: 12) {
                        form
                        if let update = updates.found { UpdateBanner(update: update) }
                        if !recent.isEmpty { recentList }
                        VersionLine().padding(.top, 20)
                    }
                    .frame(maxWidth: 520)
                }
                .padding(24)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .onTapGesture { focused = false }
        // The player may have just added a channel to the list.
        .onChange(of: app.playing) { if $0 == nil { recent = recents() } }
        .task { recent = recents() }
    }

    @ViewBuilder private var form: some View {
        HStack(spacing: 8) {
            TextField("", text: $input, prompt: Text(t("input_hint")).foregroundColor(.muted))
                .font(.outfit(.body))
                .foregroundStyle(Color.text)
                .tint(.accent)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .submitLabel(.go)
                .focused($focused)
                .onSubmit(watch)
                .onChange(of: input) { _ in bad = false }
            if input.isEmpty {
                // The system's paste button: iOS asks no "Allow Paste" for it.
                PasteButton(payloadType: String.self) { got in
                    input = got.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                }
                .labelStyle(.iconOnly)
                .buttonBorderShape(.roundedRectangle(radius: 8))
                .tint(Color.tile)
                .padding(.trailing, 6)
            }
        }
        .padding(.leading, 14)
        .frame(minHeight: 48)
        .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8)
            .stroke(bad ? Color.err : focused ? Color.accent : Color.line, lineWidth: 1))
        if bad {
            Text(t("err_bad_input")).font(.outfit(.footnote)).foregroundStyle(Color.err)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        Button(t("watch"), action: watch).buttonStyle(AccentButton())
    }

    // The channels this device played, under Watch. A long press offers to
    // save one to a list, star it or copy its link.
    @ViewBuilder private var recentList: some View {
        Text(t("recent")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 20)
        ForEach(recent) { e in
            let ch = ListChannel(id: e.id, name: e.name)
            HStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(ch.title).font(.outfit(.body)).foregroundStyle(Color.text).lineLimit(1)
                    Text(agoText(e.at) + " · " + shortId(e.id))
                        .font(.outfit(.footnote)).foregroundStyle(Color.muted).lineLimit(1)
                }
                Spacer(minLength: 8)
                Button { Task { await app.toggleFav(ch) } } label: {
                    Image(systemName: app.isFav(e.id) ? "star.fill" : "star").frame(width: 44, height: 56)
                }
                .foregroundStyle(app.isFav(e.id) ? Color.accent : Color.muted)
                .accessibilityLabel(t(app.isFav(e.id) ? "fav_remove" : "fav_add"))
                Button {
                    MobileForget(dataDir, e.id)
                    recent = recents()
                } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 56)
                }
                .foregroundStyle(Color.muted)
                .accessibilityLabel(t("recent_remove"))
            }
            .padding(.leading, 14)
            .frame(minHeight: 56)
            .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
            .contentShape(Rectangle())
            .onTapGesture { app.playing = e.id }
            .contextMenu {
                ForEach(app.lists) { l in
                    if !l.isFav {
                        Button { Task { await app.add(ch, to: l) } } label: {
                            Label(t("save_to", l.name), systemImage: "plus")
                        }
                    }
                }
                Button {
                    UIPasteboard.general.string = aceLink(e.id)
                    app.say(t("recent_copied"))
                } label: { Label(t("copy_link"), systemImage: "link") }
            }
            .accessibilityAddTraits(.isButton)
        }
    }

    private func watch() {
        guard let id = normalize(input) else { bad = true; return }
        bad = false
        focused = false
        app.playing = id
    }
}

/// The Settings tab: the choices, the backup of the lists, updates, and what this app is.
struct SettingsTab: View {
    @EnvironmentObject private var app: AppModel
    @EnvironmentObject private var updates: UpdateCheck
    @State private var exported: ShareFile?
    @State private var picking = false
    @State private var backupNote: String?
    @State private var updateNote: String?
    @State private var checking = false

    var body: some View {
        ZStack(alignment: .top) {
            Color.bg.ignoresSafeArea()
            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    SettingsView(inUse: MobileVpnInUse()) { MobileSetVpn($0, dataDir) }
                    backup.padding(.horizontal, 24)
                    update.padding(.horizontal, 24)
                    VStack(alignment: .leading, spacing: 8) {
                        Text(t("about")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
                        Text(t("about_text")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                        VersionLine()
                        Link(destination: repoURL) {
                            Label(t("source_code"), systemImage: "chevron.left.forwardslash.chevron.right")
                                .font(.outfit(.footnote, .semibold))
                        }
                        .tint(Color.accent)
                    }
                    .padding(.horizontal, 24)
                }
                .frame(maxWidth: 560, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
        }
        .sheet(item: $exported, onDismiss: clearShared) { ShareSheet(items: [$0.url]) }
        .fileImporter(isPresented: $picking, allowedContentTypes: [.json, .plainText, .data]) { result in
            guard case let .success(url) = result else { return }
            Task {
                // Read off the main thread, with a cap: picking a video by mistake
                // would otherwise freeze the app, then have iOS close it.
                switch await readPicked(url, max: 20 << 20) {
                case .unreadable: backupNote = t("file_unreadable")
                case .tooBig: backupNote = t("backup_bad")
                case let .text(text, _): backupNote = await app.restoreBackup(text) // the core judges it
                }
            }
        }
    }

    // Asked now, besides the look the app takes by itself.
    private var update: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(t("updates")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
            if let found = updates.found {
                UpdateBanner(update: found)
            } else {
                Button {
                    updateNote = t("updates_checking")
                    checking = true
                    Task {
                        let reached = await updates.check()
                        checking = false
                        updateNote = reached ? t("updates_latest", appVersion) : t("updates_offline")
                    }
                } label: { Label(t("updates_check"), systemImage: "arrow.clockwise") }
                    .buttonStyle(AccentButton())
                    .disabled(checking)
                Text(updateNote ?? t("updates_help")).font(.outfit(.footnote))
                    .foregroundStyle(updateNote == nil ? Color.muted : Color.accent)
            }
        }
    }

    // Every list in one file, to take them to another device (or back).
    private var backup: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(t("backup_title")).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
            HStack(spacing: 12) {
                Button {
                    Task {
                        if let url = await app.exportBackup() { exported = ShareFile(url: url) } else { backupNote = t("backup_failed") }
                    }
                } label: { Label(t("backup_export"), systemImage: "square.and.arrow.up") }
                    .buttonStyle(AccentButton())
                Button { picking = true } label: { Label(t("backup_import"), systemImage: "square.and.arrow.down") }
                    .buttonStyle(AccentButton())
            }
            Text(backupNote ?? t("backup_help")).font(.outfit(.footnote))
                .foregroundStyle(backupNote == nil ? Color.muted : Color.accent)
        }
    }
}

struct ShareFile: Identifiable {
    let url: URL
    var id: URL { url }
}

/// One channel this device played, as the core lists them (MobileHistory).
struct Recent: Decodable, Identifiable {
    let id: String
    let name: String
    let at: Int64
}

func recents() -> [Recent] {
    (try? JSONDecoder().decode([Recent].self, from: Data(MobileHistory(dataDir).utf8))) ?? []
}

/// How long ago a channel played. A clock moved back lands on "just now" too.
func agoText(_ at: Int64, now: Int64 = Int64(Date().timeIntervalSince1970)) -> String {
    let d = now - at
    switch d {
    case ..<60: return t("recent_now")
    case ..<3_600: return t("recent_minutes", d / 60)
    case ..<86_400: return t("recent_hours", d / 3_600)
    case ..<172_800: return t("recent_yesterday")
    default: return t("recent_days", d / 86_400)
    }
}

/// An unnamed channel is told apart by its id's ends.
func shortId(_ id: String) -> String {
    id.count <= 8 ? id : String(id.prefix(4)) + "…" + id.suffix(4)
}

/// The settings, in the launcher and over the player: the VPN, sharing and
/// statistics, as on Android. Its other two stay there: the decoder is Android's
/// own, and iOS stops an app that would serve the others from behind. inUse: this app goes through
/// WARP as the screen opens; it then follows the core, as the tunnel comes and goes.
struct SettingsView: View {
    let inUse: Bool
    let onVpn: (String) -> Void
    @AppStorage(vpnModeKey) private var mode = "auto"
    @AppStorage(uploadModeKey) private var upload = "normal"
    @AppStorage(statsKey) private var stats = true
    @State private var inUseNow: Bool?

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.bg.ignoresSafeArea()
            ScrollView { // large text does not fit half a screen
            VStack(alignment: .leading, spacing: 12) {
                Text(t("settings")).font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink)
                    .padding(.bottom, 8)
                Choice(title: t("vpn"), options: [("auto", t("vpn_auto")), ("on", t("vpn_on")), ("off", t("vpn_off"))],
                       help: t("vpn_\(mode)_help"), selection: $mode)
                if inUseNow ?? inUse {
                    Text(t("vpn_in_use")).font(.outfit(.footnote)).foregroundStyle(Color.accent)
                }
                Choice(title: t("sharing"),
                       options: [("normal", t("sharing_normal")), ("limited", t("sharing_limited")), ("off", t("sharing_off"))],
                       help: t("sharing_\(upload)_help"), selection: $upload)
                    .padding(.top, 20)
                Choice(title: t("stats"), options: [(true, t("stats_on")), (false, t("stats_off"))],
                       help: t(stats ? "stats_on_help" : "stats_off_help"), selection: $stats)
                    .padding(.top, 20)
            }
            .padding(24)
            }
        }
        .onChange(of: mode) {
            onVpn($0)
            inUseNow = MobileVpnInUse()
        }
        .onChange(of: upload) { _ in applySharing() }
        .onChange(of: stats) { _ in applySharing() }
        .task {
            while !Task.isCancelled {
                inUseNow = MobileVpnInUse()
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        }
        .presentationDetents([.medium, .large])
    }
}

/// One setting: its title, the options side by side, and what the chosen one does.
struct Choice<Value: Hashable>: View {
    let title: String
    let options: [(value: Value, label: String)]
    let help: String
    @Binding var selection: Value

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title).font(.outfit(.subheadline, .semibold)).foregroundStyle(Color.muted)
            Picker(title, selection: $selection) {
                ForEach(options, id: \.value) { Text($0.label).tag($0.value) }
            }
            .pickerStyle(.segmented)
            Text(help).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// What changed in this version, once after each update and never on a
/// fresh install; nil for nothing to show.
func notesToShow() -> Notes? {
    let seen = UserDefaults.standard.string(forKey: "notes_seen")
    UserDefaults.standard.set(appVersion, forKey: "notes_seen")
    guard let seen, seen != appVersion else { return nil }
    let n = Notes.current()
    return n.items.isEmpty ? nil : n
}

/// A version's notes, each split into a short title and the rest.
struct Notes: Identifiable {
    struct Item: Identifiable {
        let id: Int
        let title: String?
        let text: String
        let icon: String
    }

    let id = UUID()
    let items: [Item]

    /// This version's notes, from the core's changelog.
    static func current() -> Notes {
        let lang = Bundle.main.preferredLocalizations.first == "es" ? "es" : "en"
        let lines = MobileNotes(appVersion, lang).split(separator: "\n").map(String.init)
        return Notes(items: lines.enumerated().map { item($1, $0) })
    }

    /// "iPhone: AirPlay. Send a channel…" shows as "AirPlay" over "Send a
    /// channel…": the platform goes (these are this platform's notes), and a
    /// short first sentence becomes the title.
    static func item(_ line: String, _ i: Int) -> Item {
        var s = line
        for p in ["iPhone: ", "iOS: "] where s.hasPrefix(p) { s = String(s.dropFirst(p.count)) }
        var title: String?
        if let dot = s.range(of: ". "), s.distance(from: s.startIndex, to: dot.lowerBound) <= 40 {
            title = String(s[..<dot.lowerBound])
            s = String(s[dot.upperBound...])
        }
        title = title.map { $0.prefix(1).uppercased() + $0.dropFirst() }
        s = s.prefix(1).uppercased() + s.dropFirst()
        return Item(id: i, title: title, text: s, icon: icon((title ?? "") + " " + s))
    }

    /// A symbol for what a note is about, from its words.
    private static func icon(_ s: String) -> String {
        let l = s.lowercased()
        let kinds: [([String], String)] = [
            (["airplay"], "airplayvideo"),
            (["imagen dentro", "picture in picture"], "pip"),
            (["primera", "first"], "sparkles"),
            (["lista", "list"], "list.bullet.rectangle"),
            (["guía", "guide"], "calendar"),
            (["versión", "version", "notas", "notes"], "info.circle"),
            (["actualizaci", "update", "release"], "arrow.down.circle"),
            (["vpn", "warp"], "lock.shield"),
            (["tele", " tv", "chromecast"], "tv"),
        ]
        return kinds.first { $0.0.contains(where: l.contains) }?.1 ?? "checkmark.circle"
    }
}

/// What's new, in Swarm's look: a title, the notes as rows, and one button.
struct WhatsNewSheet: View {
    let notes: Notes
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 24) {
                VStack(alignment: .leading, spacing: 6) {
                    Image("Mark").resizable().frame(width: 52, height: 52).accessibilityHidden(true)
                        .padding(.bottom, 6)
                    Text(t("whats_new_title")).font(.outfit(.largeTitle, .bold)).foregroundStyle(Color.ink)
                    Text("Swarm \(appVersion)").font(.outfit(.subheadline)).foregroundStyle(Color.muted)
                }
                if notes.items.isEmpty {
                    Text(t("no_notes")).font(.outfit(.body)).foregroundStyle(Color.muted)
                }
                ForEach(notes.items) { n in
                    HStack(alignment: .top, spacing: 14) {
                        Image(systemName: n.icon)
                            .font(.system(size: 18, weight: .semibold))
                            .foregroundStyle(Color.accent)
                            .frame(width: 40, height: 40)
                            .background(Color.accent.opacity(0.14), in: RoundedRectangle(cornerRadius: 10))
                            .accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 4) {
                            if let title = n.title {
                                Text(title).font(.outfit(.body, .semibold)).foregroundStyle(Color.text)
                            }
                            Text(n.text).font(.outfit(.subheadline)).foregroundStyle(Color.muted)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
            }
            .padding(.horizontal, 24)
            .padding(.top, 32)
            .padding(.bottom, 16)
            .frame(maxWidth: 560, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .safeAreaInset(edge: .bottom) {
            Button(t("got_it")) { dismiss() }
                .buttonStyle(AccentButton())
                .padding(.horizontal, 24)
                .padding(.top, 12)
                .padding(.bottom, 8)
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity)
                .background(Color.bg)
        }
        .background(Color.bg.ignoresSafeArea())
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
    }
}

/// The version, which shows this version's notes again when tapped.
struct VersionLine: View {
    @State private var notes: Notes?

    var body: some View {
        Button { notes = Notes.current() } label: {
            HStack(spacing: 4) {
                Text(t("version", appVersion))
                Image(systemName: "info.circle").imageScale(.small)
            }
            .font(.outfit(.footnote))
            .foregroundStyle(Color.muted)
        }
        .accessibilityHint(t("whats_new", appVersion))
        .sheet(item: $notes) { WhatsNewSheet(notes: $0) }
    }
}

/// The newest .ipa published in the project's GitHub releases: the app has
/// no store to update it.
struct Update {
    let version: String
    let url: URL
}

/// Where Swarm's code lives, linked from Settings.
let repoURL = URL(string: "https://github.com/imcanar/swarm")!
/// Where Swarm's releases are published: as many as GitHub gives at once, as a
/// release may carry only the other apps (the iPhone app has a version of its own).
let releasesAPI = URL(string: "https://api.github.com/repos/imcanar/swarm/releases?per_page=100")!

private struct Release: Decodable {
    let assets: [Asset]
    struct Asset: Decodable {
        let name: String
        let browser_download_url: URL
    }
}

/// The session the update check goes out with: the app's own route, as Android's
/// Updater. While WARP is wanted that is the core's local SOCKS proxy, which is
/// given GitHub's name and not an address (no DNS query leaves outside WARP)
/// and refuses rather than go direct. nil when WARP must be used and cannot be.
private func updateSession() -> URLSession? {
    let config = URLSessionConfiguration.ephemeral
    let proxy = MobileProxyAddr() // "127.0.0.1:<port>", or "" to go direct
    if proxy.isEmpty { return vpnMode == "on" ? nil : URLSession(configuration: config) }
    guard let n = proxy.split(separator: ":").last.flatMap({ UInt16($0) }), let port = NWEndpoint.Port(rawValue: n) else { return nil }
    if #available(iOS 17, *) {
        config.proxyConfigurations = [ProxyConfiguration(socksv5Proxy: .hostPort(host: "127.0.0.1", port: port))]
    } else {
        config.connectionProxyDictionary = ["SOCKSEnable": 1, "SOCKSProxy": "127.0.0.1", "SOCKSPort": Int(n)]
    }
    return URLSession(configuration: config)
}

/// The published version when it is newer than this one, nil when not. Throws
/// when GitHub gave no answer (the app works the same without it).
func newerVersion() async throws -> Update? {
    guard let session = updateSession() else { throw URLError(.cannotConnectToHost) }
    defer { session.finishTasksAndInvalidate() }
    var request = URLRequest(url: releasesAPI)
    request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
    let (data, _) = try await session.data(for: request)
    let releases = try JSONDecoder().decode([Release].self, from: data) // past its limit GitHub answers something else
    // The version is the .ipa's own (Swarm-1.2.3-ios.ipa), not the release's tag.
    let ipas: [Update] = releases.flatMap(\.assets).compactMap { a in
        guard a.name.hasPrefix("Swarm-"), a.name.hasSuffix("-ios.ipa") else { return nil }
        let v = String(a.name.dropFirst("Swarm-".count).dropLast("-ios.ipa".count))
        return v.isEmpty ? nil : Update(version: v, url: a.browser_download_url)
    }
    guard let newest = ipas.max(by: { $0.version.compare($1.version, options: .numeric) == .orderedAscending }),
          newest.version.compare(appVersion, options: .numeric) == .orderedDescending else { return nil }
    return newest
}

/// Looks for a newer version while the app is in front: twice a day, as iOS
/// keeps an app open for days, and a quarter of an hour after a failure
/// (GitHub answers 60 questions an hour to a whole network).
@MainActor final class UpdateCheck: ObservableObject {
    @Published private(set) var found: Update?
    private var next = Date.distantPast

    /// Looks now; false when GitHub gave no answer (watch asks again later).
    @discardableResult func check() async -> Bool {
        do {
            found = try await newerVersion()
            next = Date(timeIntervalSinceNow: 12 * 3600)
            return true
        } catch { return false }
    }

    func watch() async {
        while !Task.isCancelled {
            if Date() >= next {
                next = Date(timeIntervalSinceNow: 15 * 60)
                // Apart from this loop, which ends each time the app leaves the front.
                Task { await check() }
            }
            try? await Task.sleep(nanoseconds: 60_000_000_000)
        }
    }
}

/// "Swarm 1.2.3 is available", which opens its .ipa.
struct UpdateBanner: View {
    let update: Update

    var body: some View {
        Link(destination: update.url) {
            Text(t("update_banner", update.version))
                .font(.outfit(.subheadline)).foregroundStyle(Color.text)
                .padding(12).frame(maxWidth: .infinity)
                .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.accent, lineWidth: 1))
        }
    }
}
