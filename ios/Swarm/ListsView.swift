import SwiftUI

/// The Channels tab: the open list's channels by group, with their logos,
/// what each shows now and their signal; a menu to pick the list and one to
/// manage it.
struct ListsView: View {
    @EnvironmentObject private var app: AppModel
    @State private var query = ""
    @State private var search = Search()
    @State private var importing = false
    @State private var info = false
    @State private var editing = false
    @State private var ask: Ask?
    @State private var text = ""
    @State private var confirmDelete = false
    @State private var deleting: ChannelList? // the one asked about
    @State private var shared: ShareFile?

    /// Which text an alert asks for, and of which list: the one open when it
    /// was asked, whatever happens to the lists meanwhile.
    enum Ask: Identifiable {
        case newList
        case rename(ChannelList.ID), link(ChannelList.ID), guide(ChannelList.ID)
        case renameChannel(String, in: ChannelList.ID)
        var id: String { "\(self)" }
    }

    var body: some View {
        NavigationStack {
            Group {
                if let l = app.current {
                    channels(l)
                } else {
                    empty
                }
            }
            .background(Color.bg.ignoresSafeArea())
            .toolbar {
                ToolbarItem(placement: .principal) { picker }
                ToolbarItem(placement: .navigationBarTrailing) { menu }
                if editing {
                    ToolbarItem(placement: .navigationBarLeading) {
                        Button(t("done")) { editing = false }.font(.outfit(.body, .semibold))
                    }
                }
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Color.bg, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbarColorScheme(.dark, for: .navigationBar)
            .environment(\.editMode, .constant(editing ? .active : .inactive))
        }
        .sheet(isPresented: $importing) { ImportSheet() }
        .sheet(isPresented: $info) { ListInfoView() }
        .sheet(item: $shared, onDismiss: clearShared) { ShareSheet(items: [$0.url]) }
        .alert(askTitle, isPresented: Binding(get: { ask != nil }, set: { if !$0 { ask = nil } }), presenting: ask) { a in
            TextField(askPlaceholder(a), text: $text)
                .autocorrectionDisabled()
                .textInputAutocapitalization(isLink(a) ? .never : .sentences)
                .keyboardType(isLink(a) ? .URL : .default)
            Button(t("cancel"), role: .cancel) {}
            Button(t("save")) { answer(a) }
        } message: { a in
            Text(askMessage(a))
        }
        .confirmationDialog(t("delete_ask", deleting?.name ?? "", Int64(deleting?.channels.count ?? 0)),
                            isPresented: $confirmDelete, titleVisibility: .visible) {
            Button(t("delete"), role: .destructive) {
                if let l = deleting { Task { await app.delete(l.id) } }
            }
        }
        // The guide and the signal stay fresh while this tab shows.
        // Not while a channel plays: the player keeps its own list fresh.
        // A new guide link loads at once, not at the next half minute.
        .task(id: "\(app.open) \(app.playing == nil) \(app.current?.epg ?? "")") {
            guard app.playing == nil else { return }
            let model = app
            await model.watch { model.current }
        }
    }

    // MARK: The list

    private func channels(_ l: ChannelList) -> some View {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        let groups = app.groups(l)
        let named = groups.count > 1 || groups.first?.key.isEmpty == false
        return List {
            if let msg = guideLine(l) {
                Text(msg).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                    .listRowBackground(Color.bg).listRowSeparator(.hidden)
            }
            if l.channels.isEmpty {
                VStack(spacing: 12) {
                    Text(t("list_empty")).font(.outfit(.body)).foregroundStyle(Color.muted).multilineTextAlignment(.center)
                    Button(t("import_act")) { importing = true }.buttonStyle(AccentButton()).frame(maxWidth: 260)
                }
                .frame(maxWidth: .infinity).padding(.vertical, 40)
                .listRowBackground(Color.bg).listRowSeparator(.hidden)
            } else if !q.isEmpty {
                // A search shows every match, whatever group it is in.
                let found = search.find(q, in: l.channels, now: app.now)
                if found.isEmpty {
                    Text(t("no_matches")).font(.outfit(.body)).foregroundStyle(Color.muted)
                        .listRowBackground(Color.bg).listRowSeparator(.hidden)
                }
                ForEach(found) { row($0, l) }
            } else if !named || editing {
                ForEach(l.channels) { row($0, l) }
                    .onMove { from, to in Task { await app.move(from: from, to: to, in: l) } }
            } else {
                ForEach(groups) { g in
                    let open = app.isOpen(g.key, in: l)
                    Section {
                        if open { ForEach(g.items) { row($0, l) } }
                    } header: {
                        groupHeader(g, open: open, list: l)
                    }
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .scrollDismissesKeyboard(.immediately)
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .automatic), prompt: t("search"))
        .refreshable { if l.source != nil { await app.update(l.id) } }
    }

    /// The last search, kept: the screen redraws often (the signal, the
    /// guide), and a list can hold thousands.
    private final class Search {
        private var q = "", channels: [ListChannel] = [], now: [String: OnNow] = [:]
        private var text: [String] = [] // each channel's name and group, in lower case
        private var found: [ListChannel] = []

        func find(_ q: String, in channels: [ListChannel], now: [String: OnNow]) -> [ListChannel] {
            let same = channels == self.channels // the same array is equal at once
            if same && q == self.q && now == self.now { return found }
            if !same { text = channels.map { ($0.name + "\n" + ($0.group ?? "")).lowercased() } }
            (self.q, self.channels, self.now) = (q, channels, now)
            found = zip(channels, text).filter { c, text in
                text.contains(q) || c.id.hasPrefix(q) || now[c.id]?.t.lowercased().contains(q) == true
            }.map(\.0)
            return found
        }
    }

    private func groupHeader(_ g: ChannelGroup, open: Bool, list: ChannelList) -> some View {
        Button {
            withAnimation(.easeInOut(duration: 0.2)) { app.toggle(g.key, in: list) }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "chevron.right").font(.system(size: 13, weight: .semibold))
                    .rotationEffect(.degrees(open ? 90 : 0))
                Text(g.name.isEmpty ? t("no_group") : g.name).font(.outfit(.subheadline, .semibold))
                    .foregroundStyle(open ? Color.ink : Color.muted).lineLimit(1)
                Spacer()
                Text("\(g.items.count)").font(.outfit(.footnote).monospacedDigit()).foregroundStyle(Color.muted)
            }
            .padding(.vertical, 8).padding(.horizontal, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(Color.muted)
        .textCase(nil)
        .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 16))
        .background(Color.bg)
        .accessibilityLabel(t(open ? "group_close" : "group_open", g.name.isEmpty ? t("no_group") : g.name))
    }

    private func row(_ c: ListChannel, _ l: ChannelList) -> some View {
        ChannelRow(channel: c, now: app.now[c.id], live: app.live[c.id], fav: app.isFav(c.id)) {
            Task { await app.toggleFav(c, from: l) }
        }
        .contentShape(Rectangle())
        .onTapGesture { if !editing { app.playing = c.id } }
        .onAppear { app.appeared(c.id) }
        .onDisappear { app.disappeared(c.id) }
        .listRowBackground(Color.bg)
        .listRowSeparatorTint(Color.line)
        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 8))
        .swipeActions(edge: .trailing) {
            Button(role: .destructive) { Task { await app.remove(c.id, from: l.id) } } label: {
                Label(t("remove"), systemImage: "trash")
            }
        }
        .swipeActions(edge: .leading) {
            Button { Task { await app.toggleFav(c, from: l) } } label: {
                Label(t(app.isFav(c.id) ? "fav_remove" : "fav_add"), systemImage: app.isFav(c.id) ? "star.slash" : "star")
            }
            .tint(.accent)
        }
        .contextMenu {
            Button { app.playing = c.id } label: { Label(t("watch"), systemImage: "play") }
            Button { Task { await app.toggleFav(c, from: l) } } label: {
                Label(t(app.isFav(c.id) ? "fav_remove" : "fav_add"), systemImage: app.isFav(c.id) ? "star.slash" : "star")
            }
            Button {
                UIPasteboard.general.string = aceLink(c.id)
                app.say(t("recent_copied"))
            } label: { Label(t("copy_link"), systemImage: "link") }
            if !l.isFav {
                Button { text = c.name; ask = .renameChannel(c.id, in: l.id) } label: { Label(t("rename"), systemImage: "pencil") }
            }
            Button(role: .destructive) { Task { await app.remove(c.id, from: l.id) } } label: {
                Label(t("remove"), systemImage: "trash")
            }
        }
    }

    /// What the guide says when it shows nothing: loading, or why it failed.
    private func guideLine(_ l: ChannelList) -> String? {
        guard l.epg != nil else { return nil }
        if app.guideLoading { return t("guide_loading") }
        if let e = app.guideError { return t("guide_failed", e) }
        return nil
    }

    // MARK: No lists yet

    private var empty: some View {
        VStack(spacing: 16) {
            Image(systemName: "list.bullet.rectangle").font(.system(size: 52)).foregroundStyle(Color.accent)
            Text(t("lists_none_title")).font(.outfit(.title3, .semibold)).foregroundStyle(Color.ink)
            Text(t("lists_none")).font(.outfit(.body)).foregroundStyle(Color.muted).multilineTextAlignment(.center)
            Button(t("import_act")) { importing = true }.buttonStyle(AccentButton())
            Button(t("new_list")) { text = ""; ask = .newList }
                .font(.outfit(.body, .semibold)).foregroundStyle(Color.accent).frame(minHeight: 44)
        }
        .frame(maxWidth: 360)
        .padding(32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    // MARK: Menus

    private var picker: some View {
        Menu {
            Picker(t("list"), selection: $app.open) {
                ForEach(Array(app.lists.enumerated()), id: \.offset) { i, l in
                    Label("\(l.name) (\(l.channels.count))", systemImage: l.isFav ? "star.fill" : "list.bullet").tag(i)
                }
            }
            Divider()
            Button { text = ""; ask = .newList } label: { Label(t("new_list"), systemImage: "plus") }
        } label: {
            HStack(spacing: 4) {
                Text(app.current?.name ?? t("lists_tab")).font(.outfit(.headline, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
                if !app.lists.isEmpty {
                    Image(systemName: "chevron.down").font(.system(size: 12, weight: .bold)).foregroundStyle(Color.muted)
                }
            }
        }
        .accessibilityLabel(t("list"))
    }

    private var menu: some View {
        Menu {
            Button { importing = true } label: { Label(t("import_act"), systemImage: "square.and.arrow.down") }
            Button { text = ""; ask = .newList } label: { Label(t("new_list"), systemImage: "plus") }
            if let l = app.current {
                Divider()
                if l.source != nil {
                    Button { Task { await app.update(l.id) } } label: { Label(t("update"), systemImage: "arrow.clockwise") }
                }
                Button { info = true } label: { Label(t("info_act"), systemImage: "info.circle") }
                if !l.isFav {
                    Button { text = l.source ?? ""; ask = .link(l.id) } label: { Label(t("link_act"), systemImage: "link") }
                }
                Button { text = l.epg ?? ""; ask = .guide(l.id) } label: { Label(t("guide_act"), systemImage: "calendar") }
                Button { editing.toggle() } label: { Label(t("reorder"), systemImage: "arrow.up.arrow.down") }
                Button { share(l) } label: { Label(t("share_m3u"), systemImage: "square.and.arrow.up") }
                if !l.isFav {
                    Button { text = l.name; ask = .rename(l.id) } label: { Label(t("rename"), systemImage: "pencil") }
                }
                Button(role: .destructive) { deleting = l; confirmDelete = true } label: { Label(t("delete"), systemImage: "trash") }
            }
        } label: {
            Image(systemName: "ellipsis.circle").font(.system(size: 20)).frame(minWidth: 44, minHeight: 44)
        }
        .foregroundStyle(Color.accent)
        .accessibilityLabel(t("list_options"))
    }

    private func share(_ l: ChannelList) {
        Task {
            if let url = await m3uFile(l) { shared = ShareFile(url: url) } else { app.say(t("share_failed")) }
        }
    }

    // MARK: Asking for a text

    private func isLink(_ a: Ask) -> Bool {
        switch a {
        case .link, .guide: true
        default: false
        }
    }

    private var askTitle: String {
        switch ask {
        case .newList: t("new_list")
        case .rename: t("rename_title")
        case .link: t("link_act")
        case .guide: t("guide_act")
        case .renameChannel: t("rename_channel")
        case nil: ""
        }
    }

    private func askPlaceholder(_ a: Ask) -> String {
        switch a {
        case .newList, .rename: t("list_name")
        case .link: t("link_field")
        case .guide: t("guide_field")
        case .renameChannel: t("channel_name")
        }
    }

    private func askMessage(_ a: Ask) -> String {
        let name = app.current?.name ?? ""
        return switch a {
        case .newList: t("new_list_help")
        case .rename, .renameChannel: ""
        case .link: t("link_title", name)
        case .guide: t("guide_title", name)
        }
    }

    private func answer(_ a: Ask) {
        let v = text
        Task {
            switch a {
            case .newList: await app.newList(v)
            case let .rename(l): await app.rename(l, v)
            case let .link(l): await app.setSource(l, v)
            case let .guide(l): await app.setGuide(l, v)
            case let .renameChannel(id, l): await app.renameChannel(id, in: l, to: v)
            }
        }
    }
}

/// One channel: its logo and signal, its name, and what it shows now.
struct ChannelRow: View {
    let channel: ListChannel
    let now: OnNow?
    let live: Live?
    let fav: Bool
    var onStar: (() -> Void)?

    var body: some View {
        HStack(spacing: 12) {
            LogoView(link: channel.logo, name: channel.name, live: live)
            VStack(alignment: .leading, spacing: 3) {
                Text(channel.title).font(.outfit(.body, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
                if let now {
                    Text(now.t).font(.outfit(.footnote)).foregroundStyle(Color.text).lineLimit(1)
                    ProgressBar(value: now.progress()).frame(height: 3).padding(.top, 2)
                } else {
                    Text(channel.group.flatMap { $0.isEmpty ? nil : $0 } ?? shortId(channel.id))
                        .font(.outfit(.footnote)).foregroundStyle(Color.muted).lineLimit(1)
                }
            }
            Spacer(minLength: 4)
            if let onStar {
                Button(action: onStar) {
                    Image(systemName: fav ? "star.fill" : "star").font(.system(size: 18))
                        .foregroundStyle(fav ? Color.accent : Color.muted)
                        .frame(width: 44, height: 44)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(t(fav ? "fav_remove" : "fav_add"))
            }
        }
        .accessibilityElement(children: .combine)
    }
}

/// A thin bar of how far a show is.
struct ProgressBar: View {
    let value: Double

    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Color.line)
                Capsule().fill(Color.accent).frame(width: g.size.width * value)
            }
        }
    }
}

/// The system's share sheet.
struct ShareSheet: UIViewControllerRepresentable {
    let items: [Any]

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }

    func updateUIViewController(_ vc: UIActivityViewController, context: Context) {}
}
