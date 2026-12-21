package com.canalpeer.tv

import java.net.URI
import org.json.JSONArray
import org.json.JSONObject

// The viewer's channel lists, as the iPhone and desktop apps keep them: the core
// (Mobile.lists, core/lists) checks and stores them in lists.json. This file is
// the pure part of the app's side, testable without a device: the lists as
// data, their JSON, and the changes made to them. Lists.kt holds them in memory
// and calls the core.

/** One channel in a list. */
data class ListChannel(
    val id: String,
    val name: String,
    val group: String? = null,
    val logo: String? = null,
    val tvg: String? = null,
)

/**
 * One named list. [fav] marks the favourites: one list at most, the first.
 * [mark] tells what its link held when its channels were last taken from it.
 */
data class ChannelList(
    val name: String,
    val channels: List<ListChannel>,
    val source: String? = null,
    val epg: String? = null,
    val fav: Boolean = false,
    val mark: String? = null,
)

/** What a channel shows now and next, from the list's guide (Unix seconds). */
data class OnNow(val title: String, val start: Long, val stop: Long, val next: String?, val nextStart: Long?) {
    /** How far into the show it is, 0..1. */
    fun progress(nowSec: Double): Double =
        if (stop <= start) 0.0 else ((nowSec - start) / (stop - start)).coerceIn(0.0, 1.0)
}

/** What the guide covers of a list, to say why it shows nothing. */
data class GuideInfo(val chans: Int, val total: Int, val first: Long, val last: Long, val known: Int, val shows: Int)

/** A channel's signal: someone broadcasts it (on) or nobody (off), and how many. */
data class Live(val on: Boolean, val peers: Int)

/** A group of a list's channels. [key] is "" for channels in no group. */
data class ChannelGroup(val key: String, val name: String, val items: List<ListChannel>)

/** A list found in a text or at a link, before it is saved. */
data class FoundList(
    val channels: List<ListChannel>,
    val name: String? = null, // what the list calls itself, for one from a link
    val epg: String? = null,
    val source: String? = null, // the link it came from
    val mark: String? = null, // what the link holds (ChannelList.mark)
    val same: Boolean = false, // the link holds what the list has already: no channels here
)

/** A text for the viewer: a string resource and its arguments, [then] after it. */
data class Msg(val res: Int, val args: List<Any> = emptyList(), val then: Msg? = null)

fun groupKey(g: String?): String = (g ?: "").trim().lowercase()

/**
 * The groups as the desktop shows them: each group's channels together, in the
 * order each group first appears, spellings that differ only in capitals as one
 * group, named as most of its channels write it (the first spelling on a tie).
 */
fun grouped(chs: List<ListChannel>): List<ChannelGroup> {
    val order = mutableListOf<String>()
    val items = HashMap<String, MutableList<ListChannel>>()
    val spellings = HashMap<String, MutableList<Pair<String, Int>>>()
    for (c in chs) {
        val name = (c.group ?: "").trim()
        val k = name.lowercase()
        if (k !in items) order += k
        items.getOrPut(k) { mutableListOf() } += c
        val s = spellings.getOrPut(k) { mutableListOf() }
        val i = s.indexOfFirst { it.first == name }
        if (i >= 0) s[i] = s[i].first to s[i].second + 1 else s += name to 1
    }
    return order.map { k ->
        val s = spellings.getValue(k)
        val best = s.drop(1).fold(s[0]) { a, b -> if (b.second > a.second) b else a }
        ChannelGroup(k, best.first, items.getValue(k))
    }
}

/** The link to play a channel elsewhere. */
fun aceLink(id: String) = "acestream://$id"

/** An http(s) link with a host: what the core keeps as a list's or a guide's link. */
fun isWebLink(s: String): Boolean {
    if (s.length > 2048) return false
    val u = try {
        URI(s)
    } catch (e: Exception) {
        return false
    }
    val scheme = u.scheme?.lowercase()
    return (scheme == "http" || scheme == "https") && !u.host.isNullOrEmpty()
}

/** The host a link points to, to show where a list comes from. */
fun host(link: String?): String? {
    if (link.isNullOrEmpty()) return null
    val h = try {
        URI(link).host
    } catch (e: Exception) {
        null
    } ?: return null
    return h.removePrefix("www.")
}

// The core's JSON.

private fun JSONObject.str(k: String): String? = if (has(k) && !isNull(k)) optString(k).ifEmpty { null } else null

fun channelFrom(o: JSONObject) = ListChannel(o.optString("id"), o.optString("name"), o.str("group"), o.str("logo"), o.str("tvg"))

fun channelsFrom(a: JSONArray?): List<ListChannel> =
    if (a == null) emptyList() else (0 until a.length()).mapNotNull { a.optJSONObject(it)?.let(::channelFrom) }

fun listsFrom(a: JSONArray?): List<ChannelList> =
    if (a == null) emptyList() else (0 until a.length()).mapNotNull { i ->
        a.optJSONObject(i)?.let { o ->
            ChannelList(o.optString("name"), channelsFrom(o.optJSONArray("channels")), o.str("source"), o.str("epg"), o.optBoolean("fav"), o.str("mark"))
        }
    }

/** The stored lists as Mobile.loadLists gives them: a JSON array, or anything else for none. */
fun listsFrom(json: String): List<ChannelList> = try {
    listsFrom(JSONArray(json))
} catch (e: Exception) {
    emptyList()
}

fun ListChannel.toJson(): JSONObject = JSONObject().apply {
    put("id", id)
    put("name", name)
    group?.let { put("group", it) }
    logo?.let { put("logo", it) }
    tvg?.let { put("tvg", it) }
}

fun channelsJson(chs: List<ListChannel>) = JSONArray().apply { chs.forEach { put(it.toJson()) } }

fun listsJson(ls: List<ChannelList>): JSONArray = JSONArray().apply {
    for (l in ls) put(JSONObject().apply {
        put("name", l.name)
        put("channels", channelsJson(l.channels))
        l.source?.let { put("source", it) }
        l.epg?.let { put("epg", it) }
        if (l.fav) put("fav", true)
        l.mark?.let { put("mark", it) }
    })
}

fun onNowFrom(o: JSONObject?): OnNow? = o?.let {
    OnNow(it.optString("t"), it.optLong("s"), it.optLong("e"), it.str("n"), if (it.has("ns")) it.optLong("ns") else null)
}

fun guideInfoFrom(o: JSONObject?): GuideInfo? = o?.let {
    GuideInfo(it.optInt("chans"), it.optInt("total"), it.optLong("first"), it.optLong("last"), it.optInt("known"), it.optInt("shows"))
}

/** A backup of the lists (exported here or in another app). */
fun isBackup(text: String): Boolean {
    val t = text.trim().trimStart('\uFEFF').trim() // Windows editors start a file with a byte-order mark
    if (!t.startsWith("{")) return false
    return try {
        JSONObject(t).optString("kind") == "canalpeer-lists"
    } catch (e: Exception) {
        false
    }
}

// The changes made to the lists.

/** The lists after starring or unstarring [c], how far the open list moves, and whether it was starred. */
data class FavChange(val lists: List<ChannelList>, val shift: Int, val added: Boolean)

/**
 * Stars or unstars a channel: the favourites are a list of their own, first,
 * that goes away with its last channel. [epg]: the guide of the list it came
 * from, which the favourites take while they have none. [open] is the open list.
 */
fun toggleFav(lists: List<ChannelList>, c: ListChannel, open: Int, favName: String, epg: String? = null): FavChange {
    val ls = lists.toMutableList()
    val first = ls.firstOrNull()
    if (first?.fav == true && first.channels.any { it.id == c.id }) {
        val rest = first.channels.filter { it.id != c.id }
        var shift = 0
        if (rest.isEmpty()) {
            ls.removeAt(0)
            if (open > 0) shift = -1
        } else {
            ls[0] = first.copy(channels = rest)
        }
        return FavChange(ls, shift, added = false)
    }
    var shift = 0
    if (first?.fav != true) {
        ls.add(0, ChannelList(favName, emptyList(), fav = true))
        if (lists.isNotEmpty()) shift = 1
    }
    val fav = ls[0]
    ls[0] = fav.copy(channels = fav.channels + ListChannel(c.id, c.name, logo = c.logo, tvg = c.tvg),
        epg = fav.epg ?: epg)
    return FavChange(ls, shift, added = true)
}

/** The lists with [found] added to list [into], and how many of its channels were new there. */
fun keepInto(lists: List<ChannelList>, found: FoundList, into: Int): Pair<List<ChannelList>, Int> {
    val l = lists[into]
    val had = l.channels.map { it.id }.toSet()
    val fresh = found.channels.filter { it.id !in had }.distinctBy { it.id }
    val filled = l.source == null && had.isEmpty()
    val updated = l.copy(
        channels = l.channels + fresh,
        source = if (filled) found.source else l.source,
        mark = if (filled) found.mark else l.mark,
        epg = l.epg ?: found.epg,
    )
    return lists.toMutableList().also { it[into] = updated } to fresh.size
}

/** A list's channels as its link has them now, how many are new and how many went. */
data class Updated(val channels: List<ListChannel>, val fresh: Int, val gone: Int)

/** Keeps a name, logo or guide id given here to a channel the link leaves without. */
fun updated(old: List<ChannelList>, i: Int, now: List<ListChannel>): Updated {
    val before = HashMap<String, ListChannel>()
    for (c in old[i].channels) before.putIfAbsent(c.id, c)
    val ids = now.map { it.id }.toSet()
    val chs = now.map { c ->
        val o = before[c.id]
        ListChannel(c.id, c.name.ifEmpty { o?.name ?: "" }, c.group, c.logo ?: o?.logo, c.tvg ?: o?.tvg)
    }
    return Updated(chs, now.count { it.id !in before }, old[i].channels.count { it.id !in ids })
}

/** A list as an M3U file, to share. */
fun m3u(l: ChannelList): String {
    fun q(s: String) = s.replace("\"", "'")
    // A comma would end the guide's link: M3U files name several with them.
    val guide = l.epg?.takeIf { it.isNotEmpty() }?.let { " url-tvg=\"${q(it).replace(",", "%2C")}\"" } ?: ""
    return "#EXTM3U$guide\n" + l.channels.joinToString("\n") { c ->
        // The group always: without one, a channel reads back in the group of the one before.
        var info = "#EXTINF:-1 group-title=\"${q(c.group ?: "")}\""
        c.logo?.takeIf { it.isNotEmpty() }?.let { info += " tvg-logo=\"${q(it)}\"" }
        c.tvg?.takeIf { it.isNotEmpty() }?.let { info += " tvg-id=\"${q(it)}\"" }
        // The name after the comma ends at the next one when read back: none in it.
        val name = c.name.replace(", ", " - ").replace(",", " ")
        "$info,$name\n${aceLink(c.id)}"
    } + "\n"
}

/** A list moved: the channel at [from] goes to [to]. */
fun <T> List<T>.moved(from: Int, to: Int): List<T> {
    if (from !in indices || to !in indices || from == to) return this
    return toMutableList().also { it.add(to, it.removeAt(from)) }
}

// The core's messages, in the viewer's language.

/** Why a list download failed (core/lists/fetch.go). */
fun listError(e: String): Msg {
    val known = mapOf(
        "That is not an http:// or https:// link." to R.string.fetch_bad_link,
        "That download is gone." to R.string.fetch_failed,
        "That link cannot be opened." to R.string.fetch_cant_open,
        "The link could not be opened. Check it, or try with the VPN on." to R.string.fetch_failed,
        "The download was cut off. Try again." to R.string.fetch_cut,
        "That link is too big to be a channel list." to R.string.fetch_too_big,
    )
    known[e]?.let { return Msg(it) }
    if (e.startsWith("The link answered \"") && e.endsWith("\".")) {
        val status = e.removePrefix("The link answered \"").removeSuffix("\".")
        return Msg(R.string.fetch_answered, listOf(status), if (status.startsWith("429")) Msg(R.string.fetch_busy) else null)
    }
    return Msg(R.string.fetch_failed)
}

/** Why a guide could not be read (core/lists/epg.go), or null for a reason not known here. */
fun guideError(e: String): Msg {
    val known = listOf(
        "the guide link opens a web page" to R.string.guide_page,
        "the guide link gives a WebGrab+Plus settings file" to R.string.guide_webgrab,
        "the guide link gives a Git LFS pointer" to R.string.guide_lfs,
        "the guide is compressed with xz" to R.string.guide_xz,
        "the guide is compressed with bzip2" to R.string.guide_bz,
        "the guide link gives JSON" to R.string.guide_json,
        "the guide link gives an empty file" to R.string.guide_empty,
        "the guide link cannot be opened" to R.string.guide_cant_open,
        "the guide is not a valid zip file" to R.string.guide_bad_zip,
        "the guide's zip file is empty" to R.string.guide_zip_empty,
        "the guide is not a valid gzip file" to R.string.guide_bad_gzip,
        "the guide could not be downloaded" to R.string.guide_no_download,
    )
    known.firstOrNull { e.startsWith(it.first) }?.let { return Msg(it.second) }
    return when {
        e.startsWith("the guide link is not an XMLTV guide") -> Msg(R.string.guide_not_xml)
        e.startsWith("the guide is in ") && e.endsWith(", which is not read") ->
            Msg(R.string.guide_format, listOf(e.removePrefix("the guide is in ").removeSuffix(", which is not read")))
        e.startsWith("the guide's XML has no programmes") -> Msg(R.string.guide_xml_none)
        e.startsWith("the guide's XML could not be read") -> Msg(R.string.guide_xml_bad)
        e.startsWith("the guide link answered \"") && e.endsWith("\"") ->
            Msg(R.string.guide_answered, listOf(e.removePrefix("the guide link answered \"").removeSuffix("\"")))
        else -> Msg(R.string.guide_no_download)
    }
}

/** How much of a list of [n] channels the guide covers. [day] formats a time. */
fun guideCoverage(g: GuideInfo, n: Int, nowSec: Long, day: (Long) -> String): Msg = when {
    g.total == 0 && g.shows == 0 -> Msg(R.string.guide_no_progs, listOf(g.chans))
    g.known == 0 -> Msg(R.string.guide_no_match, listOf(g.chans))
    g.shows == 0 && g.last > 0 && g.last < nowSec -> Msg(R.string.guide_old, listOf(day(g.first), day(g.last)))
    g.shows == 0 -> Msg(R.string.guide_elsewhen, listOf(g.known, day(g.first), day(g.last)))
    else -> Msg(R.string.guide_known, listOf(g.known, n))
}
