package com.canalpeer.tv

/** How the picture fills the screen: whole with bars, cropped, or deformed. In the button's order. */
enum class Picture(val id: String) {
    FIT("fit"), FILL("fill"), STRETCH("stretch");

    fun next() = entries[(ordinal + 1) % entries.size]
}

fun pictureOf(id: String?) = Picture.entries.find { it.id == id } ?: Picture.FIT

/** The small window, and a phone held upright (where filling leaves a strip of the centre), show it whole. */
fun shownPicture(chosen: Picture, pip: Boolean, portrait: Boolean) = if (pip || portrait) Picture.FIT else chosen
