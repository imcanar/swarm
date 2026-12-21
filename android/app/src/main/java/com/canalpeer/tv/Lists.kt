package com.canalpeer.tv

import android.content.Context
import android.content.SharedPreferences
import android.os.Handler
import android.os.Looper
import android.widget.Toast
import java.util.concurrent.Executors
import mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject

/** A [Msg] in the viewer's language. */
fun Context.text(m: Msg): String {
    val s = if (m.args.isEmpty()) getString(m.res) else getString(m.res, *m.args.toTypedArray())
    return m.then?.let { s + " " + text(it) } ?: s
}

fun Context.title(c: ListChannel) = c.name.ifEmpty { getString(R.string.recent_unnamed, shortId(c.id)) }

/**
 * The lists, the list open, and what the guide and the trackers say of the one
 * shown: one for the whole app, on the main thread. The core is called on threads
 * of its own: saves (and anything that reads what they wrote) one after another,
 * in the order the changes were made; the rest apart, so a guide never waits
 * behind a save. Screens [observe] it and redraw on every change.
 */
object Lists {
    private val main = Handler(Looper.getMainLooper())
    private val writes = Executors.newSingleThreadExecutor()
    private val reads = Executors.newSingleThreadExecutor()
    @android.annotation.SuppressLint("StaticFieldLeak") // the application context
    private lateinit var app: Context
    private lateinit var prefs: SharedPreferences
    private lateinit var dir: String

    var lists: List<ChannelList> = emptyList()
        private set
    var open = 0
        set(v) {
            field = v
            prefs.edit().putInt("open_list", v).apply()
        }

    /** The guide of the list watched: what each channel shows now, by id. */
    var now: Map<String, OnNow> = emptyMap()
        private set
    var guideInfo: GuideInfo? = null
        private set
    var guideError: Msg? = null
        private set
    var guideLoading = false
        private set
    /** Signal by channel id, for whatever list was asked last. */
    var live: Map<String, Live> = emptyMap()
        private set
    var liveChecking = false
        private set
    /** [id]'s signal, for a row being drawn. Finding it out dials peers, so only the channels on screen are asked about. */
    fun signal(id: String): Live? = live[id].also { if (it == null) liveSoon = true }
    private var liveSoon = false // a channel not known came on screen: ask at the next tick

    private var changes = 0 // a save's answer shows only if nothing changed since
    private var openGroups = mutableSetOf<String>()
    private val groupCache = HashMap<String, List<ChannelGroup>>()
    private val listeners = mutableSetOf<() -> Unit>()

    fun init(context: Context) {
        if (::app.isInitialized) return
        app = context.applicationContext
        prefs = app.getSharedPreferences("lists", Context.MODE_PRIVATE)
        dir = app.historyDir()
        open = prefs.getInt("open_list", 0)
        openGroups = prefs.getStringSet("open_groups", emptySet())!!.toMutableSet()
        reload()
    }

    fun observe(l: () -> Unit) { listeners += l }
    fun unobserve(l: () -> Unit) { listeners -= l }
    private fun changed() = listeners.toList().forEach { it() }

    val current: ChannelList? get() = lists.getOrNull(open)
    val favs: ChannelList? get() = lists.firstOrNull()?.takeIf { it.fav }

    fun groups(l: ChannelList): List<ChannelGroup> {
        val key = "${l.name}\u0001${l.channels.size}\u0001${l.channels.firstOrNull()?.id}\u0001${l.channels.lastOrNull()?.id}"
        return groupCache.getOrPut(key) { grouped(l.channels) }
    }

    private fun setLists(ls: List<ChannelList>) {
        lists = ls
        favIds = favs?.channels?.mapTo(HashSet()) { it.id } ?: emptySet()
        groupCache.clear()
        if (open !in lists.indices) open = maxOf(0, minOf(open, lists.size - 1))
    }

    fun reload() {
        setLists(listsFrom(Mobile.loadLists(dir)))
        changed()
    }

    fun say(text: String) = Toast.makeText(app, text, Toast.LENGTH_LONG).show()
    fun say(m: Msg) = say(app.text(m))

    /**
     * Shows the lists as given at once, and stores them; the core checks them and
     * they come back as stored. False to [then] (and a message, and the lists as
     * stored before) if they could not be saved.
     */
    fun save(new: List<ChannelList>, then: (Boolean) -> Unit = {}) {
        val mine = ++changes
        setLists(new)
        changed()
        writes.execute { // the JSON too: every list is megabytes
            val r = reply(Mobile.lists(dir, JSONObject().put("save", listsJson(new)).toString()))
            val stored = r?.optJSONArray("lists")?.let(::listsFrom)
            val same = stored == new
            main.post {
                if (stored == null) {
                    say(Msg(R.string.lists_not_saved)) // the core's reason is in English, and technical
                    if (mine == changes) reload()
                    then(false)
                    return@post
                }
                if (mine == changes && !same) {
                    setLists(stored)
                    changed()
                }
                then(true)
            }
        }
    }

    private fun reply(s: String): JSONObject? = try {
        JSONObject(s)
    } catch (e: Exception) {
        null
    }

    private fun edit(change: (MutableList<ChannelList>) -> Unit, then: (Boolean) -> Unit = {}) =
        save(lists.toMutableList().also(change), then)

    // Lists.

    fun newList(name: String) {
        val n = name.trim()
        val had = lists.size
        edit({ it += ChannelList(n.ifEmpty { app.getString(R.string.list_default, it.size + 1) }, emptyList()) }) { ok ->
            if (!ok) return@edit
            if (lists.size <= had) return@edit say(Msg(R.string.lists_full)) // the core keeps 200 at most
            open = lists.size - 1
            changed()
        }
    }

    fun rename(i: Int, name: String) {
        val n = name.trim()
        if (n.isEmpty() || i !in lists.indices) return
        edit({ it[i] = it[i].copy(name = n) })
    }

    fun delete(i: Int) {
        if (i !in lists.indices) return
        edit({ it.removeAt(i) }) { ok -> if (ok) say(Msg(R.string.list_deleted)) }
    }

    fun setSource(i: Int, link: String) {
        if (i !in lists.indices) return
        val l = link.trim()
        if (l.isNotEmpty() && !isWebLink(l)) return say(Msg(R.string.fetch_bad_link)) // the core would drop it
        edit({ it[i] = it[i].copy(source = l.ifEmpty { null }) }) { ok ->
            if (ok) say(Msg(if (l.isEmpty()) R.string.link_removed else R.string.link_saved))
        }
    }

    fun setGuide(i: Int, link: String) {
        if (i !in lists.indices) return
        val l = link.trim()
        if (l.isNotEmpty() && !isWebLink(l)) return say(Msg(R.string.fetch_bad_link))
        edit({ it[i] = it[i].copy(epg = l.ifEmpty { null }) }) { ok ->
            if (!ok) return@edit
            now = emptyMap()
            guideInfo = null
            guideError = null
            say(Msg(if (l.isEmpty()) R.string.guide_removed else R.string.guide_saved))
            changed()
            if (l.isNotEmpty()) poke() // a new guide loads at once
        }
    }

    fun move(i: Int, from: Int, to: Int) {
        if (i !in lists.indices) return
        edit({ it[i] = it[i].copy(channels = it[i].channels.moved(from, to)) })
    }

    // Channels.

    private var favIds: Set<String> = emptySet()

    fun isFav(id: String) = id in favIds

    fun toggleFav(c: ListChannel, from: ChannelList? = null) {
        val ch = toggleFav(lists, c, open, app.getString(R.string.favorites), from?.epg)
        say(Msg(if (ch.added) R.string.fav_added else R.string.fav_removed, listOf(app.title(c))))
        val before = open
        open += ch.shift // with the lists, before anything redraws: the same list stays open
        save(ch.lists) { ok -> if (!ok) open = before.coerceIn(0, maxOf(0, lists.size - 1)) }
    }

    fun renameChannel(id: String, i: Int, name: String) {
        val j = lists.getOrNull(i)?.channels?.indexOfFirst { it.id == id } ?: return
        if (j < 0) return
        edit({ l ->
            val chs = l[i].channels.toMutableList()
            chs[j] = chs[j].copy(name = name.trim())
            l[i] = l[i].copy(channels = chs)
        })
    }

    fun remove(id: String, i: Int) {
        val l = lists.getOrNull(i) ?: return
        if (l.fav) return l.channels.firstOrNull { it.id == id }?.let { toggleFav(it) } ?: Unit
        edit({ it[i] = l.copy(channels = l.channels.filter { c -> c.id != id }) })
    }

    /** Adds a channel to list [i], unless it is there already. */
    fun add(c: ListChannel, i: Int) {
        val l = lists.getOrNull(i) ?: return
        if (l.channels.any { it.id == c.id }) return say(Msg(R.string.already_in, listOf(l.name)))
        edit({ it[i] = l.copy(channels = l.channels + c) }) { ok -> if (ok) say(Msg(R.string.saved_to, listOf(l.name))) }
    }

    // Importing.

    /**
     * The channels in a pasted text: an M3U, or links and ids one per line. Null if
     * it is too big to read here. All of it off the main thread: a file is up to 20 MB.
     */
    fun parse(text: String, then: (FoundList?) -> Unit) {
        reads.execute {
            val f = try {
                val r = reply(Mobile.lists(dir, JSONObject().put("parse", text).toString()))
                FoundList(channelsFrom(r?.optJSONArray("channels")), epg = r?.optString("epg")?.ifEmpty { null })
            } catch (e: OutOfMemoryError) {
                null
            }
            main.post { then(f) }
        }
    }

    /** A download that can be given up. */
    class Fetch {
        @Volatile var cancelled = false
            private set
        fun cancel() { cancelled = true }
    }

    /**
     * Downloads the list at [link]; [then] gets it, or why it failed. Nothing after
     * a cancel. With a list's [mark], only [FoundList.same] if the link holds that still.
     */
    fun fetch(link: String, mark: String? = null, then: (FoundList?, Msg?) -> Unit): Fetch {
        val f = Fetch()
        val start = JSONObject().put("fetch", link).put("mark", mark).toString()
        reads.execute {
            val r = reply(Mobile.lists(dir, start))
            val ticket = r?.takeIf { it.has("ticket") }?.optInt("ticket")
            if (ticket == null) {
                main.post { if (!f.cancelled) then(null, listError(r?.optString("error") ?: "")) }
                return@execute
            }
            val poll = JSONObject().put("poll", ticket).toString()
            fun ask() {
                if (f.cancelled) return
                reads.execute {
                    val p = reply(Mobile.lists(dir, poll))
                    val found = channelsFrom(p?.optJSONArray("channels"))
                    main.post {
                        if (f.cancelled) return@post
                        when {
                            p == null || p.optBoolean("pending") -> main.postDelayed(::ask, 400)
                            p.has("error") -> then(null, listError(p.optString("error")))
                            else -> then(FoundList(found, p.optString("name").ifEmpty { null },
                                p.optString("epg").ifEmpty { null }, link, p.optString("mark").ifEmpty { null }, p.optBoolean("same")), null)
                        }
                    }
                }
            }
            main.postDelayed(::ask, 400)
        }
        return f
    }

    /** Saves what was found: as a new list, or added to list [into]; [then] gets a message. */
    fun keep(found: FoundList, into: Int?, then: (Msg) -> Unit) {
        if (into != null && into in lists.indices) {
            val (ls, fresh) = keepInto(lists, found, into)
            val name = ls[into].name
            save(ls) { ok ->
                if (!ok) return@save then(Msg(R.string.lists_not_saved))
                open = into
                changed()
                then(if (fresh == 0) Msg(R.string.all_there) else Msg(R.string.added, listOf(fresh, found.channels.size, name)))
            }
            return
        }
        val name = found.name ?: app.getString(R.string.list_default, lists.size + 1)
        val had = lists.size
        save(lists + ChannelList(name, found.channels, found.source, found.epg, mark = found.mark)) { ok ->
            if (!ok) return@save then(Msg(R.string.lists_not_saved))
            if (lists.size <= had) return@save then(Msg(R.string.lists_full))
            open = lists.size - 1
            changed()
            then(Msg(R.string.added, listOf(found.channels.size, found.channels.size, name)))
        }
    }

    /**
     * Downloads list [i]'s link again and takes its channels as they are there
     * now, keeping a name or logo given here to a channel the link leaves without.
     */
    fun update(i: Int) {
        val l = lists.getOrNull(i) ?: return
        if (l.source == null) return
        say(Msg(R.string.updating, listOf(l.name)))
        download(l, always = true) { m, _ -> m?.let(::say) }
    }

    private var updating = false
    private var again = false // a backup came in meanwhile: its lists too

    /**
     * Updates every list that has a link, one after another: when the app starts,
     * and after a backup, whose channels are as old as the file. A list whose link
     * holds what it held is left alone, with what the viewer changed in it. Only
     * what changed is said, and a failure once; a list whose link fails stays as it is.
     */
    fun updateAll() {
        if (updating) return run { again = true }
        updating = true
        again = false
        val left = ArrayDeque(lists.filter { it.source != null })
        var failed: String? = null
        fun next() {
            val l = left.removeFirstOrNull() ?: run {
                updating = false
                failed?.let(::say)
                if (again) updateAll()
                return
            }
            download(l, always = false) { m, u ->
                if (u == null) failed = failed ?: m?.let { l.name + ": " + app.text(it) }
                else if (u.fresh + u.gone > 0) m?.let(::say)
                next()
            }
        }
        next()
    }

    /**
     * Downloads [l]'s link and stores its channels; unless [always], only if they are
     * others than last time. [then] gets a message, and what changed if it was stored.
     */
    private fun download(l: ChannelList, always: Boolean, then: (Msg?, Updated?) -> Unit) {
        val src = l.source ?: return then(null, null)
        fetch(src, if (always) null else l.mark) { r, err ->
            if (r == null) return@fetch then(err ?: Msg(R.string.fetch_failed), null)
            if (r.same) return@fetch then(null, null)
            if (r.channels.isEmpty()) return@fetch then(Msg(R.string.update_empty), null)
            // The download takes a while: the list may have moved, or gone, since.
            val at = lists.indexOfFirst { it.name == l.name && it.source == src }
            if (at < 0) return@fetch then(null, null)
            val u = updated(lists, at, r.channels)
            val ls = lists.toMutableList()
            ls[at] = ls[at].copy(channels = u.channels, epg = ls[at].epg ?: r.epg, mark = r.mark)
            save(ls) { ok ->
                // save says itself that it failed
                if (ok) then(Msg(R.string.updated, listOf(l.name, u.fresh, u.gone, r.channels.size)), u) else then(null, null)
            }
        }
    }

    // Backup.

    /** Every list in one text, to keep in a file; null if it could not be made. After the saves under way. */
    fun exportBackup(then: (String?) -> Unit) {
        writes.execute {
            val b = reply(Mobile.lists(dir, """{"export":true}"""))?.optString("backup")?.ifEmpty { null }
            main.post { then(b) }
        }
    }

    /** Joins a backup's lists to these, then updates the ones with a link. [then] gets a message. */
    fun restoreBackup(text: String, then: (Msg) -> Unit) {
        changes++ // a save still answering must not undo this
        val opened = current?.name
        writes.execute {
            // Built here, not on the main thread: a backup file is up to 20 MB.
            val r = try {
                reply(Mobile.lists(dir, JSONObject().put("restore", text).toString()))
            } catch (e: OutOfMemoryError) {
                main.post { then(Msg(R.string.fetch_too_big)) }
                return@execute
            }
            val stored = r?.optJSONArray("lists")?.let(::listsFrom)
            main.post {
                if (stored == null) {
                    val e = r?.optString("error") ?: ""
                    // Not a backup, or one that could not be stored: they are told apart.
                    return@post then(Msg(if (r == null || e.isEmpty() || e.startsWith("That file is not")) R.string.backup_bad else R.string.lists_not_saved))
                }
                setLists(stored)
                // The same list stays open, though favourites coming first move the rest.
                open = lists.indexOfFirst { it.name == opened }.takeIf { it >= 0 } ?: open.coerceIn(0, maxOf(0, lists.size - 1))
                changed()
                then(Msg(R.string.backup_done, listOf(r.optInt("added"), r.optInt("joined"), r.optInt("channels"))))
                updateAll()
            }
        }
    }

    // Groups.

    fun isOpen(group: String, l: ChannelList) = l.name + "\u0001" + group in openGroups

    fun toggle(group: String, l: ChannelList) {
        val k = l.name + "\u0001" + group
        if (!openGroups.remove(k)) openGroups += k
        prefs.edit().putStringSet("open_groups", openGroups.toSet()).apply()
        changed()
    }

    // Guide and signal.

    /** The list the player's panel shows while [id] plays: the open list if it has it, else the first that has it. */
    fun panelList(id: String): ChannelList? {
        // The player asks every second, and the lists hold thousands.
        if (id == panelId && lists === panelLists && open == panelOpen) return panelFound
        val has = { l: ChannelList -> l.channels.any { it.id == id } }
        panelFound = current?.takeIf(has) ?: lists.firstOrNull(has) ?: current
        panelId = id
        panelLists = lists
        panelOpen = open
        return panelFound
    }
    private var panelId: String? = null
    private var panelLists: List<ChannelList>? = null
    private var panelOpen = -1
    private var panelFound: ChannelList? = null

    /** What a screen keeps fresh: a list, and which of its channels the viewer sees. */
    interface Watch {
        val list: ChannelList?
        /** The channels whose rows are on screen: only their signal is asked. */
        val visible: Collection<String>
        /** The one channel whose programme shows; null for the whole list's. */
        val only: String? get() = null
    }

    private var watched: Watch? = null
    private var guideAt = 0L
    private var liveAt = 0L
    private var guideBusy = false
    private var liveBusy = false
    private var asking = false
    private var chain = 0 // bumped by every (re)start: an answer from an older one does not schedule again

    /**
     * Keeps the guide and the signal of [w] fresh until [unwatch]: every few
     * seconds while they load, then every half minute. One list at a time: the
     * screen on top watches.
     */
    fun watch(w: Watch) {
        watched = w
        guideAt = 0
        liveAt = 0
        chain++
        main.removeCallbacks(tick)
        main.post(tick)
    }

    fun unwatch(w: Watch) {
        if (watched !== w) return
        watched = null
        chain++
        main.removeCallbacks(tick)
    }

    /** Asks again now, as after a new guide link or when a panel opens. */
    fun poke() {
        if (watched == null) return
        guideAt = 0
        chain++
        main.removeCallbacks(tick)
        main.post(tick)
    }

    private val tick: Runnable = object : Runnable {
        override fun run() {
            val get = watched ?: return
            if (asking) return run { main.postDelayed(this, 500) }
            val l = get.list
            val t = System.currentTimeMillis()
            val askGuide = guideBusy || t - guideAt >= 30_000
            val askLive = liveBusy || liveSoon || t - liveAt >= 30_000
            if (askGuide) guideAt = t
            if (askLive) liveAt = t
            if (askLive) liveSoon = false
            asking = true
            val only = get.only
            val loading = guideBusy
            val ids = if (askLive && l != null) get.visible.distinct() else emptyList()
            val had = live
            val mine = chain
            reads.execute { // the JSON here too: the guide's holds the whole list
                val g = if (askGuide && l != null) askGuide(l, only, loading) else null
                val s = if (ids.isEmpty()) null else askLive(ids, had)
                main.post {
                    asking = false
                    if (watched !== get) return@post // another screen watches now: not for it
                    if (askGuide) guideBusy = applyGuide(l, only, g)
                    if (askLive) liveBusy = s?.second == true
                    val lit = s != null && (s.first != live || s.second != liveChecking)
                    if (s != null) {
                        live = s.first
                        liveChecking = s.second
                    }
                    // Redrawn for news, and with each guide answer, which moves the programmes' bars.
                    if (askGuide && l != null || lit) changed()
                    // Restarted while this was out: the new start is already waiting to ask (above);
                    // scheduling here too would run two ticks from then on.
                    if (mine == chain) main.postDelayed(this, if (guideBusy || liveBusy || liveSoon) 2000 else 5000)
                }
            }
        }
    }

    private class GuideAnswer(val pending: Boolean, val error: String?, val info: GuideInfo?, val now: Map<String, OnNow>)

    /** What [l]'s guide says, of one channel or all; null without a guide. Off the main thread. */
    private fun askGuide(l: ChannelList, only: String?, loading: Boolean): GuideAnswer? {
        val epg = l.epg
        if (epg.isNullOrEmpty()) return null
        fun ask(chs: List<ListChannel>) =
            reply(Mobile.lists(dir, JSONObject().put("guide", JSONObject().put("url", epg).put("channels", channelsJson(chs))).toString()))
        // While it loads, the question goes without the channels, which can be a megabyte.
        if (loading && ask(emptyList())?.optBoolean("pending") == true) return GuideAnswer(true, null, null, emptyMap())
        val chs = if (only == null) l.channels else l.channels.filter { it.id == only }
        val r = ask(chs) ?: return null
        val a = r.optJSONArray("now")
        val m = HashMap<String, OnNow>()
        if (a != null) chs.forEachIndexed { i, c -> onNowFrom(a.optJSONObject(i))?.let { m[c.id] = it } }
        return GuideAnswer(r.optBoolean("pending"), r.optString("error").ifEmpty { null }, guideInfoFrom(r.optJSONObject("info")), m)
    }

    /** True while the guide loads. */
    private fun applyGuide(l: ChannelList?, only: String?, r: GuideAnswer?): Boolean {
        if (l == null || l.epg.isNullOrEmpty()) {
            now = emptyMap()
            guideInfo = null
            guideError = null
            guideLoading = false
            return false
        }
        if (r == null) return false
        guideLoading = r.pending
        if (guideLoading) return true
        guideError = r.error?.let(::guideError)
        if (only != null) { // the rest stays as it was last known
            now = if (only in r.now) now + r.now else now - only
            return false
        }
        guideInfo = r.info
        now = r.now
        return false
    }

    /** The signals with [ids]'s as they are now, and whether some are still being asked. Off the main thread. */
    private fun askLive(ids: List<String>, had: Map<String, Live>): Pair<Map<String, Live>, Boolean>? {
        val r = reply(Mobile.lists(dir, JSONObject().put("status", JSONArray(ids)).toString())) ?: return null
        val m = HashMap(had)
        val st = r.optJSONObject("st") ?: JSONObject()
        // A channel asked about and not in the answer is not known now: no dot.
        for (id in ids) {
            val v = st.optJSONArray(id)
            if (v == null || v.length() != 2) m.remove(id) else m[id] = Live(v.optString(0) == "on", v.optInt(1))
        }
        return m to r.optBoolean("pending")
    }
}
