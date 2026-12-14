import SwiftUI
import UniformTypeIdentifiers

/// Importing a list: from a link, a pasted text or a file. What it finds is
/// shown first (how many channels, with names, logos, guide), and saved only
/// when the viewer says so: as a new list or into one of theirs.
struct ImportSheet: View {
    @EnvironmentObject private var app: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var link = ""
    @State private var text = ""
    @State private var into: ChannelList.ID? // nil: a new list
    @State private var picking = false
    @State private var busy = false
    @State private var problem: String?
    @State private var found: FoundList?

    var body: some View {
        NavigationStack {
            Form {
                if let found {
                    preview(found)
                } else {
                    source
                }
            }
            .scrollContentBackground(.hidden)
            .background(Color.bg.ignoresSafeArea())
            .font(.outfit(.body))
            .navigationTitle(t("import_act"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(t("cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    if busy {
                        ProgressView()
                    } else if let found {
                        Button(t("save")) { Task { await save(found) } }.font(.outfit(.body, .semibold))
                    } else {
                        Button(t("check")) { Task { await check() } }.font(.outfit(.body, .semibold))
                            .disabled(link.trimmingCharacters(in: .whitespaces).isEmpty && text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }
            .toolbarBackground(Color.bg, for: .navigationBar)
            .toolbarColorScheme(.dark, for: .navigationBar)
        }
        .tint(.accent)
        .fileImporter(isPresented: $picking, allowedContentTypes: [.m3uPlaylist, .json, .plainText, .text, .data]) { result in
            guard case let .success(url) = result else { return }
            problem = nil
            busy = true
            Task {
                // A list is a few megabytes at most (the core takes 8 MB): bigger is something else.
                switch await readPicked(url, max: 8 << 20) {
                case .unreadable: problem = t("file_unreadable"); busy = false
                case .tooBig: problem = t("fetch_too_big"); busy = false
                case let .text(opened, backup: true):
                    // A backup's lists come in at once, whole: names, groups, logos, guides.
                    await restore(opened)
                case let .text(opened, backup: false):
                    // Checked as it is, not shown in the text box: megabytes of
                    // text there would make every redraw of this sheet crawl.
                    await check(file: opened)
                }
            }
        }
        .onAppear { into = app.current.flatMap { $0.isFav ? nil : $0.id } }
    }

    // MARK: Where the list comes from

    @ViewBuilder private var source: some View {
        Section {
            TextField(t("link_to_list"), text: $link)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            // The system's paste button: iOS asks no "Allow Paste" for it.
            PasteButton(payloadType: String.self) { got in
                guard let s = got.first?.trimmingCharacters(in: .whitespacesAndNewlines) else { return }
                if s.hasPrefix("http://") || s.hasPrefix("https://"), !s.contains("\n") { link = s } else { text = s }
            }
            .tint(Color.accent)
        } header: {
            Text(t("from_link"))
        } footer: {
            Text(t("from_link_help"))
        }
        .listRowBackground(Color.panel)

        Section {
            TextEditor(text: $text)
                .frame(minHeight: 140)
                .font(.system(.footnote, design: .monospaced))
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
            Button { picking = true } label: { Label(t("open_file"), systemImage: "folder") }
        } header: {
            Text(t("from_text"))
        } footer: {
            Text(t("import_text"))
        }
        .listRowBackground(Color.panel)

        Section {
            Picker(t("import_into_label"), selection: $into) {
                Text(t("as_new_list")).tag(ChannelList.ID?.none)
                ForEach(app.lists) { l in
                    if !l.isFav { Text(l.name).tag(Optional(l.id)) }
                }
            }
        }
        .listRowBackground(Color.panel)

        trouble
    }

    @ViewBuilder private var trouble: some View {
        if let problem {
            Section { Text(problem).foregroundStyle(Color.err) }.listRowBackground(Color.panel)
        }
    }

    // MARK: What was found

    @ViewBuilder private func preview(_ f: FoundList) -> some View {
        trouble // it could not be saved
        let c = f.channels
        Section {
            row(t("info_channels"), "\(c.count)")
            row(t("info_named"), t("info_of", Int64(c.filter { !$0.name.isEmpty }.count), Int64(c.count)))
            row(t("info_logos"), t("info_of", Int64(c.filter { !($0.logo ?? "").isEmpty }.count), Int64(c.count)))
            row(t("info_groups"), groupCount(c))
            row(t("info_guide"), host(f.epg) ?? t("info_no"))
            if let src = host(f.source) { row(t("info_link"), src) }
        } header: {
            Text(f.name.map { t("found_named", $0) } ?? t("found"))
        } footer: {
            Text(into.flatMap(app.list).map { t("import_into", $0.name) } ?? t("import_new"))
        }
        .listRowBackground(Color.panel)

        Section {
            ForEach(c.prefix(8)) { ch in
                HStack(spacing: 12) {
                    LogoView(link: ch.logo, name: ch.name, size: 32)
                    Text(ch.title).lineLimit(1)
                    Spacer()
                    if let g = ch.group, !g.isEmpty { Text(g).font(.outfit(.footnote)).foregroundStyle(Color.muted).lineLimit(1) }
                }
            }
            if c.count > 8 { Text(t("and_more", Int64(c.count - 8))).foregroundStyle(Color.muted) }
        }
        .listRowBackground(Color.panel)

        Section {
            Button(t("back")) { found = nil; problem = nil }
        }
        .listRowBackground(Color.panel)
    }

    private func row(_ label: String, _ value: String) -> some View {
        HStack {
            Text(label).foregroundStyle(Color.muted)
            Spacer()
            Text(value).foregroundStyle(Color.ink).multilineTextAlignment(.trailing)
        }
    }

    private func groupCount(_ c: [ListChannel]) -> String {
        let n = grouped(c).filter { !$0.key.isEmpty }.count
        return n == 0 ? t("info_none") : "\(n)"
    }

    // MARK: Doing it

    /// A link (in its field, or alone in the text) is downloaded; anything
    /// else is read as the list itself.
    /// A file's text (`file`) is checked instead of the link and the text box.
    private func check(file: String? = nil) async {
        problem = nil
        busy = true
        defer { busy = false }
        let text = file ?? self.text
        var src = file == nil ? link.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        var r = FoundList(channels: [])
        if src.isEmpty, file == nil, isBackupText(text) {
            // A backup holds several lists: they come back whole, as from Settings.
            await restore(text)
            return
        }
        if src.isEmpty {
            r = await app.parse(text)
            if r.channels.isEmpty, file == nil {
                let lone = text.trimmingCharacters(in: .whitespacesAndNewlines)
                if lone.hasPrefix("http"), !lone.contains(where: \.isWhitespace) { src = lone }
            }
        }
        if !src.isEmpty {
            do {
                r = try await app.fetch(src)
            } catch {
                problem = (error as? ListError)?.text ?? error.localizedDescription
                return
            }
        }
        guard !r.channels.isEmpty else {
            problem = t(src.isEmpty ? "no_channels_text" : "no_channels_link")
            return
        }
        found = r
    }

    private func restore(_ backup: String) async {
        await finish { try await app.restore(backup) }
    }

    private func save(_ f: FoundList) async {
        await finish { try await app.keep(f, into: into) }
    }

    /// Closes the sheet once saved. If it could not be, says so and stays,
    /// with what was found: to try again, or into another list.
    private func finish(_ save: () async throws -> String) async {
        problem = nil
        busy = true
        defer { busy = false }
        do {
            app.say(try await save())
            dismiss()
        } catch {
            problem = (error as? ListError)?.text ?? error.localizedDescription
        }
    }
}

/// The open list's summary: what it has, its guide and its signal, to tell
/// lists apart and see why one shows no logos or programmes.
struct ListInfoView: View {
    @EnvironmentObject private var app: AppModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                if let l = app.current {
                    let c = l.channels
                    let n = Int64(c.count)
                    Section {
                        row(t("info_channels"), "\(c.count)")
                        row(t("info_named"), t("info_of", Int64(c.filter { !$0.name.isEmpty }.count), n))
                        row(t("info_logos"), t("info_of", Int64(c.filter { !($0.logo ?? "").isEmpty }.count), n),
                            logoHosts(c).map { t("info_logo_from", $0) })
                        row(t("info_tvg"), t("info_of", Int64(c.filter { !($0.tvg ?? "").isEmpty }.count), n))
                        row(t("info_groups"), groupCount(c))
                    }
                    .listRowBackground(Color.panel)
                    Section {
                        row(t("info_guide"), guide(l), guideNote(l))
                        row(t("info_link"), host(l.source) ?? t("info_no"))
                        row(t("info_live"), liveCounts(c), app.liveChecking ? t("info_live_checking") : nil)
                    }
                    .listRowBackground(Color.panel)
                }
            }
            .scrollContentBackground(.hidden)
            .background(Color.bg.ignoresSafeArea())
            .font(.outfit(.body))
            .navigationTitle(app.current?.name ?? "")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button(t("close")) { dismiss() } } }
            .toolbarBackground(Color.bg, for: .navigationBar)
            .toolbarColorScheme(.dark, for: .navigationBar)
        }
        .tint(.accent)
        .presentationDetents([.medium, .large])
    }

    private func row(_ label: String, _ value: String, _ note: String? = nil) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(label).foregroundStyle(Color.muted)
                Spacer()
                Text(value).foregroundStyle(Color.ink).multilineTextAlignment(.trailing)
            }
            if let note { Text(note).font(.outfit(.footnote)).foregroundStyle(Color.muted) }
        }
    }

    private func groupCount(_ c: [ListChannel]) -> String {
        let n = grouped(c).filter { !$0.key.isEmpty }.count
        return n == 0 ? t("info_none") : "\(n)"
    }

    /// Where the logos come from: the three hosts most of them are on.
    private func logoHosts(_ c: [ListChannel]) -> String? {
        var count: [String: Int] = [:]
        for ch in c { if let h = host(ch.logo) { count[h, default: 0] += 1 } }
        guard !count.isEmpty else { return nil }
        return count.sorted { $0.value > $1.value }.prefix(3).map(\.key).joined(separator: ", ")
    }

    private func guide(_ l: ChannelList) -> String {
        guard let epg = l.epg else { return t("info_no") }
        let h = host(epg) ?? epg
        let now = l.channels.filter { app.now[$0.id] != nil }.count
        return app.guideInfo == nil ? h : t("info_guide_now", h, Int64(now))
    }

    private func guideNote(_ l: ChannelList) -> String? {
        guard l.epg != nil else { return nil }
        if app.guideLoading { return t("guide_loading") }
        if let e = app.guideError { return t("guide_failed", e) }
        return app.guideInfo.map { guideCoverage($0, l.channels.count) }
    }

    private func liveCounts(_ c: [ListChannel]) -> String {
        let on = c.filter { app.live[$0.id]?.on == true }.count
        let off = c.filter { app.live[$0.id]?.on == false }.count
        return t("info_live_counts", Int64(on), Int64(off), Int64(c.count - on - off))
    }
}

/// A backup of the lists (Settings > export, here or in another app).
func isBackupText(_ text: String) -> Bool {
    struct Head: Decodable { let kind: String? }
    // Windows editors start a file with a byte-order mark.
    let t = text.trimmingCharacters(in: CharacterSet.whitespacesAndNewlines.union(["\u{FEFF}"]))
    guard t.hasPrefix("{"), let h = try? JSONDecoder().decode(Head.self, from: Data(t.utf8)) else { return false }
    return h.kind == "canalpeer-lists"
}

enum Picked { case text(String, backup: Bool), tooBig, unreadable }

/// A picked file, read away from the main thread (a big one froze the
/// screen): its text, and whether it is a backup of the lists. Past `max`
/// bytes it is refused unread, as on Android.
func readPicked(_ url: URL, max: Int) async -> Picked {
    await Task.detached(priority: .userInitiated) { () -> Picked in
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard let h = try? FileHandle(forReadingFrom: url) else { return .unreadable }
        defer { try? h.close() }
        guard let data = try? h.read(upToCount: max + 1) ?? Data() else { return .unreadable }
        if data.count > max { return .tooBig }
        let text = readText(data)
        return .text(text, backup: isBackupText(text))
    }.value
}

/// A file's text: UTF-8 (without its byte-order mark), or, when it is not, the
/// Windows and Latin-1 encodings old M3U files were saved in, so accents survive.
func readText(_ data: Data) -> String {
    var d = data
    if d.starts(with: [0xEF, 0xBB, 0xBF]) { d = d.dropFirst(3) }
    if let s = String(data: d, encoding: .utf8) { return s }
    if d.starts(with: [0xFF, 0xFE]) || d.starts(with: [0xFE, 0xFF]), let s = String(data: d, encoding: .utf16) { return s }
    return String(data: d, encoding: .windowsCP1252) ?? String(data: d, encoding: .isoLatin1) ?? String(decoding: d, as: UTF8.self)
}
