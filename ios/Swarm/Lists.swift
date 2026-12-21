import Combine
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
struct ChannelList: Codable, Identifiable {
    var name: String
    var channels: [ListChannel]
    var source: String?
    var epg: String?
    var fav: Bool?
    /// What the link held when the channels were last taken from it (core/lists).
    var mark: String?
    /// Tells the list from the others while the app runs, wherever it moves
    /// and whatever it is called. Not stored: the core would drop it.
    var id = UUID()

    private enum CodingKeys: String, CodingKey { case name, channels, source, epg, fav, mark }

    var isFav: Bool { fav == true }
}

extension [ChannelList] {
    func at(_ id: ChannelList.ID) -> Int? { firstIndex { $0.id == id } }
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
    let mark: String?
    let same: Bool?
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
    var mark: String? // what the link holds (ChannelList.mark)
}

/// Calls the core off the main thread: what it does may take a moment (a
/// file, a lock), never the network, which it runs apart.
private func core(_ request: some Encodable) async -> Data {
    let body = (try? JSONEncoder().encode(request)).map { String(decoding: $0, as: UTF8.self) } ?? "{}"
    let reply = await Task.detached(priority: .userInitiated) { MobileLists(dataDir, body) }.value
    return Data(reply.utf8)
}

/// Off the main thread too (async, of no actor): every list is megabytes.
private func decode<T: Decodable>(_ type: T.Type, _ data: Data) async -> T? { try? JSONDecoder().decode(type, from: data) }

// MARK: - The app's state

/// The lists, the list open, and what is playing: one for the whole app.
@MainActor
final class AppModel: ObservableObject {
    @Published private(set) var lists: [ChannelList] = [] {
        didSet {
            let ids = Set(lists.map(\.id))
            groupCache = groupCache.filter { ids.contains($0.key) }
        }
    }
    @Published var open: Int {
        didSet { UserDefaults.standard.set(open, forKey: "open_list") }
    }
    /// The channel playing, nil when none.
    @Published var playing: String?
    /// Channels from links opened while the player is up, which changes to them.
    let links = PassthroughSubject<String, Never>()
    /// The open list's guide: what each channel shows now, by id.
    @Published private(set) var now: [String: OnNow] = [:]
    @Published private(set) var guideInfo: GuideInfo?
    @Published private(set) var guideError: String?
    @Published private(set) var guideLoading = false
    /// Signal by channel id, for whatever list was asked last.
    @Published private(set) var live: [String: Live] = [:]
    @Published private(set) var liveChecking = false
    /// The channels whose rows are on screen: finding out a signal dials
    /// peers, so only theirs are asked about.
    private var drawn: [String: Int] = [:]
    private var liveSoon = false // a channel came on screen: ask at the next turn

    func appeared(_ id: String) {
        drawn[id, default: 0] += 1
        if live[id] == nil { liveSoon = true }
    }

    func disappeared(_ id: String) {
        guard let n = drawn[id] else { return }
        drawn[id] = n > 1 ? n - 1 : nil
    }
    /// A short message at the bottom of the screen.
    @Published var toast: String?
    /// The groups the viewer opened, by list name and group key.
    @Published private var openGroups: Set<String>

    private var toastTask: Task<Void, Never>?
    /// The lists as the core last stored them.
    private var stored: [ChannelList]
    /// The changes not stored yet, oldest first: `lists` is `stored` with them.
    private var waiting: [(inout [ChannelList]) -> Void] = []
    /// The saves and restores, one after another, in the order they were asked.
    private var saving: Task<Void, Never>?
    /// Each list's groups, worked out once per change of its channels: the
    /// screens redraw often (the signal, the guide), and a list can hold thousands.
    private var groupCache: [ChannelList.ID: (of: [ListChannel], groups: [ChannelGroup])] = [:]

    func groups(_ l: ChannelList) -> [ChannelGroup] {
        // The same array is equal at once, without looking at its channels.
        // One read again with nothing changed keeps its groups, under the new array.
        let kept = groupCache[l.id]
        let g = kept?.of == l.channels ? kept!.groups : grouped(l.channels)
        groupCache[l.id] = (l.channels, g)
        return g
    }

    init() {
        open = UserDefaults.standard.integer(forKey: "open_list")
        openGroups = Set(UserDefaults.standard.stringArray(forKey: "open_groups") ?? [])
        stored = Self.load()
        lists = stored
        if !lists.indices.contains(open) { open = 0 }
        if !FileManager.default.fileExists(atPath: Self.copy.path), !lists.isEmpty { keepCopy(lists) }
    }

    // MARK: The copy in the phone's backup

    /// The lists, again, where the phone's backup (iCloud, the computer) takes
    /// them: the core's folder stays out of it, as it holds the WARP account.
    /// A phone restored from a backup gets its lists back from here.
    private static let copy: URL = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("lists.json")

    /// The lists at launch. The copy comes back when the core has none: a
    /// restored phone, or a lists.json that no longer reads. Lists the viewer
    /// deleted are not in the copy either.
    private static func load() -> [ChannelList] {
        let ls = (try? JSONDecoder().decode([ChannelList].self, from: Data(MobileLoadLists(dataDir).utf8))) ?? []
        guard ls.isEmpty, let data = try? Data(contentsOf: copy),
              let kept = try? JSONDecoder().decode([ChannelList].self, from: data), !kept.isEmpty else { return ls }
        // Through the core, which checks the lists as it stores them. If it
        // cannot, they still show, and the next save tries again.
        let reply = MobileLists(dataDir, "{\"save\":" + String(decoding: data, as: UTF8.self) + "}")
        return (try? JSONDecoder().decode(ListsReply.self, from: Data(reply.utf8)))?.lists ?? kept
    }

    private func keepCopy(_ ls: [ChannelList]) {
        let url = Self.copy
        Self.copying.async { try? JSONEncoder().encode(ls).write(to: url, options: .atomic) }
    }

    /// One write after another: the last change is the copy that stays.
    private static let copying = DispatchQueue(label: "swarm.lists-copy", qos: .utility)

    var current: ChannelList? { lists.indices.contains(open) ? lists[open] : nil }
    var favs: ChannelList? { lists.first?.isFav == true ? lists[0] : nil }

    func list(_ id: ChannelList.ID) -> ChannelList? { lists.first { $0.id == id } }

    /// Opens the list, if it is still there.
    private func open(_ id: ChannelList.ID) { if let i = lists.at(id) { open = i } }

    func say(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(nanoseconds: 2_500_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }

    /// Puts the lists on screen: as stored, with the changes still waiting on
    /// top. The list open stays open wherever it is now.
    private func show() {
        let opened = current?.id
        var ls = stored
        for change in waiting { change(&ls) }
        lists = ls
        let i = opened.flatMap(ls.at) ?? max(0, min(open, ls.count - 1))
        if i != open { open = i }
    }

    /// Changes the lists: on screen at once, and stored when its turn comes.
    /// There the change is made again, to the lists as stored by then: one
    /// made while a backup comes in does not undo the backup. So a change
    /// finds its list by id, never by a place taken before. Returns the lists
    /// as the core stored them; nil (and a message, and the lists without the
    /// change) if it could not.
    @discardableResult
    private func edit(_ change: @escaping (inout [ChannelList]) -> Void) async -> [ChannelList]? {
        struct Req: Encodable { let save: [ChannelList] }
        waiting.append(change)
        show()
        let before = saving
        let task = Task { () -> [ChannelList]? in
            await before?.value
            var ls = stored
            change(&ls)
            let r = await decode(ListsReply.self, core(Req(save: ls)))
            waiting.removeFirst() // this one: they are stored in order
            defer { show() }
            guard let got = r?.lists else {
                say(t("lists_not_saved")) // the core's reason is in English, and technical
                return nil
            }
            stored = Self.known(got, from: ls)
            keepCopy(stored)
            return stored
        }
        saving = Task { _ = await task.value }
        return await task.value
    }

    /// Changes one list, if it is still there when its turn comes.
    @discardableResult
    private func edit(_ id: ChannelList.ID, _ change: @escaping (inout ChannelList) -> Void) async -> [ChannelList]? {
        await edit { ls in if let i = ls.at(id) { change(&ls[i]) } }
    }

    /// The core's answer with the ids of the lists it was made from: they come
    /// back in their order, with new ones after them, except favourites a
    /// backup brought, which go first.
    private static func known(_ got: [ChannelList], from old: [ChannelList]) -> [ChannelList] {
        var ls = got
        let shift = got.first?.isFav == true && old.first?.isFav != true ? 1 : 0
        for (i, l) in old.enumerated() where ls.indices.contains(i + shift) { ls[i + shift].id = l.id }
        return ls
    }

    // MARK: Lists

    func newList(_ name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        let l = ChannelList(name: n.isEmpty ? t("list_default", Int64(lists.count + 1)) : n, channels: [])
        guard let now = await edit({ $0.append(l) }) else { return }
        guard now.at(l.id) != nil else { return say(t("lists_full")) } // the core keeps 200 at most
        open(l.id)
    }

    func rename(_ id: ChannelList.ID, _ name: String) async {
        let n = name.split(whereSeparator: \.isWhitespace).joined(separator: " ") // as the core keeps it
        guard !n.isEmpty, let old = list(id)?.name, n != old else { return }
        // Its open groups are kept by its name: they stay open under the new one.
        let was = openGroups.filter { $0.hasPrefix(old + "\u{1}") }
        openGroups.formUnion(was.map { n + $0.dropFirst(old.count) })
        guard await edit(id, { $0.name = n }) != nil else { return }
        if !lists.contains(where: { $0.name == old }) { openGroups.subtract(was) }
        keepOpenGroups()
    }

    func delete(_ id: ChannelList.ID) async {
        guard await edit({ $0.removeAll { $0.id == id } }) != nil else { return }
        say(t("list_deleted"))
    }

    func setSource(_ id: ChannelList.ID, _ link: String) async {
        let l = link.trimmingCharacters(in: .whitespaces)
        guard l.isEmpty || isWebLink(l) else { return say(t("fetch_bad_link")) } // the core would drop it
        guard await edit(id, { $0.source = l.isEmpty ? nil : l }) != nil else { return }
        say(t(l.isEmpty ? "link_removed" : "link_saved"))
    }

    func setGuide(_ id: ChannelList.ID, _ link: String) async {
        let l = link.trimmingCharacters(in: .whitespaces)
        guard l.isEmpty || isWebLink(l) else { return say(t("fetch_bad_link")) } // the core would drop it
        // Another guide: what the old one says goes now, before the new one
        // is asked. The same one saved again keeps its programmes.
        if current?.id == id, l != current?.epg ?? "" {
            now = [:]
            guideInfo = nil
            guideError = nil
        }
        guard await edit(id, { $0.epg = l.isEmpty ? nil : l }) != nil else { return }
        say(t(l.isEmpty ? "guide_removed" : "guide_saved"))
    }

    /// Moves channels of the list as the screen showed it. By their ids, and
    /// the one they go before: the places may be others when it is stored.
    func move(from: IndexSet, to: Int, in l: ChannelList) async {
        let ids = Set(from.map { l.channels[$0].id })
        let next = l.channels[to...].first { !ids.contains($0.id) }?.id // nil: to the end
        await edit(l.id) { l in
            let moved = l.channels.filter { ids.contains($0.id) }
            l.channels.removeAll { ids.contains($0.id) }
            l.channels.insert(contentsOf: moved, at: l.channels.firstIndex { $0.id == next } ?? l.channels.count)
        }
    }

    // MARK: Channels

    func isFav(_ id: String) -> Bool { favs?.channels.contains { $0.id == id } == true }

    /// Stars or unstars a channel: the favourites are a list of their own,
    /// first, that goes away with its last channel.
    func toggleFav(_ c: ListChannel, from list: ChannelList? = nil) async {
        let on = !isFav(c.id)
        say(t(on ? "fav_added" : "fav_removed", c.title))
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        let new = ChannelList(name: t("favorites"), channels: [], fav: true)
        await edit { ls in
            if on {
                if ls.first?.isFav != true { ls.insert(new, at: 0) }
                if ls[0].epg == nil, let epg = list?.epg { ls[0].epg = epg } // the guide of the first list a favourite came from
                if ls[0].channels.contains(where: { $0.id == c.id }) { return } // a backup brought it
                ls[0].channels.append(ListChannel(id: c.id, name: c.name, logo: c.logo, tvg: c.tvg))
            } else if ls.first?.isFav == true {
                ls[0].channels.removeAll { $0.id == c.id }
                if ls[0].channels.isEmpty { ls.removeFirst() }
            }
        }
    }

    func renameChannel(_ channel: String, in id: ChannelList.ID, to name: String) async {
        let n = name.trimmingCharacters(in: .whitespaces)
        await edit(id) { l in
            if let j = l.channels.firstIndex(where: { $0.id == channel }) { l.channels[j].name = n }
        }
    }

    func remove(_ channel: String, from id: ChannelList.ID) async {
        if let l = list(id), l.isFav, let c = l.channels.first(where: { $0.id == channel }) {
            return await toggleFav(c)
        }
        await edit(id) { $0.channels.removeAll { $0.id == channel } }
    }

    /// Adds a channel to a list, unless it is there already.
    func add(_ c: ListChannel, to l: ChannelList) async {
        guard let l = list(l.id) else { return }
        guard !l.channels.contains(where: { $0.id == c.id }) else { return say(t("already_in", l.name)) }
        guard await edit(l.id, { l in
            if !l.channels.contains(where: { $0.id == c.id }) { l.channels.append(c) }
        }) != nil else { return }
        say(t("saved_to", l.name))
    }

    // MARK: Importing

    /// The channels in a pasted text: an M3U, or links and ids one per line.
    func parse(_ text: String) async -> FoundList {
        struct Req: Encodable { let parse: String }
        let r = await decode(ParseReply.self, core(Req(parse: text)))
        return FoundList(channels: r?.channels ?? [], epg: r?.epg)
    }

    /// Downloads the list at link; throws a message in the viewer's language.
    func fetch(_ link: String) async throws -> FoundList {
        try await fetch(link, unless: nil) ?? FoundList(channels: [])
    }

    /// The same; nil if the link still holds what mark (a list's) says.
    private func fetch(_ link: String, unless mark: String?) async throws -> FoundList? {
        struct Req: Encodable { let fetch: String; let mark: String? }
        struct Poll: Encodable { let poll: Int }
        let start = await decode(TicketReply.self, core(Req(fetch: link, mark: mark)))
        guard let ticket = start?.ticket else { throw ListError(listError(start?.error ?? "")) }
        while true {
            try await Task.sleep(nanoseconds: 400_000_000) // throws when the screen asking goes away
            guard let r = await decode(PollReply.self, core(Poll(poll: ticket))) else { continue }
            if r.pending == true { continue }
            if let e = r.error { throw ListError(listError(e)) }
            if r.same == true { return nil }
            return FoundList(channels: r.channels ?? [], name: r.name, epg: r.epg, source: link, mark: r.mark)
        }
    }

    /// Saves what was found: as a new list, or added to list `into`. Returns
    /// a message for the viewer; throws one when it was not saved.
    func keep(_ found: FoundList, into: ChannelList.ID?) async throws -> String {
        let all = Int64(found.channels.count)
        if let into, list(into) != nil {
            var had = 0, fresh = 0
            let now = await edit(into) { l in
                let ids = Set(l.channels.map(\.id))
                let new = found.channels.filter { !ids.contains($0.id) }
                (had, fresh) = (l.channels.count, new.count)
                l.channels += new
                if l.source == nil, ids.isEmpty { (l.source, l.mark) = (found.source, found.mark) }
                if l.epg == nil { l.epg = found.epg }
            }
            guard let l = now?.first(where: { $0.id == into }) else { throw ListError(t("lists_not_saved")) }
            open(into)
            // As stored: a list holds 5000 channels at most, the core drops the rest.
            return fresh == 0 ? t("all_there") : t("added", Int64(l.channels.count - had), all, l.name)
        }
        let name = found.name.flatMap { $0.isEmpty ? nil : $0 } ?? t("list_default", Int64(lists.count + 1))
        let new = ChannelList(name: name, channels: found.channels, source: found.source, epg: found.epg, mark: found.mark)
        guard let now = await edit({ $0.append(new) }) else { throw ListError(t("lists_not_saved")) }
        guard let l = now.first(where: { $0.id == new.id }) else { throw ListError(t("lists_full")) } // the core keeps 200 at most
        open(l.id)
        return t("added", Int64(l.channels.count), all, l.name)
    }

    /// Downloads a list's link again and takes its channels as they are there
    /// now, keeping a name or logo given here to a channel the link leaves without.
    /// quiet, as for many at once: only what changed is said, and a list whose
    /// link holds what it held is left alone, with what the viewer changed in
    /// it. Returns why it failed.
    @discardableResult
    func update(_ id: ChannelList.ID, quiet: Bool = false) async -> String? {
        guard let l = list(id), let src = l.source else { return nil }
        if !quiet { say(t("updating", l.name)) }
        do {
            guard let r = try await fetch(src, unless: quiet ? l.mark : nil) else { return nil }
            guard !r.channels.isEmpty else { throw ListError(t("update_empty")) }
            // The download takes a while: the list may have gone, or have another link, since.
            guard list(id)?.source == src else { return nil }
            let ids = Set(r.channels.map(\.id))
            var fresh = 0, gone = 0
            let now = await edit(id) { l in
                let before = Dictionary(l.channels.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
                fresh = r.channels.filter { before[$0.id] == nil }.count
                gone = l.channels.filter { !ids.contains($0.id) }.count
                l.channels = r.channels.map { c in
                    let old = before[c.id]
                    return ListChannel(id: c.id, name: c.name.isEmpty ? old?.name ?? "" : c.name, group: c.group,
                                       logo: c.logo ?? old?.logo, tvg: c.tvg ?? old?.tvg)
                }
                if l.epg == nil { l.epg = r.epg }
                l.mark = r.mark
            }
            guard let l = now?.first(where: { $0.id == id }) else { return nil }
            if !quiet || fresh + gone > 0 { say(t("updated", l.name, Int64(fresh), Int64(gone), Int64(l.channels.count))) }
            return nil
        } catch is CancellationError {
            return nil // the screen that asked went away: nothing to say
        } catch {
            let why = (error as? ListError)?.text ?? error.localizedDescription
            if !quiet { say(why) }
            return why
        }
    }

    /// Updates every list that has a link, one after another: when the app
    /// starts, and after a backup, whose channels are as old as the file. A
    /// list whose link fails stays as it is, and that is said once.
    private func updateAll() async {
        var bad: String?
        for l in lists where l.source != nil {
            if let why = await update(l.id, quiet: true), bad == nil { bad = l.name + ": " + why }
        }
        if let bad { say(bad) }
    }

    private var started = false

    /// The app came to the front: the first time since it was opened anew, its
    /// lists are updated. In a task of its own, which outlives a change of app.
    func start() {
        if started { return }
        started = true
        Task { await updateAll() }
    }

    // MARK: Backup

    /// Every list in a file to take to another device; nil if it could not be written.
    func exportBackup() async -> URL? {
        struct Req: Encodable { let export = true }
        struct Reply: Decodable { let backup: String? }
        await saving?.value // the last change is in the file too
        guard let text = await decode(Reply.self, core(Req()))?.backup else { return nil }
        let day = Date().formatted(.iso8601.year().month().day())
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("swarm-lists-\(day).json")
        do { try Data(text.utf8).write(to: url, options: .atomic) } catch { return nil }
        return url
    }

    /// Joins a backup's lists to these: nothing here is lost. Returns a message.
    func restoreBackup(_ text: String) async -> String {
        do { return try await restore(text) } catch { return (error as? ListError)?.text ?? error.localizedDescription }
    }

    /// The same; throws the message when nothing came in.
    func restore(_ text: String) async throws -> String {
        struct Req: Encodable { let restore: String }
        struct Reply: Decodable {
            let lists: [ChannelList]?
            let added: Int?
            let joined: Int?
            let channels: Int?
            let error: String?
        }
        // In the line of saves: the core joins the backup to the lists as
        // stored, and a change made meanwhile is stored after, on top of it.
        let before = saving
        let task = Task { () -> Reply? in
            await before?.value
            let r = await decode(Reply.self, core(Req(restore: text)))
            if let got = r?.lists {
                stored = Self.known(got, from: stored)
                keepCopy(stored)
                show()
            }
            return r
        }
        saving = Task { _ = await task.value }
        guard let r = await task.value, r.lists != nil else {
            // Not a backup, or one that could not be stored: they are told apart.
            let error = await task.value?.error
            throw ListError(error?.hasPrefix("That file is not") ?? true ? t("backup_bad") : t("lists_not_saved"))
        }
        Task { await updateAll() } // its own: the screen that imported closes now
        return t("backup_done", Int64(r.added ?? 0), Int64(r.joined ?? 0), Int64(r.channels ?? 0))
    }

    // MARK: Groups

    func isOpen(_ group: String, in list: ChannelList) -> Bool { openGroups.contains(list.name + "\u{1}" + group) }

    func toggle(_ group: String, in list: ChannelList) {
        let k = list.name + "\u{1}" + group
        if openGroups.contains(k) { openGroups.remove(k) } else { openGroups.insert(k) }
        keepOpenGroups()
    }

    private func keepOpenGroups() { UserDefaults.standard.set(Array(openGroups), forKey: "open_groups") }

    // MARK: Guide and signal

    /// The list the player's panel shows while id plays: the open list if it
    /// has the channel, else the first that has it, else the open list.
    func panelList(for id: String) -> ChannelList? {
        if let c = current, c.channels.contains(where: { $0.id == id }) { return c }
        return lists.first { $0.channels.contains { $0.id == id } } ?? current
    }

    /// Keeps the guide and the signal of a list fresh while the caller's task
    /// lives (a screen's .task): every few seconds while they load, then
    /// every half minute. With only, the guide is asked about that channel
    /// alone: the player shows no other, and a list can hold thousands.
    func watch(only: String? = nil, _ list: @escaping () -> ChannelList?) async {
        // Each at its own pace: the signal checks every 2 s while it asks,
        // the guide (which sends the whole list) only while it loads.
        var guideAt = Date.distantPast, guideBusy = false
        var liveAt = Date.distantPast, liveBusy = false
        while !Task.isCancelled {
            let l = list()
            let now = Date()
            let askGuide = guideBusy || now.timeIntervalSince(guideAt) >= 30
            let askLive = liveBusy || liveSoon || now.timeIntervalSince(liveAt) >= 30
            if askGuide { guideAt = now; guideBusy = await refreshGuide(l, only) }
            if Task.isCancelled { return }
            if askLive {
                liveAt = now
                liveSoon = false
                liveBusy = await refreshLive(l?.channels.map(\.id).filter { drawn[$0] != nil } ?? [])
            }
            try? await Task.sleep(nanoseconds: guideBusy || liveBusy ? 2_000_000_000 : 5_000_000_000)
        }
    }

    /// Asks the guide of list l, of one channel or all; true while it loads.
    private func refreshGuide(_ l: ChannelList?, _ only: String?) async -> Bool {
        struct G: Encodable { let url: String; let channels: [ListChannel] }
        struct Req: Encodable { let guide: G }
        guard let l, let epg = l.epg, !epg.isEmpty else {
            now = [:]
            guideInfo = nil
            guideError = nil
            guideLoading = false
            return false
        }
        // While it loads, the question goes without the channels, which can be a megabyte.
        if guideLoading, await decode(GuideReply.self, core(Req(guide: G(url: epg, channels: []))))?.pending == true { return true }
        let channels = only == nil ? l.channels : l.channels.filter { $0.id == only }
        guard let r = await decode(GuideReply.self, core(Req(guide: G(url: epg, channels: channels)))) else { return false }
        // The screen asking went away (another list now): this answer is not for it.
        if Task.isCancelled { return false }
        guideLoading = r.pending == true
        if guideLoading { return true }
        guideError = r.error.map(guideErrorText)
        if only == nil { guideInfo = r.info }
        var m = only == nil ? [:] : now // of one channel: the rest stays as last known
        if let only { m[only] = nil }
        for (c, n) in zip(channels, r.now ?? []) { if let n { m[c.id] = n } }
        if m != now { now = m }
        return false
    }

    /// Asks which channels are on; true while some are being asked.
    private func refreshLive(_ ids: [String]) async -> Bool {
        struct Req: Encodable { let status: [String] }
        guard !ids.isEmpty else {
            liveChecking = false
            return false
        }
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
