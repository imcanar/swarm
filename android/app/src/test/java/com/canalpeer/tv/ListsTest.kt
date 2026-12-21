package com.canalpeer.tv

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ListsTest {
    private fun ch(id: String, name: String = id, group: String? = null) = ListChannel(id, name, group)

    @Test fun groupsKeepFirstOrderAndJoinCapitals() {
        val g = grouped(listOf(ch("1", group = "Sports"), ch("2", group = "News"), ch("3", group = "SPORTS"), ch("4", group = "SPORTS"), ch("5")))
        assertEquals(listOf("sports", "news", ""), g.map { it.key })
        assertEquals("SPORTS", g[0].name) // the most common spelling
        assertEquals(listOf("1", "3", "4"), g[0].items.map { it.id })
    }

    @Test fun groupsTieKeepsFirstSpelling() {
        val g = grouped(listOf(ch("1", group = "Sports"), ch("2", group = "sports")))
        assertEquals("Sports", g.single().name)
    }

    @Test fun jsonRoundTrip() {
        val ls = listOf(
            ChannelList("Favs", listOf(ListChannel("a", "A", logo = "https://x/a.png", tvg = "a.es")), fav = true),
            ChannelList("Mine", listOf(ListChannel("b", "", group = "G")), source = "https://x/l.m3u", epg = "https://x/g.xml"),
        )
        assertEquals(ls, listsFrom(listsJson(ls).toString()))
        assertEquals(emptyList<ChannelList>(), listsFrom("not json"))
        assertFalse(listsJson(ls).getJSONObject(1).has("fav"))
    }

    @Test fun favouritesListComesAndGoes() {
        val mine = ChannelList("Mine", listOf(ch("a"), ch("b")), epg = "https://x/g.xml")
        val add = toggleFav(listOf(mine), mine.channels[0], open = 0, favName = "Favourites", epg = mine.epg)
        assertTrue(add.added)
        assertEquals(1, add.shift) // the open list moved down one
        assertTrue(add.lists[0].fav)
        assertEquals("https://x/g.xml", add.lists[0].epg)
        val again = toggleFav(add.lists, mine.channels[1], open = 1, favName = "Favourites")
        assertEquals(0, again.shift)
        assertEquals(listOf("a", "b"), again.lists[0].channels.map { it.id })
        val off = toggleFav(listOf(again.lists[0].copy(channels = listOf(ch("a"))), mine), ch("a"), open = 1, favName = "Favourites")
        assertFalse(off.added)
        assertEquals(-1, off.shift)
        assertEquals(listOf("Mine"), off.lists.map { it.name })
    }

    @Test fun keepIntoAddsOnlyNew() {
        val l = ChannelList("L", listOf(ch("a")))
        val (ls, fresh) = keepInto(listOf(l), FoundList(listOf(ch("a"), ch("b"), ch("b")), epg = "https://g"), 0)
        assertEquals(1, fresh)
        assertEquals(listOf("a", "b"), ls[0].channels.map { it.id })
        assertEquals("https://g", ls[0].epg)
        assertNull(ls[0].source) // it had channels: not the link's list
    }

    /** What tells an unchanged link apart is kept with the list, and taken from the link that fills one. */
    @Test fun markIsKept() {
        val l = ChannelList("L", listOf(ch("a")), "https://example.com/l", mark = "m1")
        assertEquals(listOf(l), listsFrom(listsJson(listOf(l)).toString()))
        val found = FoundList(listOf(ch("b")), source = "https://example.com/x", mark = "m2")
        assertEquals("m1", keepInto(listOf(l), found, 0).first[0].mark)
        assertEquals("m2", keepInto(listOf(ChannelList("E", emptyList())), found, 0).first[0].mark)
    }

    @Test fun updateKeepsNamesAndLogosGivenHere() {
        val old = listOf(ChannelList("L", listOf(ListChannel("a", "Mine", logo = "https://l"), ch("gone"))))
        val u = updated(old, 0, listOf(ListChannel("a", ""), ch("new")))
        assertEquals(1, u.fresh)
        assertEquals(1, u.gone)
        assertEquals("Mine", u.channels[0].name)
        assertEquals("https://l", u.channels[0].logo)
    }

    @Test fun m3uNamesHaveNoCommas() {
        val s = m3u(ChannelList("L", listOf(ListChannel("abc", "One, Two", group = "G \"x\""))))
        assertEquals("#EXTM3U\n#EXTINF:-1 group-title=\"G 'x'\",One - Two\nacestream://abc\n", s)
    }

    @Test fun m3uKeepsTheGuideAndNoGroup() {
        val s = m3u(ChannelList("L", listOf(ListChannel("abc", "One", group = "G"), ListChannel("def", "Two")),
            epg = "https://example.com/g?a=1,2&b=\"x\""))
        assertEquals("#EXTM3U url-tvg=\"https://example.com/g?a=1%2C2&b='x'\"\n" +
            "#EXTINF:-1 group-title=\"G\",One\nacestream://abc\n" +
            "#EXTINF:-1 group-title=\"\",Two\nacestream://def\n", s)
    }

    @Test fun moved() {
        assertEquals(listOf(2, 1, 3), listOf(1, 2, 3).moved(1, 0))
        assertEquals(listOf(2, 3, 1), listOf(1, 2, 3).moved(0, 2))
        assertEquals(listOf(1, 2, 3), listOf(1, 2, 3).moved(0, 5))
    }

    @Test fun webLinks() {
        assertTrue(isWebLink("https://example.com/l.m3u"))
        assertFalse(isWebLink("ftp://example.com/l"))
        assertFalse(isWebLink("https://"))
        assertEquals("example.com", host("https://www.example.com/a"))
    }

    @Test fun backups() {
        assertTrue(isBackup("\uFEFF{\"kind\":\"canalpeer-lists\",\"lists\":[]}"))
        assertFalse(isBackup("#EXTM3U"))
        assertFalse(isBackup("{\"kind\":\"other\"}"))
    }

    @Test fun errorsKnownAndNot() {
        assertEquals(Msg(R.string.fetch_cut), listError("The download was cut off. Try again."))
        assertEquals(Msg(R.string.fetch_answered, listOf("429 Too Many Requests"), Msg(R.string.fetch_busy)),
            listError("The link answered \"429 Too Many Requests\"."))
        assertEquals(Msg(R.string.fetch_failed), listError("something new"))
        assertEquals(Msg(R.string.guide_format, listOf("lzma")), guideError("the guide is in lzma, which is not read"))
        assertEquals(Msg(R.string.guide_page), guideError("the guide link opens a web page (text/html)"))
    }

    @Test fun guideAndNow() {
        val n = onNowFrom(JSONObject("""{"t":"News","s":100,"e":200,"n":"Film","ns":200}"""))!!
        assertEquals(0.5, n.progress(150.0), 1e-9)
        assertEquals("Film", n.next)
        val g = GuideInfo(chans = 10, total = 50, first = 1, last = 2, known = 0, shows = 0)
        assertEquals(Msg(R.string.guide_no_match, listOf(10)), guideCoverage(g, 5, 100) { it.toString() })
        assertEquals(Msg(R.string.guide_known, listOf(3, 5)), guideCoverage(g.copy(known = 3, shows = 3), 5, 100) { "" })
        assertEquals(2, channelsFrom(JSONArray("""[{"id":"a","name":"A"},{"id":"b","name":"B","group":""}]""")).size)
    }

    @Test
    fun zapsThroughTheListAsThePanelShowsIt() {
        val l = ChannelList("l", listOf(ch("a", group = "X"), ch("b", group = "Y"), ch("c", group = "x")))
        val all = neighbours(l)
        assertEquals(listOf("a", "c", "b"), all.map { it.id }) // grouped, as the panel shows them
        assertEquals("c", zapTarget(all, "a", 1))
        assertEquals("a", zapTarget(all, "b", 1)) // wraps round
        assertEquals("b", zapTarget(all, "a", -1))
        assertEquals("a", zapTarget(all, "zz", 1)) // not in the list: the first, or the last
        assertEquals("b", zapTarget(all, "zz", -1))
        assertTrue(neighbours(ChannelList("l", listOf(ch("a")))).isEmpty())
        assertNull(zapTarget(emptyList(), "a", 1))
    }
}
