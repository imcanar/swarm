package com.canalpeer.tv

import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.ClipboardManager
import android.content.ComponentName
import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.EditText
import android.widget.PopupMenu
import android.widget.TextView
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.Charset
import java.nio.charset.CodingErrorAction
import kotlin.concurrent.thread

/**
 * Reads a list file's text whatever it was saved as: UTF-8 (with or without a
 * byte-order mark), UTF-16 (Windows Notepad's "Unicode"), or Windows-1252 (old
 * Spanish lists) when it is not valid UTF-8.
 */
fun readText(b: ByteArray): String {
    fun has(vararg p: Int) = b.size >= p.size && p.indices.all { b[it].toInt() and 0xff == p[it] }
    return when {
        has(0xef, 0xbb, 0xbf) -> String(b, 3, b.size - 3, Charsets.UTF_8)
        has(0xff, 0xfe) -> String(b, 2, b.size - 2, Charsets.UTF_16LE)
        has(0xfe, 0xff) -> String(b, 2, b.size - 2, Charsets.UTF_16BE)
        else -> try {
            Charsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT).decode(ByteBuffer.wrap(b)).toString()
        } catch (e: CharacterCodingException) {
            String(b, Charset.forName("windows-1252"))
        }
    }
}

data class FileManager(val pkg: String, val activity: String, val label: String, val app: String) {
    val component get() = ComponentName(pkg, activity)
}

/**
 * One entry per app: Total Commander has two, and the one that does not carry the app's
 * own name answers with a file:// path, which Swarm may not read.
 */
fun onePerApp(all: List<FileManager>): List<FileManager> =
    all.groupBy { it.pkg }.values.map { of -> of.firstOrNull { it.label == it.app } ?: of.first() }

/** Import a list: from a link, a pasted text or a file; or a backup's lists. */
class ImportActivity : Activity() {
    private lateinit var link: EditText
    private lateinit var text: EditText
    private lateinit var go: Button
    private lateinit var again: Button
    private lateinit var error: TextView
    private var into: Int? = null // null: as a new list
    private var found: FoundList? = null
    private var fetch: Lists.Fetch? = null
    private var busy = false
    private var fileText: String? = null // a file opened: too big for the field, kept here
    private var fileBackup = false // whether it is a backup, found with it off the main thread
    // Its callbacks come late: a screen closed meanwhile shows nothing.
    private val gone get() = isFinishing || isDestroyed

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_import)
        Lists.init(this)
        link = findViewById(R.id.import_link)
        text = findViewById(R.id.import_text)
        go = findViewById(R.id.import_go)
        again = findViewById(R.id.import_again)
        error = findViewById(R.id.import_error)
        into = intent.getIntExtra(EXTRA_INTO, -1).takeIf { it in Lists.lists.indices && !Lists.lists[it].fav }
        findViewById<View>(R.id.import_back).setOnClickListener { finish() }
        findViewById<View>(R.id.import_paste).setOnClickListener { paste() }
        findViewById<View>(R.id.import_file).setOnClickListener { openFile() }
        findViewById<View>(R.id.import_into).setOnClickListener { pickInto(it) }
        go.setOnClickListener { if (found == null) check() else save() }
        again.setOnClickListener { showFound(null) }
        link.setOnEditorActionListener { _, action, _ -> (action == EditorInfo.IME_ACTION_GO).also { if (it) check() } }
        // At most 560dp wide, as a sheet: full width below that. On every new width: a
        // rotation keeps this screen (configChanges), so a Check or Save under way lands here.
        val form = findViewById<View>(R.id.import_form)
        val max = (560 * resources.displayMetrics.density).toInt()
        val edge = form.paddingLeft
        form.addOnLayoutChangeListener { v, l, _, r, _, oldL, _, oldR, _ ->
            if (r - l == oldR - oldL) return@addOnLayoutChangeListener
            val side = if (v.width > max) (v.width - max) / 2 else edge
            if (side != v.paddingLeft) v.post { v.setPadding(side, v.paddingTop, side, v.paddingBottom) }
        }
        renderInto()
        if (!touchDevice(packageManager)) link.requestFocus()
    }

    override fun onDestroy() {
        super.onDestroy()
        fetch?.cancel()
    }

    // A TV remote cannot paste into the field.
    private fun paste() {
        val clip = getSystemService(ClipboardManager::class.java).primaryClip
        val t = clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(this)?.toString()?.trim()
        if (t.isNullOrEmpty()) return Lists.say(getString(R.string.paste_empty))
        // A link goes in the link field; anything else is a list to read.
        if (!t.contains('\n') && isWebLink(t)) {
            link.setText(t)
            link.setSelection(t.length)
        } else {
            text.setText(t)
        }
        go.requestFocus()
    }

    private fun openFile() {
        if (!touchDevice(packageManager)) {
            val managers = fileManagers()
            if (managers.size == 1) return pick(get().setComponent(managers[0].component))
            if (managers.size > 1) {
                AlertDialog.Builder(this)
                    .setTitle(R.string.open_file)
                    .setItems(managers.map { it.label }.toTypedArray()) { _, i -> pick(get().setComponent(managers[i].component)) }
                    .show()
                return
            }
        }
        pick(Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*"))
    }

    private fun get() = Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")

    private fun pick(intent: Intent) {
        try {
            startActivityForResult(intent, REQ_FILE)
        } catch (e: ActivityNotFoundException) {
            Lists.say(getString(R.string.no_file_picker)) // Fire TV has no document picker
        }
    }

    // The file managers (X-plore, Total Commander) a TV can open a file with. Asked by name,
    // not through the system's chooser: on a Fire TV the system's own picker outranks them
    // there and opens alone, and it stops answering the remote at the first key.
    private fun fileManagers(): List<FileManager> {
        val pm = packageManager
        val system = listOf(Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*"),
            Intent("android.provider.action.PICK_IMAGES"))
            .flatMap { pm.queryIntentActivities(it, 0) }.map { it.activityInfo.packageName }.toSet()
        return onePerApp(pm.queryIntentActivities(get(), 0).map { it.activityInfo }.filter { it.exported && it.packageName !in system }.map {
            FileManager(it.packageName, it.name, it.loadLabel(pm).toString(), it.applicationInfo.loadLabel(pm).toString())
        })
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != REQ_FILE || resultCode != RESULT_OK) return
        val uri = data?.data ?: return
        if (busy) return
        showError(null)
        working(true)
        // Up to 20 MB read, decoded and looked at: seconds on an old Fire TV, off the main thread.
        thread(name = "import-file") {
            var read: String? = null
            var backup = false
            val err = try {
                val b = contentResolver.openInputStream(uri)?.use { it.readNBytesCompat(MAX_FILE + 1) }
                when {
                    b == null -> Msg(R.string.file_unreadable)
                    b.size > MAX_FILE -> Msg(R.string.file_too_big)
                    else -> {
                        val t = readText(b)
                        read = t
                        backup = isBackup(t)
                        null
                    }
                }
            } catch (e: OutOfMemoryError) {
                Msg(R.string.file_too_big)
            } catch (e: Exception) {
                Msg(R.string.file_unreadable)
            }
            val got = read
            val gotBackup = backup
            runOnUiThread {
                if (gone) return@runOnUiThread
                working(false)
                if (got == null) return@runOnUiThread showError(err)
                fileText = got
                fileBackup = gotBackup
                check()
            }
        }
    }

    private fun check() {
        if (busy) return
        hideKeyboard()
        showError(null)
        val file = fileText
        val pasted = file ?: text.text.toString()
        fileText = null
        val l = link.text.toString().trim()
        when {
            pasted.isNotBlank() && (if (file != null) fileBackup else isBackup(pasted)) -> {
                working(true)
                Lists.restoreBackup(pasted) { m ->
                    if (gone) return@restoreBackup Lists.say(m)
                    working(false)
                    if (m.res == R.string.backup_done) {
                        Lists.say(m)
                        finish()
                    } else {
                        showError(m)
                    }
                }
            }
            pasted.isNotBlank() -> {
                working(true)
                Lists.parse(pasted) { f ->
                    if (gone) return@parse
                    working(false)
                    when {
                        f == null -> showError(Msg(R.string.fetch_too_big))
                        f.channels.isEmpty() -> showError(Msg(R.string.no_channels_text))
                        else -> showFound(f)
                    }
                }
            }
            l.isNotEmpty() -> {
                if (!isWebLink(l)) return showError(Msg(R.string.fetch_bad_link))
                working(true)
                fetch = Lists.fetch(l) { f, err ->
                    if (gone) return@fetch
                    working(false)
                    when {
                        f == null -> showError(err ?: Msg(R.string.fetch_failed))
                        f.channels.isEmpty() -> showError(Msg(R.string.no_channels_link))
                        else -> showFound(f)
                    }
                }
            }
            else -> link.requestFocus()
        }
    }

    private fun save() {
        val f = found ?: return
        working(true)
        Lists.keep(f, into) { m ->
            if (gone) return@keep Lists.say(m) // saved all the same: say so
            working(false)
            if (m.res == R.string.lists_not_saved || m.res == R.string.lists_full) return@keep showError(m)
            Lists.say(m)
            finish()
        }
    }

    private fun working(on: Boolean) {
        busy = on
        go.isEnabled = !on
        go.text = if (on) "…" else getString(if (found == null) R.string.check else R.string.save)
    }

    private fun showError(m: Msg?) {
        error.text = m?.let { text(it) }
        error.visibility = if (m == null) View.GONE else View.VISIBLE
    }

    private fun showFound(f: FoundList?) {
        found = f
        findViewById<View>(R.id.import_ask).visibility = if (f == null) View.VISIBLE else View.GONE
        findViewById<View>(R.id.import_found).visibility = if (f == null) View.GONE else View.VISIBLE
        again.visibility = if (f == null) View.GONE else View.VISIBLE
        go.text = getString(if (f == null) R.string.check else R.string.save)
        // A list found at a link may name itself: a new list takes that name.
        if (f == null) return run { go.requestFocus() }
        val c = f.channels
        val n = c.size
        findViewById<TextView>(R.id.found_title).text = f.name?.let { getString(R.string.found_named, it) } ?: getString(R.string.found)
        val groups = grouped(c).count { it.key.isNotEmpty() }
        val rows = listOf(
            getString(R.string.info_channels) to n.toString(),
            getString(R.string.info_named) to getString(R.string.info_of, c.count { it.name.isNotEmpty() }, n),
            getString(R.string.info_logos) to getString(R.string.info_of, c.count { !it.logo.isNullOrEmpty() }, n),
            getString(R.string.info_groups) to if (groups == 0) getString(R.string.info_none) else groups.toString(),
            getString(R.string.info_guide) to (host(f.epg) ?: getString(R.string.info_no)),
        ) + listOfNotNull(host(f.source)?.let { getString(R.string.info_link) to it })
        findViewById<TextView>(R.id.found_counts).text = rows.joinToString("\n") { (k, v) -> "$k: $v" }
        val names = c.take(8).joinToString("\n") { ch ->
            title(ch) + (ch.group?.takeIf { it.isNotEmpty() }?.let { "  ·  $it" } ?: "")
        }
        findViewById<TextView>(R.id.found_names).text = if (n > 8) names + "\n" + getString(R.string.and_more, n - 8) else names
        renderInto()
        go.requestFocus()
        findViewById<View>(R.id.import_scroll).scrollTo(0, 0)
    }

    private fun pickInto(anchor: View) {
        val m = PopupMenu(this, anchor)
        m.menu.add(0, -1, 0, R.string.as_new_list)
        Lists.lists.forEachIndexed { i, l -> if (!l.fav) m.menu.add(0, i, i + 1, l.name) }
        m.setOnMenuItemClickListener {
            into = it.itemId.takeIf { i -> i >= 0 }
            renderInto()
            true
        }
        m.show()
    }

    private fun renderInto() {
        val l = into?.let { Lists.lists.getOrNull(it) }
        findViewById<Button>(R.id.import_into).text = l?.name ?: getString(R.string.as_new_list)
        findViewById<TextView>(R.id.import_where).text =
            if (l != null) getString(R.string.import_into, l.name) else getString(R.string.import_new)
    }

    private fun hideKeyboard() {
        currentFocus?.let { getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(it.windowToken, 0) }
    }

    companion object {
        const val EXTRA_INTO = "into"
        private const val REQ_FILE = 7
        private const val MAX_FILE = 20 shl 20
    }
}

/** Up to [max] bytes (InputStream.readNBytes is Android 13+). */
private fun java.io.InputStream.readNBytesCompat(max: Int): ByteArray {
    val out = java.io.ByteArrayOutputStream()
    val buf = ByteArray(64 * 1024)
    while (out.size() < max) {
        val n = read(buf, 0, minOf(buf.size, max - out.size()))
        if (n < 0) break
        out.write(buf, 0, n)
    }
    return out.toByteArray()
}
