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

/// An http(s) link with a host: what the core keeps as a list's or a guide's link.
func isWebLink(_ s: String) -> Bool {
    guard let u = URL(string: s), let scheme = u.scheme?.lowercased(), let h = u.host, !h.isEmpty else { return false }
    return (scheme == "http" || scheme == "https") && s.count <= 2048
}

/// A list as an M3U, to share: every app's lists read it back as it was.
func m3u(_ l: ChannelList) -> String {
    let q = { (s: String) in s.replacingOccurrences(of: "\"", with: "'") }
    // A comma would end the guide's link: M3U files name several with them.
    let guide = l.epg.map { " url-tvg=\"\(q($0).replacingOccurrences(of: ",", with: "%2C"))\"" } ?? ""
    return "#EXTM3U\(guide)\n" + l.channels.map { c in
        // The group always: without one, a channel reads back in the group of the one before.
        var info = "#EXTINF:-1 group-title=\"\(q(c.group ?? ""))\""
        if let l = c.logo, !l.isEmpty { info += " tvg-logo=\"\(q(l))\"" }
        if let v = c.tvg, !v.isEmpty { info += " tvg-id=\"\(q(v))\"" }
        // The name after the comma ends at the next one when read back: none in it.
        let name = c.name.replacingOccurrences(of: ", ", with: " - ").replacingOccurrences(of: ",", with: " ")
        return info + "," + name + "\n" + aceLink(c.id)
    }.joined(separator: "\n") + "\n"
}

/// The list in a file other players open, named as the list; nil if it could not be written.
func m3uFile(_ l: ChannelList) async -> URL? {
    let bad = CharacterSet(charactersIn: "/\\:*?\"<>|").union(.controlCharacters).union(.newlines)
    var name = l.name.components(separatedBy: bad).joined(separator: "-")
        .trimmingCharacters(in: CharacterSet.whitespaces.union(["."])) // a file that starts with a dot is hidden
    while name.utf8.count > 200 { name.removeLast() } // a file's name takes 255 bytes
    let url = FileManager.default.temporaryDirectory.appendingPathComponent((name.isEmpty ? "swarm" : name) + ".m3u")
    do { try Data(m3u(l).utf8).write(to: url, options: .atomic) } catch { return nil }
    return url
}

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
    @Published private(set) var lists: [ChannelList] = [] {
        didSet { groupCache = [:] }
    }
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
    /// The saves, one after another, in the order the changes were made.
    private var saving: Task<Bool, Never>?
    /// Counts the changes: a save's answer is shown only if nothing changed since.
    private var changes = 0
    /// Each list's groups, worked out once per change of the lists: the
    /// screens redraw often (the signal, the guide), and a list can hold thousands.
    private var groupCache: [String: [ChannelGroup]] = [:]

    func groups(_ l: ChannelList) -> [ChannelGroup] {
        let key = "\(l.name)\u{1}\(l.channels.count)\u{1}\(l.channels.first?.id ?? "")\u{1}\(l.channels.last?.id ?? "")"
        if let g = groupCache[key] { return g }
        let g = grouped(l.channels)
        groupCache[key] = g
        return g
    }

    init() {
        open = UserDefaults.standard.integer(forKey: "open_list")
        openGroups = Set(UserDefaults.standard.stringArray(forKey: "open_groups") ?? [])
        Self.bringBackCopy()
        reload()
        if !FileManager.default.fileExists(atPath: Self.copy.path), !lists.isEmpty { keepCopy(lists) }
    }

    // MARK: The copy in the phone's backup

    /// The lists, again, where the phone's backup (iCloud, the computer) takes
    /// them: the core's folder stays out of it, as it holds the WARP account.
    /// A phone restored from a backup gets its lists back from here.
    private static let copy: URL = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("lists.json")

    /// The copy comes back when the core has no lists: a restored phone, or a
    /// lists.json that no longer reads. Lists the viewer deleted are not in the copy either.
    private static func bringBackCopy() {
        let stored = (try? JSONDecoder().decode([ChannelList].self, from: Data(MobileLoadLists(dataDir).utf8))) ?? []
        guard stored.isEmpty, let data = try? Data(contentsOf: copy),
              let kept = try? JSONDecoder().decode([ChannelList].self, from: data), !kept.isEmpty else { return }
        // Through the core, which checks the lists as it stores them.
        _ = MobileLists(dataDir, "{\"save\":" + String(decoding: data, as: UTF8.self) + "}")
    }

    private func keepCopy(_ ls: [ChannelList]) {
        guard let data = try? JSONEncoder().encode(ls) else { return }
        let url = Self.copy
        Self.copying.async { try? data.write(to: url, options: .atomic) }
    }

    /// One write after another: the last change is the copy that stays.
    private static let copying = DispatchQueue(label: "swarm.lists-copy", qos: .utility)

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

    /// Shows the lists as given at once, and stores them; the core checks them
    /// and they come back as stored. Saves run one at a time, in order, so two
    /// quick changes (two stars, two moves) both stay. False (and a message,
    /// and the lists as stored before) if they could not be saved.
    @discardableResult
    func save(_ new: [ChannelList]) async -> Bool {
        struct Req: Encodable { let save: [ChannelList] }
        changes += 1
        let mine = changes
        lists = new
        if !lists.indices.contains(open) { open = max(0, lists.count - 1) }
        let before = saving
        let task = Task { () -> Bool in
            _ = await before?.value
            let r = decode(ListsReply.self, await core(Req(save: new)))
            guard let stored = r?.lists else {
                say(t("lists_not_saved")) // the core's reason is in English, and technical
                if mine == changes { reload() }
                return false
            }
            if mine == changes {
                lists = stored
                if !lists.indices.contains(open) { open = max(0, lists.count - 1) }
            }
            keepCopy(stored)
            return true
        }
        saving = task
        return await task.value
    }

    /// Waits for the saves under way, before something that reads the stored lists.
    private func saved() async { _ = await saving?.value }

    @discardableResult
    private func edit(_ change: (inout [ChannelList]) -> Void) async -> Bool {
        var ls = lists
        change(&ls)
        return await save(ls)
    }

    // MARK: Lists

    func newList(_ name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        let had = lists.count
        guard await edit({ $0.append(ChannelList(name: n.isEmpty ? t("list_default", Int64($0.count + 1)) : n, channels: [])) }) else { return }
        guard lists.count > had else { return say(t("lists_full")) } // the core keeps 200 at most
        open = lists.count - 1
    }

    func rename(_ i: Int, _ name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        guard !n.isEmpty, lists.indices.contains(i) else { return }
        await edit { $0[i].name = n }
    }

    func delete(_ i: Int) async {
        guard lists.indices.contains(i) else { return }
        guard await edit({ $0.remove(at: i) }) else { return }
        if open >= lists.count { open = max(0, lists.count - 1) }
        say(t("list_deleted"))
    }

    func setSource(_ i: Int, _ link: String) async {
        guard lists.indices.contains(i) else { return }
        let l = link.trimmingCharacters(in: .whitespaces)
        guard l.isEmpty || isWebLink(l) else { return say(t("fetch_bad_link")) } // the core would drop it
        guard await edit({ $0[i].source = l.isEmpty ? nil : l }) else { return }
        say(t(l.isEmpty ? "link_removed" : "link_saved"))
    }

    func setGuide(_ i: Int, _ link: String) async {
        guard lists.indices.contains(i) else { return }
        let l = link.trimmingCharacters(in: .whitespaces)
        guard l.isEmpty || isWebLink(l) else { return say(t("fetch_bad_link")) } // the core would drop it
        guard await edit({ $0[i].epg = l.isEmpty ? nil : l }) else { return }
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
        var shift = 0 // the open list moves with the favourites coming or going
        if ls.first?.isFav == true, let i = ls[0].channels.firstIndex(where: { $0.id == c.id }) {
            ls[0].channels.remove(at: i)
            if ls[0].channels.isEmpty {
                ls.removeFirst()
                if open > 0 { shift = -1 }
            }
            say(t("fav_removed", c.title))
        } else {
            if ls.first?.isFav != true {
                ls.insert(ChannelList(name: t("favorites"), channels: [], fav: true), at: 0)
                if !lists.isEmpty { shift = 1 }
            }
            ls[0].channels.append(ListChannel(id: c.id, name: c.name, logo: c.logo, tvg: c.tvg))
            if ls[0].epg == nil, let epg = list?.epg { ls[0].epg = epg } // the guide of the first list a favourite came from
            say(t("fav_added", c.title))
        }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        open += shift // with the lists, before anything redraws: the same list stays open
        if !(await save(ls)) { open = max(0, min(open - shift, lists.count - 1)) } // the lists went back: so does the open one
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
        let name = lists[i].name
        guard await edit({ $0[i].channels.append(c) }) else { return }
        say(t("saved_to", name))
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
            try await Task.sleep(nanoseconds: 400_000_000) // throws when the screen asking goes away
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
        let had = ls.count
        ls.append(ChannelList(name: name, channels: found.channels, source: found.source, epg: found.epg))
        guard await save(ls) else { return t("lists_not_saved") }
        guard lists.count > had else { return t("lists_full") } // the core keeps 200 at most
        open = lists.count - 1
        return t("added", Int64(found.channels.count), Int64(found.channels.count), name)
    }

    /// Downloads list i's link again and takes its channels as they are there
    /// now, keeping a name or logo given here to a channel the link leaves without.
    func update(_ i: Int) async {
        guard lists.indices.contains(i), let src = lists[i].source else { return }
        let name = lists[i].name
        say(t("updating", name))
        do {
            let r = try await fetch(src)
            guard !r.channels.isEmpty else { return say(t("update_empty")) }
            // The download takes a while: the list may have moved, or gone, since.
            // Two lists from one link have one name: the one asked stays first choice.
            let same = { (l: ChannelList) in l.name == name && l.source == src }
            guard let i = lists.indices.contains(i) && same(lists[i]) ? i : lists.firstIndex(where: same) else { return }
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
        } catch is CancellationError {
            // The screen that asked went away: nothing to say.
        } catch {
            say((error as? ListError)?.text ?? error.localizedDescription)
        }
    }

    // MARK: Backup

    /// Every list in a file to take to another device; nil if it could not be written.
    func exportBackup() async -> URL? {
        struct Req: Encodable { let export = true }
        struct Reply: Decodable { let backup: String? }
        await saved() // the last change is in the file too
        guard let text = decode(Reply.self, await core(Req()))?.backup else { return nil }
        let day = Date().formatted(.iso8601.year().month().day())
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("swarm-lists-\(day).json")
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
            let error: String?
        }
        // In the line of saves: the core joins the backup to the lists as
        // stored, and no save may write the lists from before it after it.
        changes += 1 // a save still answering must not undo this
        let before = saving
        let task = Task { () -> Reply? in
            _ = await before?.value
            return decode(Reply.self, await core(Req(restore: text)))
        }
        saving = Task { await task.value?.lists != nil }
        guard let r = await task.value else { return t("backup_bad") }
        guard let stored = r.lists else {
            // Not a backup, or one that could not be stored: they are told apart.
            return (r.error ?? "").hasPrefix("That file is not") || r.error == nil ? t("backup_bad") : t("lists_not_saved")
        }
        let opened = current?.name
        lists = stored
        keepCopy(stored)
        // The same list stays open, though favourites coming first move the rest.
        open = opened.flatMap { n in lists.firstIndex { $0.name == n } } ?? (lists.indices.contains(open) ? open : 0)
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
        // Each at its own pace: the signal checks every 2 s while it asks,
        // the guide (which sends the whole list) only while it loads.
        var guideAt = Date.distantPast, guideBusy = false
        var liveAt = Date.distantPast, liveBusy = false
        while !Task.isCancelled {
            let l = list()
            let now = Date()
            let askGuide = guideBusy || now.timeIntervalSince(guideAt) >= 30
            let askLive = liveBusy || now.timeIntervalSince(liveAt) >= 30
            if askGuide { guideAt = now; guideBusy = await refreshGuide(l) }
            if Task.isCancelled { return }
            if askLive { liveAt = now; liveBusy = await refreshLive(l?.channels.map(\.id) ?? []) }
            try? await Task.sleep(nanoseconds: guideBusy || liveBusy ? 2_000_000_000 : 5_000_000_000)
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
        // The screen asking went away (another list now): this answer is not for it.
        if Task.isCancelled { return false }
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
        let data = await core(Req(status: Array(ids.prefix(2000)))) // all the core asks about (statusMaxAsk)
        guard let r = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return false }
        var m = live
        // A channel asked about and not in the answer is not known now: no dot.
        let st = r["st"] as? [String: [Any]] ?? [:]
        for id in ids.prefix(2000) where st[id] == nil { m[id] = nil }
        for (id, v) in st {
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
                 "That download is gone.": "fetch_failed",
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
                 ("the guide link cannot be opened", "guide_cant_open"),
                 ("the guide is not a valid zip file", "guide_bad_zip"),
                 ("the guide's zip file is empty", "guide_zip_empty"),
                 ("the guide is not a valid gzip file", "guide_bad_gzip"),
                 ("the guide could not be downloaded", "guide_no_download")]
    for (start, key) in known where e.hasPrefix(start) { return t(key) }
    if e.hasPrefix("the guide link is not an XMLTV guide") { return t("guide_not_xml") }
    if e.hasPrefix("the guide is in "), e.hasSuffix(", which is not read") {
        return t("guide_format", String(e.dropFirst("the guide is in ".count).dropLast(", which is not read".count)))
    }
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
