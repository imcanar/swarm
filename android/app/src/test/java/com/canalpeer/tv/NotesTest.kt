package com.canalpeer.tv

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NotesTest {
    // The first versions stored nothing: an update from them still shows the notes.
    @Test fun afterAnUpdate() = assertTrue(showNotes(seen = null, version = "1.0.2", updated = true))

    @Test fun notOnAFreshInstall() = assertFalse(showNotes(seen = null, version = "1.0.2", updated = false))

    @Test fun onlyOncePerVersion() = assertFalse(showNotes(seen = "1.0.2", version = "1.0.2", updated = true))

    // Up to 1.0.1 the version was stored with a build number.
    @Test fun afterOneWithABuildNumber() = assertTrue(showNotes(seen = "1.0.1 (3)", version = "1.0.2", updated = true))

    @Test fun againForTheNextVersion() = assertTrue(showNotes(seen = "1.0.2", version = "1.0.3", updated = true))
}
