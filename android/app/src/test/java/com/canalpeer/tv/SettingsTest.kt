package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class SettingsTest {
    @Test fun nextIndexClampsWithoutWrapping() {
        assertEquals(0, nextIndex(0, 3, -1))
        assertEquals(1, nextIndex(0, 3, 1))
        assertEquals(2, nextIndex(2, 3, 1))
    }

    @Test fun vpnModeIndexFallsBackToAutomatic() {
        assertEquals(1, vpnModeIndex("on"))
        assertEquals(0, vpnModeIndex("weird"))
        assertEquals("off", vpnModes[2])
    }

    @Test fun chooseSetsOnlyAChangedValue() {
        var value = 1
        val sets = mutableListOf<Int>()
        val row = SettingRow(0, listOf(0, 0, 0), { 0 }, { value }, { value = it; sets += it })
        assertEquals(false, row.choose(1))
        assertEquals(true, row.choose(2))
        assertEquals(listOf(2), sets)
    }

    @Test fun sharingMatchesTheDesktop() {
        assertEquals(listOf(0L, 125L, -1L), uploadModes.map(::uploadKbps))
        assertEquals(0L, uploadKbps("weird"))
        assertEquals(0, uploadModeIndex("weird"))
    }

    @Test fun aBackupNeverGoesOverAnother() {
        val there = setOf("swarm-lists.json", "swarm-lists (1).json")
        assertEquals("swarm-lists (2).json", freeName("swarm-lists.json") { it in there })
        assertEquals("a.json", freeName("a.json") { false })
    }
}
