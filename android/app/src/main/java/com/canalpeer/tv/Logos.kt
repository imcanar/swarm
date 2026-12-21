package com.canalpeer.tv

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.Handler
import android.os.Looper
import android.util.LruCache
import android.view.View
import android.widget.ImageView
import android.widget.TextView
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Executors
import mobile.Mobile

/**
 * Channel logos: downloaded by the core (Mobile.logo: the app's route, http links
 * too, GitHub and Wikimedia links fixed), shrunk once to the size they are drawn
 * at, and kept in memory and in the cache folder, so a list scrolls without
 * downloading its logos again. Main thread, but for the downloads.
 */
object Logos {
    private const val PX = 120 // drawn at 44 dp, at up to ~2.75×
    private const val MAX_AGE_MS = 7 * 86_400_000L
    private const val RETRY_MS = 600_000L
    private const val DOWNLOADS = 6 // at once

    private val main = Handler(Looper.getMainLooper())
    // In bytes, an eighth of the heap: 600 logos of 57 KB would crowd a small TV heap.
    private val memory = object : LruCache<String, Bitmap>((Runtime.getRuntime().maxMemory() / 8).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()) {
        override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
    }
    private val failed = HashMap<String, Long>() // a logo that failed is tried again after a while
    private val waiting = HashMap<String, MutableList<Want>>()
    private class Want(val image: ImageView, val then: (Bitmap?) -> Unit)
    private val disk = Executors.newFixedThreadPool(2)
    private val downloads = Executors.newFixedThreadPool(DOWNLOADS)

    /** Shows [link]'s logo in [image], or [initial] while there is none. Rows reuse views: the last call wins. */
    fun show(context: Context, link: String?, name: String, image: ImageView, initial: TextView) {
        image.tag = link
        initial.text = name.firstOrNull { it.isLetterOrDigit() }?.uppercase() ?: "·"
        val cached = link?.let { memory.get(it) }
        image.setImageBitmap(cached)
        image.visibility = if (cached != null) View.VISIBLE else View.INVISIBLE
        initial.visibility = if (cached != null) View.GONE else View.VISIBLE
        if (link.isNullOrEmpty() || cached != null) return
        get(context, link, image) { bmp ->
            if (bmp == null || image.tag != link) return@get
            image.setImageBitmap(bmp)
            image.visibility = View.VISIBLE
            initial.visibility = View.GONE
        }
    }

    private fun get(context: Context, link: String, image: ImageView, then: (Bitmap?) -> Unit) {
        failed[link]?.let { if (System.currentTimeMillis() - it < RETRY_MS) return then(null) }
        waiting[link]?.let { it += Want(image, then); return }
        waiting[link] = mutableListOf(Want(image, then))
        val dir = File(context.cacheDir, "logos")
        // A stored copy shows at once: it never waits behind downloads.
        disk.execute {
            dir.mkdirs()
            val file = File(dir, name(link))
            val fresh = file.takeIf { it.exists() && System.currentTimeMillis() - it.lastModified() < MAX_AGE_MS }
            val bmp = fresh?.let { BitmapFactory.decodeFile(it.path) }
            if (bmp != null) return@execute done(link, bmp)
            main.post { queue(link, file) }
        }
    }

    // The rows scrolled past are many: a logo is downloaded only if one still
    // shows it when its turn comes, so the ones on screen do not wait behind.
    private val queued = ArrayDeque<Pair<String, File>>()
    private var running = 0

    private fun queue(link: String, file: File) {
        queued += link to file
        next()
    }

    private fun next() {
        while (running < DOWNLOADS) {
            val (link, file) = queued.removeFirstOrNull() ?: return
            if (waiting[link]?.any { it.image.tag == link } != true) {
                waiting.remove(link) // asked again when it is drawn again
                continue
            }
            running++
            downloads.execute {
                done(link, download(link, file))
                main.post {
                    running--
                    next()
                }
            }
        }
    }

    private fun done(link: String, bmp: Bitmap?) { main.post {
        if (bmp != null) memory.put(link, bmp) else failed[link] = System.currentTimeMillis()
        waiting.remove(link)?.forEach { it.then(bmp) }
    } }

    /** The logo downloaded and shrunk; an old stored copy still serves when the download fails. */
    private fun download(link: String, file: File): Bitmap? {
        val got = try {
            Mobile.logo(link)?.let { shrink(it) }
        } catch (e: Exception) {
            null
        }
        if (got == null) return if (file.exists()) BitmapFactory.decodeFile(file.path) else null
        try {
            file.outputStream().use { got.compress(Bitmap.CompressFormat.PNG, 100, it) }
        } catch (e: Exception) {
        }
        return got
    }

    /** The picture fitted in a PX × PX square, decoded no bigger than needed. */
    private fun shrink(data: ByteArray): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(data, 0, data.size, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        var sample = 1
        while (maxOf(bounds.outWidth, bounds.outHeight) / (sample * 2) >= PX) sample *= 2
        val bmp = BitmapFactory.decodeByteArray(data, 0, data.size, BitmapFactory.Options().apply { inSampleSize = sample }) ?: return null
        val scale = minOf(1f, PX.toFloat() / maxOf(bmp.width, bmp.height))
        if (scale >= 1f) return bmp
        return Bitmap.createScaledBitmap(bmp, maxOf(1, (bmp.width * scale).toInt()), maxOf(1, (bmp.height * scale).toInt()), true)
    }

    private fun name(link: String): String =
        MessageDigest.getInstance("SHA-256").digest(link.toByteArray()).take(10).joinToString("") { "%02x".format(it) } + ".png"
}
