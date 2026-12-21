package com.canalpeer.tv

import android.provider.MediaStore
import android.os.Environment
import android.os.Build
import android.content.pm.PackageManager
import android.content.ContentValues
import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.text.Editable
import android.text.InputType
import android.text.TextWatcher
import android.view.KeyEvent
import android.view.LayoutInflater
import android.view.Menu
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.PopupMenu
import android.widget.ProgressBar
import android.widget.TextView
import androidx.core.content.FileProvider
import androidx.recyclerview.widget.ItemTouchHelper
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import java.io.File
import java.text.DateFormat
import java.util.Date

/** A dialog in the app's dark style. */
fun Activity.dialog(): AlertDialog.Builder = AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)

/** Copies a channel's link, to paste elsewhere (another device, a chat). */
fun Activity.copyLink(id: String) {
    getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("Swarm", aceLink(id)))
    android.widget.Toast.makeText(this, R.string.recent_copied, android.widget.Toast.LENGTH_SHORT).show()
}

/**
 * Asks for a text: a list's name, a link. [then] gets it as typed; Save with
 * nothing typed means none where that is allowed (a link, a channel's name).
 */
fun Activity.askText(title: String, message: String?, value: String, hint: String, link: Boolean, then: (String) -> Unit) {
    val field = EditText(this).apply {
        setText(value)
        setSelection(value.length)
        this.hint = hint
        isSingleLine = true
        inputType = if (link) InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            else InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES
    }
    val pad = (20 * resources.displayMetrics.density).toInt()
    val box = FrameLayout(this).apply { setPadding(pad, pad / 2, pad, 0); addView(field) }
    val d = dialog().setTitle(title).setView(box)
        .setPositiveButton(R.string.save) { _, _ -> then(field.text.toString()) }
        .setNegativeButton(R.string.cancel, null)
    if (!message.isNullOrEmpty()) d.setMessage(message)
    val dlg = d.create()
    // The keyboard's ✓ saves: on a TV, Back to leave the keyboard would close the dialog too.
    field.imeOptions = EditorInfo.IME_ACTION_DONE
    field.setOnEditorActionListener { _, action, _ ->
        (action == EditorInfo.IME_ACTION_DONE).also { if (it) dlg.getButton(AlertDialog.BUTTON_POSITIVE).performClick() }
    }
    dlg.show()
    field.requestFocus()
}

/**
 * The Channels tab: the open list's channels by group, with their logos, what each
 * shows now and their signal; a menu to pick the list and one to manage it. Touch
 * and remote alike: every action is a button or a long press (holding OK).
 */
class ChannelsPage(
    private val a: Activity,
    root: View,
    private val play: (String) -> Unit,
    private val openSettings: (View) -> Unit,
) {
    private val tv = !touchDevice(a.packageManager)
    private val recycler = root.findViewById<RecyclerView>(R.id.channels)
    private val search = root.findViewById<EditText>(R.id.search)
    private val note = root.findViewById<TextView>(R.id.lists_note)
    private val empty = root.findViewById<View>(R.id.lists_empty)
    private val listName = root.findViewById<TextView>(R.id.list_name)
    private val picker = root.findViewById<View>(R.id.list_picker)
    private val more = root.findViewById<View>(R.id.more_button)
    private val bar = listOf(picker, more, root.findViewById(R.id.search_button), root.findViewById<View>(R.id.lists_settings))
    private val adapter = Adapter()
    private var query = ""
    private var reordering = false
    private var picked = -1 // on a TV, the channel being moved while reordering
    private var pickedFrom = -1
    private var dragging = false // the order shown is ahead of the stored one
    private var shown = false
    private val onChange = { if (!dragging) render() }
    private val watched = object : Lists.Watch {
        override val list get() = Lists.current
        override val visible get() = recycler.channels()
    }

    private sealed class Item {
        abstract val key: String
        fun sameAs(o: Item) = if (this is Row) o is Row && c.id == o.c.id else o is Header && (this as Header).g.key == o.g.key
        data class Header(val g: ChannelGroup, val open: Boolean) : Item() {
            override val key get() = "g\u0001" + g.key
        }
        data class Row(val c: ListChannel) : Item() {
            override val key get() = "c\u0001" + c.id
        }
    }

    init {
        Lists.init(a)
        recycler.layoutManager = LinearLayoutManager(a)
        recycler.adapter = adapter
        recycler.itemAnimator = null // a redraw every few seconds (the guide, the signal) must not blink
        picker.setOnClickListener { pickList() }
        more.setOnClickListener { listMenu() }
        root.findViewById<View>(R.id.lists_settings).let { gear -> gear.setOnClickListener { openSettings(gear) } }
        root.findViewById<View>(R.id.search_button).setOnClickListener { toggleSearch() }
        root.findViewById<View>(R.id.empty_import).setOnClickListener { importInto(if (Lists.current?.channels?.isEmpty() == true) Lists.open else null) }
        root.findViewById<View>(R.id.empty_new).setOnClickListener { newList() }
        search.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) {
                query = s.toString().trim().lowercase()
                render()
            }
        })
    }

    /** The tab shows or hides: the guide and the signal stay fresh only while it shows. */
    fun show(on: Boolean) {
        if (on == shown) return
        shown = on
        if (on) {
            Lists.observe(onChange)
            Lists.watch(watched)
            render()
        } else {
            Lists.unobserve(onChange)
            Lists.unwatch(watched)
        }
    }

    /** Back: ends a reorder or a search first. True if it did. */
    fun onBack(): Boolean {
        if (reordering) {
            endReorder()
            return true
        }
        if (search.visibility == View.VISIBLE) {
            closeSearch()
            return true
        }
        return false
    }

    /** Where the remote goes when it enters the page from the tabs. */
    fun focusFirst() {
        val first = (0 until recycler.childCount).asSequence().map { recycler.getChildAt(it) }
            .mapNotNull { it.findViewById<View>(R.id.channel) ?: it.findViewById(R.id.group) }.firstOrNull()
        (first ?: empty.findViewById<View>(R.id.empty_import).takeIf { empty.visibility == View.VISIBLE } ?: picker).requestFocus()
    }

    // Drawing.

    private fun render() {
        val l = Lists.current
        listName.text = l?.name ?: a.getString(R.string.lists_tab)
        a.findViewById<View>(R.id.list_picker_arrow).visibility = if (Lists.lists.isEmpty()) View.GONE else View.VISIBLE
        more.visibility = if (l == null) View.GONE else View.VISIBLE
        // No search while reordering: a move takes the rows' positions in the whole list.
        a.findViewById<View>(R.id.search_button).visibility = if (l == null || l.channels.isEmpty() || reordering) View.GONE else View.VISIBLE
        renderNote(l)
        val items = items(l)
        renderEmpty(l, items)
        adapter.set(items)
    }

    private fun items(l: ChannelList?): List<Item> {
        if (l == null || l.channels.isEmpty()) return emptyList()
        // Every match, whatever group it is in; never while reordering, whose moves are by position in the list.
        if (query.isNotEmpty() && !reordering) return l.channels.filter(::matches).map { Item.Row(it) }
        val groups = Lists.groups(l)
        val named = groups.size > 1 || groups.firstOrNull()?.key?.isNotEmpty() == true
        if (!named || reordering) return l.channels.map { Item.Row(it) }
        return groups.flatMap { g ->
            val open = Lists.isOpen(g.key, l)
            listOf(Item.Header(g, open)) + if (open) g.items.map { Item.Row(it) } else emptyList()
        }
    }

    private fun matches(c: ListChannel): Boolean =
        c.name.lowercase().contains(query) || (c.group ?: "").lowercase().contains(query) || c.id.startsWith(query) ||
            Lists.now[c.id]?.title?.lowercase()?.contains(query) == true

    private fun renderNote(l: ChannelList?) {
        val text = when {
            reordering -> a.getString(if (tv) R.string.reorder_tv else R.string.reorder_touch)
            l?.epg == null -> null
            Lists.guideLoading -> a.getString(R.string.guide_loading)
            Lists.guideError != null -> a.getString(R.string.guide_failed, a.text(Lists.guideError!!))
            else -> null
        }
        note.text = text
        note.visibility = if (text == null) View.GONE else View.VISIBLE
    }

    private fun renderEmpty(l: ChannelList?, items: List<Item>) {
        val title = empty.findViewById<TextView>(R.id.lists_empty_title)
        val text = empty.findViewById<TextView>(R.id.lists_empty_text)
        val icon = empty.findViewById<View>(R.id.lists_empty_icon)
        val import = empty.findViewById<View>(R.id.empty_import)
        val new = empty.findViewById<View>(R.id.empty_new)
        val wasFocused = empty.findFocus() != null
        when {
            l == null -> {
                title.setText(R.string.lists_none_title)
                text.setText(R.string.lists_none)
            }
            l.channels.isEmpty() -> text.setText(R.string.list_empty)
            items.isEmpty() -> text.setText(R.string.no_matches)
        }
        val on = items.isEmpty()
        empty.visibility = if (on) View.VISIBLE else View.GONE
        recycler.visibility = if (on) View.GONE else View.VISIBLE
        title.visibility = if (l == null) View.VISIBLE else View.GONE
        icon.visibility = if (l == null) View.VISIBLE else View.GONE
        import.visibility = if (l == null || l.channels.isEmpty()) View.VISIBLE else View.GONE
        new.visibility = if (l == null) View.VISIBLE else View.GONE
        // Import sits low in the middle: from the bar, Down would rather take the closer rail.
        val down = if (import.visibility == View.VISIBLE && on) R.id.empty_import else View.NO_ID
        bar.forEach { it.nextFocusDownId = down }
        if (wasFocused && on) import.takeIf { it.visibility == View.VISIBLE }?.requestFocus()
        // Back from importing the first list on a TV: the remote goes to it, not to the tabs.
        if (wasFocused && !on && tv) recycler.post { focusFirst() }
    }

    private inner class Adapter : RecyclerView.Adapter<RecyclerView.ViewHolder>() {
        var items: List<Item> = emptyList()
        private val ids = HashMap<String, Long>()

        init {
            setHasStableIds(true) // the remote stays on its row across redraws
        }

        @SuppressLint("NotifyDataSetChanged") // another list, search or groups: the rows change wholesale
        fun set(new: List<Item>) {
            val same = new.size == items.size && new.indices.all { new[it].sameAs(items[it]) }
            items = new
            if (same) notifyItemRangeChanged(0, new.size) else notifyDataSetChanged()
        }

        override fun getItemCount() = items.size
        override fun getItemId(position: Int) = ids.getOrPut(items[position].key) { ids.size.toLong() }
        override fun getItemViewType(position: Int) = if (items[position] is Item.Header) 0 else 1

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): RecyclerView.ViewHolder {
            val v = LayoutInflater.from(a).inflate(if (viewType == 0) R.layout.group_row else R.layout.channel_row, parent, false)
            return object : RecyclerView.ViewHolder(v) {}
        }

        override fun onBindViewHolder(h: RecyclerView.ViewHolder, position: Int) {
            when (val it = items[position]) {
                is Item.Header -> bindHeader(h.itemView, it)
                is Item.Row -> bindRow(h, it.c)
            }
        }
    }

    private fun bindHeader(v: View, h: Item.Header) {
        val name = h.g.name.ifEmpty { a.getString(R.string.no_group) }
        v.findViewById<TextView>(R.id.group_name).apply {
            text = name
            setTextColor(a.getColor(if (h.open) R.color.ink else R.color.muted))
        }
        v.findViewById<TextView>(R.id.group_count).text = h.g.items.size.toString()
        v.findViewById<View>(R.id.chevron).rotation = if (h.open) 90f else 0f
        v.contentDescription = a.getString(if (h.open) R.string.group_close else R.string.group_open, name)
        v.setOnClickListener { Lists.current?.let { l -> Lists.toggle(h.g.key, l) } }
    }

    private fun bindRow(h: RecyclerView.ViewHolder, c: ListChannel) {
        val v = h.itemView
        v.tag = c.id
        val row = v.findViewById<View>(R.id.channel)
        val title = a.title(c)
        v.findViewById<TextView>(R.id.name).text = title
        val sub = v.findViewById<TextView>(R.id.sub)
        val bar = v.findViewById<ProgressBar>(R.id.progress)
        val now = Lists.now[c.id]
        if (now != null) {
            sub.text = now.title
            sub.setTextColor(a.getColor(R.color.text))
            bar.visibility = View.VISIBLE
            bar.progress = (now.progress(System.currentTimeMillis() / 1000.0) * 1000).toInt()
        } else {
            sub.text = c.group?.takeIf { it.isNotEmpty() } ?: shortId(c.id)
            sub.setTextColor(a.getColor(R.color.muted))
            bar.visibility = View.GONE
        }
        Logos.show(a, c.logo, title, v.findViewById(R.id.logo), v.findViewById(R.id.initial))
        val live = Lists.signal(c.id)
        v.findViewById<View>(R.id.dot).apply {
            visibility = if (live == null) View.GONE else View.VISIBLE
            setBackgroundResource(if (live?.on == true) R.drawable.dot_on else R.drawable.dot_off)
        }
        val liveText = live?.let { if (it.on) a.getString(R.string.live_on, it.peers) else a.getString(R.string.live_off) }
        row.contentDescription = listOfNotNull(title, now?.title, liveText).joinToString(", ")
        val fav = Lists.isFav(c.id)
        v.findViewById<ImageButton>(R.id.star).apply {
            visibility = if (reordering) View.GONE else View.VISIBLE
            setImageResource(if (fav) R.drawable.ic_star else R.drawable.ic_star_border)
            contentDescription = a.getString(if (fav) R.string.fav_remove else R.string.fav_add)
            setOnClickListener { Lists.toggleFav(c, Lists.current) }
        }
        row.isActivated = reordering && picked == h.bindingAdapterPosition
        row.setOnClickListener {
            when {
                !reordering -> play(c.id)
                tv -> pick(h)
            }
        }
        row.setOnLongClickListener {
            if (!reordering) options(c)
            !reordering // while reordering, a long press drags (on a touchscreen)
        }
        // On a TV, Up and Down move the channel picked up.
        row.setOnKeyListener { _, code, e ->
            if (!reordering || picked < 0 || e.action != KeyEvent.ACTION_DOWN) return@setOnKeyListener false
            val to = when (code) {
                KeyEvent.KEYCODE_DPAD_UP -> picked - 1
                KeyEvent.KEYCODE_DPAD_DOWN -> picked + 1
                else -> return@setOnKeyListener false
            }
            if (to in adapter.items.indices) moveShown(picked, to).also { picked = to; recycler.scrollToPosition(to) }
            true
        }
    }

    // Reordering: drag on a touchscreen, pick up and move with the remote on a TV.

    private fun moveShown(from: Int, to: Int) {
        adapter.items = adapter.items.moved(from, to)
        adapter.notifyItemMoved(from, to)
    }

    private val drag = ItemTouchHelper(object : ItemTouchHelper.SimpleCallback(ItemTouchHelper.UP or ItemTouchHelper.DOWN, 0) {
        private var from = -1
        private var to = -1

        override fun isLongPressDragEnabled() = reordering && !tv

        override fun onMove(rv: RecyclerView, vh: RecyclerView.ViewHolder, target: RecyclerView.ViewHolder): Boolean {
            if (from < 0) from = vh.bindingAdapterPosition
            to = target.bindingAdapterPosition
            dragging = true
            moveShown(vh.bindingAdapterPosition, to)
            return true
        }

        override fun onSwiped(vh: RecyclerView.ViewHolder, direction: Int) {}

        override fun clearView(rv: RecyclerView, vh: RecyclerView.ViewHolder) {
            super.clearView(rv, vh)
            if (from >= 0 && to >= 0 && from != to) Lists.move(Lists.open, from, to)
            from = -1
            to = -1
            dragging = false
        }
    }).also { it.attachToRecyclerView(recycler) }

    private fun pick(h: RecyclerView.ViewHolder) {
        val at = h.bindingAdapterPosition
        if (picked < 0) {
            picked = at
            pickedFrom = at
            dragging = true
        } else {
            drop()
        }
        adapter.notifyItemRangeChanged(0, adapter.itemCount)
    }

    private fun drop() {
        if (picked >= 0 && pickedFrom >= 0 && picked != pickedFrom) Lists.move(Lists.open, pickedFrom, picked)
        picked = -1
        pickedFrom = -1
        dragging = false
    }

    private fun startReorder() {
        closeSearch()
        reordering = true
        render()
        recycler.scrollToPosition(0)
        // After the menu closes and gives the focus back to its button, and the rows are laid out.
        if (tv) recycler.post { focusFirst() }
    }

    private fun endReorder(focus: Boolean = true) {
        drop()
        reordering = false
        render()
        recycler.scrollToPosition(0)
        if (tv && focus) recycler.post { focusFirst() }
    }

    // Search.

    private fun toggleSearch() = if (search.visibility == View.VISIBLE) closeSearch() else openSearch()

    private fun openSearch() {
        if (reordering) endReorder(focus = false) // a filtered list would move the wrong channels; the remote goes to the field
        search.visibility = View.VISIBLE
        search.requestFocus()
        if (!tv) a.getSystemService(InputMethodManager::class.java).showSoftInput(search, 0)
    }

    private fun closeSearch() {
        if (search.visibility != View.VISIBLE) return
        a.getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(search.windowToken, 0)
        search.setText("")
        search.visibility = View.GONE
    }

    // Menus.

    private fun pickList() {
        if (Lists.lists.isEmpty()) return newList()
        val m = PopupMenu(a, picker)
        Lists.lists.forEachIndexed { i, l -> m.menu.add(0, i, i, (if (l.fav) "★ " else "") + "${l.name} (${l.channels.size})") }
        m.menu.add(1, -1, Lists.lists.size, "+ " + a.getString(R.string.new_list))
        m.setOnMenuItemClickListener { item ->
            if (item.itemId < 0) newList() else open(item.itemId)
            true
        }
        m.show()
    }

    private fun open(i: Int) {
        if (reordering) endReorder()
        closeSearch()
        Lists.open = i
        Lists.watch(watched) // its guide and signal now, not at the next half minute
        render()
        recycler.scrollToPosition(0)
    }

    private fun listMenu() {
        val l = Lists.current ?: return
        val m = PopupMenu(a, more)
        val actions = mutableListOf<Pair<Int, () -> Unit>>()
        fun add(res: Int, act: () -> Unit) {
            m.menu.add(0, actions.size, actions.size, res)
            actions += res to act
        }
        add(R.string.import_act) { importInto(null) }
        add(R.string.new_list) { newList() }
        if (l.source != null) add(R.string.update) { Lists.update(Lists.open) }
        add(R.string.info_act) { ListInfo.show(a, Lists.open) }
        if (!l.fav) add(R.string.link_act) {
            a.askText(a.getString(R.string.link_act), a.getString(R.string.link_title, l.name), l.source ?: "",
                a.getString(R.string.link_field), link = true) { Lists.setSource(Lists.open, it) }
        }
        add(R.string.guide_act) {
            a.askText(a.getString(R.string.guide_act), a.getString(R.string.guide_title, l.name), l.epg ?: "",
                a.getString(R.string.guide_field), link = true) { Lists.setGuide(Lists.open, it) }
        }
        if (l.channels.size > 1) add(R.string.reorder) { startReorder() }
        if (l.channels.isNotEmpty()) add(R.string.share_m3u) { share(l) }
        if (!l.fav) add(R.string.rename) {
            a.askText(a.getString(R.string.rename_title), null, l.name, a.getString(R.string.list_name), link = false) {
                Lists.rename(Lists.open, it)
            }
        }
        add(R.string.delete) {
            val at = Lists.open
            a.dialog().setMessage(a.getString(R.string.delete_ask, l.name, l.channels.size))
                .setPositiveButton(R.string.delete) { _, _ -> Lists.delete(at) }
                .setNegativeButton(R.string.cancel, null).show()
        }
        add(R.string.backup_act) { backup() }
        m.setOnMenuItemClickListener { actions[it.itemId].second(); true }
        m.show()
    }

    private fun newList() =
        a.askText(a.getString(R.string.new_list), a.getString(R.string.new_list_help), "", a.getString(R.string.list_name), link = false) {
            Lists.newList(it)
        }

    private fun importInto(into: Int?) {
        val i = Intent(a, ImportActivity::class.java)
        if (into != null) i.putExtra(ImportActivity.EXTRA_INTO, into)
        a.startActivity(i)
    }

    /** A channel's options: what the iPhone does with a swipe or a long press. */
    private fun options(c: ListChannel) {
        val l = Lists.current ?: return
        val fav = Lists.isFav(c.id)
        val labels = mutableListOf<String>()
        val acts = mutableListOf<() -> Unit>()
        fun add(res: Int, act: () -> Unit) {
            labels += a.getString(res)
            acts += act
        }
        add(R.string.watch) { play(c.id) }
        add(if (fav) R.string.fav_remove else R.string.fav_add) { Lists.toggleFav(c, l) }
        add(R.string.copy_link) { a.copyLink(c.id) }
        if (!l.fav) add(R.string.rename) {
            a.askText(a.getString(R.string.rename_channel), null, c.name, a.getString(R.string.channel_name), link = false) {
                Lists.renameChannel(c.id, Lists.open, it)
            }
        }
        add(R.string.remove) { Lists.remove(c.id, Lists.open) }
        a.dialog().setTitle(a.title(c)).setItems(labels.toTypedArray()) { _, i -> acts[i]() }.show()
    }

    /** The list as an M3U file, through the system's share sheet: a file, as a big list is too much for a text. */
    private fun share(l: ChannelList) {
        try {
            val dir = File(a.cacheDir, "share").apply { mkdirs() }
            val safe = l.name.replace(Regex("[^\\p{L}\\p{N} ._-]"), "").trim().ifEmpty { "list" }.take(60)
            val f = File(dir, "$safe.m3u").apply { writeText(m3u(l)) }
            val uri = FileProvider.getUriForFile(a, "${a.packageName}.files", f)
            val send = Intent(Intent.ACTION_SEND).setType("audio/x-mpegurl")
                .putExtra(Intent.EXTRA_STREAM, uri).putExtra(Intent.EXTRA_SUBJECT, l.name)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            a.startActivity(Intent.createChooser(send, a.getString(R.string.share_m3u)))
        } catch (e: ActivityNotFoundException) {
            Lists.say(a.getString(R.string.no_share))
        } catch (e: Exception) {
            Lists.say(a.getString(R.string.no_share))
        }
    }

    private fun backup() {
        a.dialog().setTitle(R.string.backup_title).setMessage(R.string.backup_help)
            .setPositiveButton(R.string.backup_export) { _, _ -> exportBackup() }
            .setNeutralButton(R.string.backup_import) { _, _ -> importInto(null) }
            .setNegativeButton(R.string.cancel, null).show()
    }

    /** The lists in a file: where the viewer says on a phone, in Downloads on a TV, whose picker does not answer the remote. */
    fun exportBackup() {
        if (tv) return saveToDownloads()
        val create = Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
            .setType("application/json").putExtra(Intent.EXTRA_TITLE, BACKUP_FILE)
        try {
            a.startActivityForResult(create, REQ_BACKUP)
        } catch (e: ActivityNotFoundException) {
            Lists.say(a.getString(R.string.no_file_picker))
        }
    }

    private fun saveToDownloads() {
        // Up to Android 9 the folder needs the storage permission; later, a file of one's own does not.
        if (Build.VERSION.SDK_INT < 29 && a.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) != PackageManager.PERMISSION_GRANTED) {
            return a.requestPermissions(arrayOf(Manifest.permission.WRITE_EXTERNAL_STORAGE), REQ_BACKUP)
        }
        Lists.exportBackup { text ->
            val name = if (text == null) null else try { writeDownload(text) } catch (e: Exception) { null }
            Lists.say(if (name == null) a.getString(R.string.backup_failed) else a.getString(R.string.backup_saved, name))
        }
    }

    /** Never over an earlier backup. Returns the file's name. */
    private fun writeDownload(text: String): String? {
        if (Build.VERSION.SDK_INT >= 29) {
            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, BACKUP_FILE)
                put(MediaStore.Downloads.MIME_TYPE, "application/json")
            }
            val r = a.contentResolver
            val uri = r.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: return null
            r.openOutputStream(uri)?.use { it.write(text.toByteArray()) } ?: return null
            return r.query(uri, arrayOf(MediaStore.Downloads.DISPLAY_NAME), null, null, null)?.use { if (it.moveToFirst()) it.getString(0) else null } ?: BACKUP_FILE
        }
        @Suppress("DEPRECATION")
        val dir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS).apply { mkdirs() }
        val f = freeName(BACKUP_FILE) { File(dir, it).exists() }.let { File(dir, it) }
        f.writeText(text)
        return f.name
    }

    /** The answer to the storage permission: the backup goes on, or says it could not be made. */
    fun onPermission(req: Int, granted: Boolean) {
        if (req != REQ_BACKUP) return
        if (granted) saveToDownloads() else Lists.say(a.getString(R.string.backup_failed))
    }

    /** The activity hands back the file picked for a backup. */
    fun onResult(req: Int, ok: Boolean, data: Intent?) {
        if (req != REQ_BACKUP) return
        val uri = data?.data ?: return
        if (!ok) return
        Lists.exportBackup { text ->
            val done = text != null && try {
                a.contentResolver.openOutputStream(uri, "wt")?.use { it.write(text.toByteArray()) } != null
            } catch (e: Exception) {
                false
            }
            if (!done) Lists.say(a.getString(R.string.backup_failed))
        }
    }

    companion object {
        const val REQ_BACKUP = 41
        private const val BACKUP_FILE = "swarm-lists.json"
    }
}

/** [name], or "name (1).ext", "name (2).ext"… : the first one not [taken]. */
fun freeName(name: String, taken: (String) -> Boolean): String {
    val dot = name.lastIndexOf('.').let { if (it < 0) name.length else it }
    return generateSequence(0) { it + 1 }.map { if (it == 0) name else name.substring(0, dot) + " ($it)" + name.substring(dot) }.first { !taken(it) }
}

/** What a list has: how many channels are named, have logos, guide ids; its guide and its signal. */
object ListInfo {
    fun show(a: Activity, i: Int) {
        val l = Lists.lists.getOrNull(i) ?: return
        val c = l.channels
        val n = c.size
        fun of(k: Int) = a.getString(R.string.info_of, k, n)
        val rows = mutableListOf<Pair<Int, String>>()
        rows += R.string.info_channels to n.toString()
        rows += R.string.info_named to of(c.count { it.name.isNotEmpty() })
        val logos = c.mapNotNull { it.logo?.takeIf { s -> s.isNotEmpty() } }
        val hosts = logos.mapNotNull(::host).groupingBy { it }.eachCount().entries.sortedByDescending { it.value }.take(2).map { it.key }
        rows += R.string.info_logos to (of(logos.size) + if (hosts.isEmpty()) "" else " · " + a.getString(R.string.info_logo_from, hosts.joinToString(", ")))
        rows += R.string.info_tvg to of(c.count { !it.tvg.isNullOrEmpty() })
        val groups = Lists.groups(l).count { it.key.isNotEmpty() }
        rows += R.string.info_groups to if (groups == 0) a.getString(R.string.info_none) else groups.toString()
        val guide = host(l.epg)
        val guideText = when {
            guide == null -> a.getString(R.string.info_no)
            i != Lists.open -> guide
            Lists.guideLoading -> guide + " · " + a.getString(R.string.guide_loading)
            Lists.guideError != null -> guide + " · " + a.text(Lists.guideError!!)
            else -> {
                val now = a.getString(R.string.info_guide_now, guide, c.count { Lists.now.containsKey(it.id) })
                val day = { t: Long -> DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(Date(t * 1000)) }
                Lists.guideInfo?.let { g -> now + "\n" + a.text(guideCoverage(g, n, System.currentTimeMillis() / 1000, day)) } ?: now
            }
        }
        rows += R.string.info_guide to guideText
        rows += R.string.info_link to (host(l.source) ?: a.getString(R.string.info_no))
        if (i == Lists.open && n > 0) {
            val on = c.count { Lists.live[it.id]?.on == true }
            val off = c.count { Lists.live[it.id]?.on == false }
            val live = a.getString(R.string.info_live_counts, on, off, n - on - off) +
                if (Lists.liveChecking) " · " + a.getString(R.string.info_live_checking) else ""
            rows += R.string.info_live to live
        }
        val text = rows.joinToString("\n\n") { (k, v) -> a.getString(k) + "\n" + v }
        a.dialog().setTitle(l.name).setMessage(text).setPositiveButton(R.string.close, null).show()
    }
}
