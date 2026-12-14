package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class FileManagersTest {
    private fun fm(pkg: String, activity: String, label: String, app: String) = FileManager(pkg, activity, label, app)

    @Test
    fun theEntryNamedAfterTheAppWins() {
        // As a Fire TV lists them: the file:// one first.
        val url = fm("tc", "Browse2", "TotalCmd (file://url)", "Total Commander")
        val own = fm("tc", "Browse", "Total Commander", "Total Commander")
        assertEquals(listOf(own), onePerApp(listOf(url, own)))
    }

    @Test
    fun everyAppKeepsOneEntry() {
        val a = fm("a", "Pick", "Pick a file", "A")
        val b = fm("b", "Open", "B", "B")
        assertEquals(listOf(a, b), onePerApp(listOf(a, fm("a", "Other", "Other", "A"), b)))
        assertEquals(emptyList<FileManager>(), onePerApp(emptyList()))
    }
}
