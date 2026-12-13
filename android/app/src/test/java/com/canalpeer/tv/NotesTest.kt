package com.canalpeer.tv

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NotesTest {
    // Versions before this one stored no label: an update from them still shows the notes.
    @Test fun afterAnUpdate() = assertTrue(showNotes(seen = null, label = "1.0.0 (2)", updated = true))

    @Test fun notOnAFreshInstall() = assertFalse(showNotes(seen = null, label = "1.0.0 (2)", updated = false))

    @Test fun onlyOncePerBuild() = assertFalse(showNotes(seen = "1.0.0 (2)", label = "1.0.0 (2)", updated = true))

    @Test fun againForTheNextBuild() = assertTrue(showNotes(seen = "1.0.0 (2)", label = "1.0.0 (3)", updated = true))

    @Test fun againForTheNextVersion() = assertTrue(showNotes(seen = "1.0.0 (3)", label = "1.0.1 (4)", updated = true))
}
