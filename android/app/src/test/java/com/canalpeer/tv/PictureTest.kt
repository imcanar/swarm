package com.canalpeer.tv

import org.junit.Assert.assertEquals
import org.junit.Test

class PictureTest {
    @Test fun cycles() = assertEquals(listOf(Picture.FILL, Picture.STRETCH, Picture.FIT), Picture.entries.map { it.next() })

    @Test fun unknownIdIsFit() {
        assertEquals(Picture.FIT, pictureOf("zoom"))
        assertEquals(Picture.FIT, pictureOf(null))
        assertEquals(Picture.STRETCH, pictureOf("stretch"))
    }

    @Test fun onlyFullScreenSidewaysUsesTheChoice() {
        assertEquals(Picture.FILL, shownPicture(Picture.FILL, pip = false, portrait = false))
        assertEquals(Picture.FIT, shownPicture(Picture.STRETCH, pip = true, portrait = false))
        assertEquals(Picture.FIT, shownPicture(Picture.FILL, pip = false, portrait = true))
    }
}
