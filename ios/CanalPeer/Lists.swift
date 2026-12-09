import Mobile
import SwiftUI

// The viewer's channel lists, as the desktop app keeps them: the core
// (MobileLists, core/lists) checks and stores them in lists.json, downloads
// lists from links, reads their programme guides and asks the trackers which
// channels are on. This file is the app's side of that: the lists in memory,
// and the calls to the core, which never block the screen.

/// One channel in a list.
struct ListChannel: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var group: String?
    var logo: String?
    var tvg: String?

    var title: String { name.isEmpty ? t("recent_unnamed", shortId(id)) : name }
}

/// One named list. `fav` marks the favourites: one list at most, the first.
struct ChannelList: Codable {
    var name: String
    var channels: [ListChannel]
    var source: String?
    var epg: String?
    var fav: Bool?

    var isFav: Bool { fav == true }
}

/// What a channel shows now and next, from the list's guide.
struct OnNow: Decodable, Equatable {
    let t: String
    let s: Int64
    let e: Int64
    let n: String?
    let ns: Int64?

    /// How far into the show it is, 0...1.
    func progress(_ now: Date = Date()) -> Double {
        guard e > s else { return 0 }
        return min(1, max(0, (now.timeIntervalSince1970 - Double(s)) / Double(e - s)))
    }
}

/// What the guide covers of a list, to say why it shows nothing.
struct GuideInfo: Decodable, Equatable {
    let chans: Int
    let total: Int
    let first: Int64
    let last: Int64
    let known: Int
    let shows: Int
}

/// A channel's signal: someone broadcasts it (on) or nobody (off), and how many.
struct Live: Equatable {
    let on: Bool
    let peers: Int
}

/// A group of a list's channels, as the desktop shows them: together, in the
/// order each group first appears, spellings that differ only in capitals as
/// one group, named as most of its channels write it.
struct ChannelGroup: Identifiable {
    let key: String // "" for channels in no group
    let name: String
    var items: [ListChannel]
    var id: String { key }
}

func groupKey(_ g: String?) -> String { (g ?? "").trimmingCharacters(in: .whitespaces).lowercased() }

func grouped(_ chs: [ListChannel]) -> [ChannelGroup] {
    var order: [String] = []
    var items: [String: [ListChannel]] = [:]
    var spellings: [String: [(String, Int)]] = [:]
    for c in chs {
        let name = (c.group ?? "").trimmingCharacters(in: .whitespaces)
        let k = name.lowercased()
        if items[k] == nil { order.append(k) }
        items[k, default: []].append(c)
        var s = spellings[k, default: []]
        if let i = s.firstIndex(where: { $0.0 == name }) { s[i].1 += 1 } else { s.append((name, 1)) }
        spellings[k] = s
    }
    return order.map { k in
        let s = spellings[k]!
        let best = s.dropFirst().reduce(s[0]) { $1.1 > $0.1 ? $1 : $0 }
        return ChannelGroup(key: k, name: best.0, items: items[k]!)
    }
}

/// The link to play a channel elsewhere.
func aceLink(_ id: String) -> String { "acestream://\(id)" }

/// The host a link points to, to show where a list comes from.
func host(_ link: String?) -> String? {
    guard let link, let h = URL(string: link)?.host else { return nil }
    return h.hasPrefix("www.") ? String(h.dropFirst(4)) : h
}

// MARK: - The core's replies

private struct ListsReply: Decodable { let lists: [ChannelList]?; let error: String? }
private struct ParseReply: Decodable { let channels: [ListChannel]?; let epg: String? }
private struct TicketReply: Decodable { let ticket: Int?; let error: String? }
private struct PollReply: Decodable {
    let pending: Bool?
    let channels: [ListChannel]?
    let name: String?
    let epg: String?
    let error: String?
}
private struct GuideReply: Decodable {
    let pending: Bool?
    let now: [OnNow?]?
    let info: GuideInfo?
    let error: String?
}

/// A list found in a text or at a link, before it is saved.
struct FoundList {
    var channels: [ListChannel]
    var name: String? // what the list calls itself, for one from a link
    var epg: String?
    var source: String? // the link it came from
}

/// Calls the core off the main thread: what it does may take a moment (a
/// file, a lock), never the network, which it runs apart.
private func core(_ request: some Encodable) async -> Data {
    let body = (try? JSONEncoder().encode(request)).map { String(decoding: $0, as: UTF8.self) } ?? "{}"
    let reply = await Task.detached(priority: .userInitiated) { MobileLists(dataDir, body) }.value
    return Data(reply.utf8)
}

private func decode<T: Decodable>(_ type: T.Type, _ data: Data) -> T? { try? JSONDecoder().decode(type, from: data) }

// MARK: - The app's state

/// The lists, the list open, and what is playing: one for the whole app.
@MainActor
final class AppModel: ObservableObject {
    @Published private(set) var lists: [ChannelList] = []
    @Published var open: Int {
        didSet { UserDefaults.standard.set(open, forKey: "open_list") }
    }
    /// The channel playing, nil when none.
    @Published var playing: String?
    /// The open list's guide: what each channel shows now, by id.
    @Published private(set) var now: [String: OnNow] = [:]
    @Published private(set) var guideInfo: GuideInfo?
    @Published private(set) var guideError: String?
    @Published private(set) var guideLoading = false
    /// Signal by channel id, for whatever list was asked last.
    @Published private(set) var live: [String: Live] = [:]
    @Published private(set) var liveChecking = false
    /// A short message at the bottom of the screen.
    @Published var toast: String?
    /// The groups the viewer opened, by list name and group key.
    @Published private var openGroups: Set<String>

    private var toastTask: Task<Void, Never>?

    init() {
        open = UserDefaults.standard.integer(forKey: "open_list")
        openGroups = Set(UserDefaults.standard.stringArray(forKey: "open_groups") ?? [])
        reload()
    }

    var current: ChannelList? { lists.indices.contains(open) ? lists[open] : nil }
    var favs: ChannelList? { lists.first?.isFav == true ? lists[0] : nil }

    func reload() {
        lists = (try? JSONDecoder().decode([ChannelList].self, from: Data(MobileLoadLists(dataDir).utf8))) ?? []
        if !lists.indices.contains(open) { open = 0 }
    }

    func say(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(nanoseconds: 2_500_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }

    /// Stores the lists as given; the core checks them and they come back as
    /// stored. False (and a message) if they could not be saved.
    @discardableResult
    func save(_ new: [ChannelList]) async -> Bool {
        struct Req: Encodable { let save: [ChannelList] }
        let r = decode(ListsReply.self, await core(Req(save: new)))
        guard let stored = r?.lists else {
            say(r?.error ?? t("lists_not_saved"))
            return false
        }
        lists = stored
        if !lists.indices.contains(open) { open = max(0, lists.count - 1) }
        return true
    }

    private func edit(_ change: (inout [ChannelList]) -> Void) async {
        var ls = lists
        change(&ls)
        await save(ls)
    }

    // MARK: Lists

    func newList(_ name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        await edit { $0.append(ChannelList(name: n.isEmpty ? t("list_default", Int64($0.count + 1)) : n, channels: [])) }
        open = lists.count - 1
    }

    func rename(_ i: Int, _ name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty, lists.indices.contains(i) else { return }
        await edit { $0[i].name = n }
    }

    func delete(_ i: Int) async {
        guard lists.indices.contains(i) else { return }
        await edit { $0.remove(at: i) }
        if open >= lists.count { open = max(0, lists.count - 1) }
        say(t("list_deleted"))
    }

    func setSource(_ i: Int, _ link: String) async {
        guard lists.indices.contains(i) else { return }
        let l = link.trimmingCharacters(in: .whitespaces)
        await edit { $0[i].source = l.isEmpty ? nil : l }
        say(t(l.isEmpty ? "link_removed" : "link_saved"))
    }

    func setGuide(_ i: Int, _ link: String) async {
        guard lists.indices.contains(i) else { return }
        let l = link.trimmingCharacters(in: .whitespaces)
        await edit { $0[i].epg = l.isEmpty ? nil : l }
        now = [:]
        guideInfo = nil
        guideError = nil
        say(t(l.isEmpty ? "guide_removed" : "guide_saved"))
    }

    func move(from: IndexSet, to: Int, in i: Int) async {
        guard lists.indices.contains(i) else { return }
        await edit { $0[i].channels.move(fromOffsets: from, toOffset: to) }
    }

    // MARK: Channels

    func isFav(_ id: String) -> Bool { favs?.channels.contains { $0.id == id } == true }

    /// Stars or unstars a channel: the favourites are a list of their own,
    /// first, that goes away with its last channel.
    func toggleFav(_ c: ListChannel, from list: ChannelList? = nil) async {
        var ls = lists
        if ls.first?.isFav == true, let i = ls[0].channels.firstIndex(where: { $0.id == c.id }) {
            ls[0].channels.remove(at: i)
            if ls[0].channels.isEmpty {
                ls.removeFirst()
                if open > 0 { open -= 1 }
            }
            say(t("fav_removed", c.title))
        } else {
            if ls.first?.isFav != true {
                ls.insert(ChannelList(name: t("favorites"), channels: [], fav: true), at: 0)
                if !lists.isEmpty { open += 1 }
            }
            ls[0].channels.append(ListChannel(id: c.id, name: c.name, logo: c.logo, tvg: c.tvg))
            if ls[0].epg == nil, let epg = list?.epg { ls[0].epg = epg } // the guide of the first list a favourite came from
            say(t("fav_added", c.title))
        }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        await save(ls)
    }

    func renameChannel(_ id: String, in i: Int, to name: String) async {
        guard lists.indices.contains(i), let j = lists[i].channels.firstIndex(where: { $0.id == id }) else { return }
        await edit { $0[i].channels[j].name = name.trimmingCharacters(in: .whitespaces) }
    }

    func remove(_ id: String, from i: Int) async {
        guard lists.indices.contains(i) else { return }
        if lists[i].isFav, let c = lists[i].channels.first(where: { $0.id == id }) {
            return await toggleFav(c)
        }
        await edit { $0[i].channels.removeAll { $0.id == id } }
    }

    /// Adds a channel to list i, unless it is there already.
    func add(_ c: ListChannel, to i: Int) async {
        guard lists.indices.contains(i) else { return }
        guard !lists[i].channels.contains(where: { $0.id == c.id }) else {
            say(t("already_in", lists[i].name))
            return
        }
        await edit { $0[i].channels.append(c) }
        say(t("saved_to", lists[i].name))
    }

    // MARK: Importing

    /// The channels in a pasted text: an M3U, or links and ids one per line.
    func parse(_ text: String) async -> FoundList {
        struct Req: Encodable { let parse: String }
        let r = decode(ParseReply.self, await core(Req(parse: text)))
        return FoundList(channels: r?.channels ?? [], epg: r?.epg)
    }

    /// Downloads the list at link; throws a message in the viewer's language.
    func fetch(_ link: String) async throws -> FoundList {
        struct Req: Encodable { let fetch: String }
        struct Poll: Encodable { let poll: Int }
        let start = decode(TicketReply.self, await core(Req(fetch: link)))
        guard let ticket = start?.ticket else { throw ListError(listError(start?.error ?? "")) }
        while true {
            try await Task.sleep(nanoseconds: 400_000_000)
            guard let r = decode(PollReply.self, await core(Poll(poll: ticket))) else { continue }
            if r.pending == true { continue }
            if let e = r.error { throw ListError(listError(e)) }
            return FoundList(channels: r.channels ?? [], name: r.name, epg: r.epg, source: link)
        }
    }

    /// Saves what was found: as a new list, or added to list `into`.
    /// Returns a message for the viewer.
    func keep(_ found: FoundList, into: Int?) async -> String {
        var ls = lists
        if let i = into, ls.indices.contains(i) {
            let had = Set(ls[i].channels.map(\.id))
            let fresh = found.channels.filter { !had.contains($0.id) }
            ls[i].channels += fresh
            if ls[i].source == nil, had.isEmpty { ls[i].source = found.source }
            if ls[i].epg == nil { ls[i].epg = found.epg }
            guard await save(ls) else { return t("lists_not_saved") }
            open = i
            return fresh.isEmpty ? t("all_there") : t("added", Int64(fresh.count), Int64(found.channels.count), ls[i].name)
        }
        let name = found.name.flatMap { $0.isEmpty ? nil : $0 } ?? t("list_default", Int64(ls.count + 1))
        ls.append(ChannelList(name: name, channels: found.channels, source: found.source, epg: found.epg))
        guard await save(ls) else { return t("lists_not_saved") }
        open = lists.count - 1
        return t("added", Int64(found.channels.count), Int64(found.channels.count), name)
    }

    /// Downloads list i's link again and takes its channels as they are there
    /// now, keeping a name or logo given here to a channel the link leaves without.
    func update(_ i: Int) async {
        guard lists.indices.contains(i), let src = lists[i].source else { return }
        say(t("updating", lists[i].name))
        do {
            let r = try await fetch(src)
            guard !r.channels.isEmpty else { return say(t("update_empty")) }
            let l = lists[i]
            let before = Dictionary(l.channels.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
            let ids = Set(r.channels.map(\.id))
            let fresh = r.channels.filter { before[$0.id] == nil }.count
            let gone = l.channels.filter { !ids.contains($0.id) }.count
            var ls = lists
            ls[i].channels = r.channels.map { c in
                let old = before[c.id]
                return ListChannel(id: c.id, name: c.name.isEmpty ? old?.name ?? "" : c.name, group: c.group,
                                   logo: c.logo ?? old?.logo, tvg: c.tvg ?? old?.tvg)
            }
            if ls[i].epg == nil { ls[i].epg = r.epg }
            if await save(ls) { say(t("updated", l.name, Int64(fresh), Int64(gone), Int64(r.channels.count))) }
        } catch {
            say((error as? ListError)?.text ?? error.localizedDescription)
        }
    }

    /// The list as an M3U, to share.
    func m3u(_ i: Int) -> String {
        guard lists.indices.contains(i) else { return "" }
        let q = { (s: String) in s.replacingOccurrences(of: "\"", with: "'") }
        return "#EXTM3U\n" + lists[i].channels.map { c in
            var info = "#EXTINF:-1"
            if let g = c.group, !g.isEmpty { info += " group-title=\"\(q(g))\"" }
            if let l = c.logo, !l.isEmpty { info += " tvg-logo=\"\(q(l))\"" }
            if let v = c.tvg, !v.isEmpty { info += " tvg-id=\"\(q(v))\"" }
            return info + "," + c.title + "\n" + aceLink(c.id)
        }.joined(separator: "\n") + "\n"
    }

    // MARK: Backup

    /// Every list in a file to take to another device; nil if it could not be written.
    func exportBackup() async -> URL? {
        struct Req: Encodable { let export = true }
        struct Reply: Decodable { let backup: String? }
        guard let text = decode(Reply.self, await core(Req()))?.backup else { return nil }
        let day = Date().formatted(.iso8601.year().month().day())
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("canalpeer-lists-\(day).json")
        do { try Data(text.utf8).write(to: url, options: .atomic) } catch { return nil }
        return url
    }

    /// Joins a backup's lists to these: nothing here is lost. Returns a message.
    func restoreBackup(_ text: String) async -> String {
        struct Req: Encodable { let restore: String }
        struct Reply: Decodable {
            let lists: [ChannelList]?
            let added: Int?
            let joined: Int?
            let channels: Int?
        }
        guard let r = decode(Reply.self, await core(Req(restore: text))), let stored = r.lists else {
            return t("backup_bad")
        }
        lists = stored
        if !lists.indices.contains(open) { open = 0 }
        return t("backup_done", Int64(r.added ?? 0), Int64(r.joined ?? 0), Int64(r.channels ?? 0))
    }

    // MARK: Groups

    func isOpen(_ group: String, in list: ChannelList) -> Bool { openGroups.contains(list.name + "\u{1}" + group) }

    func toggle(_ group: String, in list: ChannelList) {
        let k = list.name + "\u{1}" + group
        if openGroups.contains(k) { openGroups.remove(k) } else { openGroups.insert(k) }
        UserDefaults.standard.set(Array(openGroups), forKey: "open_groups")
    }

    // MARK: Guide and signal

    /// The list the player's panel shows while id plays: the open list if it
    /// has the channel, else the first that has it, else the open list.
    func panelList(for id: String) -> ChannelList? {
        if let c = current, c.channels.contains(where: { $0.id == id }) { return c }
        return lists.first { $0.channels.contains { $0.id == id } } ?? current
    }

    /// Keeps the guide and the signal of a list fresh while the caller's task
    /// lives (a screen's .task): every few seconds while they load, then
    /// every half minute.
    func watch(_ list: @escaping () -> ChannelList?) async {
        while !Task.isCancelled {
            let l = list()
            async let g = refreshGuide(l)
            async let s = refreshLive(l?.channels.map(\.id) ?? [])
            let (guideBusy, liveBusy) = await (g, s)
            let busy = guideBusy || liveBusy
            try? await Task.sleep(nanoseconds: busy ? 2_000_000_000 : 30_000_000_000)
        }
    }

    /// Asks the guide of list l; true while it loads.
    private func refreshGuide(_ l: ChannelList?) async -> Bool {
        struct G: Encodable { let url: String; let channels: [ListChannel] }
        struct Req: Encodable { let guide: G }
        guard let l, let epg = l.epg, !epg.isEmpty else {
            now = [:]
            guideInfo = nil
            guideError = nil
            guideLoading = false
            return false
        }
        guard let r = decode(GuideReply.self, await core(Req(guide: G(url: epg, channels: l.channels)))) else { return false }
        guideLoading = r.pending == true
        if guideLoading { return true }
        guideError = r.error.map(guideErrorText)
        guideInfo = r.info
        var m: [String: OnNow] = [:]
        for (c, n) in zip(l.channels, r.now ?? []) { if let n { m[c.id] = n } }
        if m != now { now = m }
        return false
    }

    /// Asks which channels are on; true while some are being asked.
    private func refreshLive(_ ids: [String]) async -> Bool {
        struct Req: Encodable { let status: [String] }
        guard !ids.isEmpty else { return false }
        let data = await core(Req(status: ids))
        guard let r = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return false }
        var m = live
        for (id, v) in r["st"] as? [String: [Any]] ?? [:] {
            guard v.count == 2, let state = v[0] as? String else { continue }
            m[id] = Live(on: state == "on", peers: (v[1] as? NSNumber)?.intValue ?? 0)
        }
        if m != live { live = m }
        liveChecking = r["pending"] as? Bool ?? false
        return liveChecking
    }
}

/// A failed download, said in the viewer's language.
struct ListError: Error {
    let text: String
    init(_ text: String) { self.text = text }
}

// MARK: - The core's messages, in the viewer's language

/// Why a list download failed (core/lists/fetch.go).
func listError(_ e: String) -> String {
    let known = ["That is not an http:// or https:// link.": "fetch_bad_link",
                 "That link cannot be opened.": "fetch_cant_open",
                 "The link could not be opened. Check it, or try with the VPN on.": "fetch_failed",
                 "The download was cut off. Try again.": "fetch_cut",
                 "That link is too big to be a channel list.": "fetch_too_big"]
    if let k = known[e] { return t(k) }
    if e.hasPrefix("The link answered \""), e.hasSuffix("\".") {
        let status = String(e.dropFirst(19).dropLast(2))
        return t("fetch_answered", status) + (status.hasPrefix("429") ? " " + t("fetch_busy") : "")
    }
    return e
}

/// Why a guide could not be read (core/lists/epg.go).
func guideErrorText(_ e: String) -> String {
    let known = [("the guide link opens a web page", "guide_page"),
                 ("the guide link gives a WebGrab+Plus settings file", "guide_webgrab"),
                 ("the guide link gives a Git LFS pointer", "guide_lfs"),
                 ("the guide is compressed with xz", "guide_xz"),
                 ("the guide is compressed with bzip2", "guide_bz"),
                 ("the guide link gives JSON", "guide_json"),
                 ("the guide link gives an empty file", "guide_empty"),
                 ("the guide could not be downloaded", "guide_no_download")]
    for (start, key) in known where e.hasPrefix(start) { return t(key) }
    if e.hasPrefix("the guide link is not an XMLTV guide") { return t("guide_not_xml") }
    if e.hasPrefix("the guide's XML has no programmes") { return t("guide_xml_none") }
    if e.hasPrefix("the guide's XML could not be read") { return t("guide_xml_bad") }
    if e.hasPrefix("the guide link answered \""), e.hasSuffix("\"") {
        return t("guide_answered", String(e.dropFirst(25).dropLast()))
    }
    return e
}

/// How much of a list of n channels the guide covers.
func guideCoverage(_ g: GuideInfo, _ n: Int) -> String {
    let f = DateFormatter()
    f.setLocalizedDateFormatFromTemplate("d MMM HH:mm")
    let day = { (s: Int64) in f.string(from: Date(timeIntervalSince1970: TimeInterval(s))) }
    let now = Int64(Date().timeIntervalSince1970)
    if g.total == 0 && g.shows == 0 { return t("guide_no_progs", Int64(g.chans)) }
    if g.known == 0 { return t("guide_no_match", Int64(g.chans)) }
    if g.shows == 0 && g.last > 0 && g.last < now { return t("guide_old", day(g.first), day(g.last)) }
    if g.shows == 0 { return t("guide_elsewhen", Int64(g.known), day(g.first), day(g.last)) }
    return t("guide_known", Int64(g.known), Int64(n))
}

/// A time of day, as the viewer's clock shows it.
func hhmm(_ s: Int64) -> String {
    Date(timeIntervalSince1970: TimeInterval(s)).formatted(date: .omitted, time: .shortened)
}
