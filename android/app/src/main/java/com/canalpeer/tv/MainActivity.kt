package com.canalpeer.tv

import android.app.Activity
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.graphics.Typeface
import android.net.Uri
import android.os.Bundle
import android.text.Editable
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextWatcher
import android.text.style.StyleSpan
import android.view.KeyEvent
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import mobile.Mobile

private var listsUpdated = false // since the process started

/**
 * Launcher screen, as the iPhone's: the Channels tab (the viewer's lists) and the
 * Watch tab (type or paste an id when there is no link to click).
 */
class MainActivity : Activity() {
    private lateinit var input: EditText
    private lateinit var error: TextView
    private lateinit var settings: SettingsPanel
    private lateinit var channels: ChannelsPage
    private var onLists = false
    private var started = false
    private var updateNote: String? = null // what the last "Check for updates" found
    private val onEngine = { settings.refresh() } // the setting went back to Off behind the panel

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        Mobile.setVpn(vpnMode, historyDir()) // before anything goes out, the update check included
        applySharing() // before the report
        Mobile.reportOpen(if (touchDevice(packageManager)) "android" else "android-tv", BuildConfig.VERSION_NAME, vpnMode, historyDir())
        input = findViewById(R.id.input)
        error = findViewById(R.id.error)
        findViewById<TextView>(R.id.wordmark).text = SpannableStringBuilder("swarm").apply {
            setSpan(StyleSpan(Typeface.BOLD), 0, 5, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        findViewById<TextView>(R.id.version).apply {
            text = getString(R.string.version, BuildConfig.VERSION_NAME)
            setOnClickListener { openNotes() }
        }
        val gear = findViewById<View>(R.id.settings_button)
        settings = SettingsPanel(this, findViewById(android.R.id.content),
            { settingRows(onVpn = { Mobile.setVpn(it, historyDir()) }, onDecoding = {}) + appRows() },
            { if (Mobile.vpnInUse()) getString(R.string.vpn_in_use) else null })
        gear.setOnClickListener { settings.open(returnTo = gear) }
        channels = ChannelsPage(this, findViewById(R.id.lists_page), ::play) { from -> settings.open(returnTo = from) }
        setUpTabs()
        findViewById<Button>(R.id.watch).setOnClickListener { watch() }
        findViewById<Button>(R.id.paste).setOnClickListener { paste() }
        input.setOnEditorActionListener { _, action, _ ->
            (action == EditorInfo.IME_ACTION_GO).also { if (it) watch() }
        }
        input.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
            override fun afterTextChanged(s: Editable?) = showError(false)
        })
        // The form is at most 420dp wide, as on the iPhone; full width below that.
        val form = findViewById<View>(R.id.form)
        val max = (420 * resources.displayMetrics.density).toInt()
        // On every layout: the Watch tab may be hidden (no width yet) when the activity starts.
        form.addOnLayoutChangeListener { v, _, _, _, _, _, _, _, _ ->
            if (v.width > max) v.post { v.layoutParams = v.layoutParams.apply { width = max } }
        }
        // On a TV the remote starts in the field; on a phone that would pop the keyboard up.
        if (!touchDevice(packageManager) && !onLists) input.requestFocus()
        Updater.check(this) { offerUpdate(it) }
        Mobile.sync(cacheDir.absolutePath)
        // Opened anew: not back from another app, nor redrawn by a rotation.
        if (savedInstanceState == null || !listsUpdated) {
            listsUpdated = true
            Lists.updateAll()
        }
        offerNotes()
    }

    // The settings that are about the app, not about what plays: here only, not over the player.
    private fun appRows() = listOf(
        actionRow(R.string.backup_title, listOf(R.string.backup_export, R.string.backup_import), R.string.backup_help) {
            if (it == 0) channels.exportBackup() else startActivity(Intent(this, ImportActivity::class.java))
        },
        actionRow(R.string.updates, listOf(R.string.updates_check), R.string.updates_help, { updateNote }) { checkForUpdate() },
        actionRow(R.string.about, listOf(R.string.whats_new_title), R.string.about_text,
            { getString(R.string.about_text) + "\n" + getString(R.string.version, BuildConfig.VERSION_NAME) + " · github.com/imcanar/swarm" }) { openNotes() },
    )

    private fun checkForUpdate() {
        fun say(s: String) {
            updateNote = s
            settings.refresh()
        }
        say(getString(R.string.updates_checking))
        Updater.check(this, onNone = { reached ->
            say(if (reached) getString(R.string.updates_latest, BuildConfig.VERSION_NAME) else getString(R.string.updates_offline))
        }) {
            say(getString(R.string.update_banner, it.name))
            offerUpdate(it)
            findViewById<View>(R.id.banner).performClick() // the viewer asked: no need to find the banner
        }
    }

    private fun offerUpdate(release: Release) {
        val banner = findViewById<TextView>(R.id.banner)
        val offerText = getString(R.string.update_banner, release.name)
        var busy = false
        banner.text = offerText
        banner.visibility = View.VISIBLE
        // The APK is ~80 MB, minutes on a TV: the banner shows the download.
        val onProgress = { pct: Int ->
            busy = true
            banner.text = if (pct < 0) getString(R.string.update_downloading)
                else getString(R.string.update_downloading_pct, pct)
        }
        val onDone = { opened: Boolean ->
            busy = false
            banner.text = if (opened) getString(R.string.update_installer) else offerText
        }
        // Recreated (a rotation) while it downloads: this banner follows that download.
        if (Updater.follow(onProgress, onDone)) busy = true
        banner.setOnClickListener {
            if (busy) return@setOnClickListener
            Updater.offer(this, release, onProgress, onDone)
        }
    }

    // The panel takes the remote's keys (and Back) while it is open.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean =
        (settings.isOpen && event.action == KeyEvent.ACTION_DOWN && settings.onKey(event.keyCode)) ||
            super.dispatchKeyEvent(event)

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (onLists && channels.onBack()) return
        @Suppress("DEPRECATION")
        super.onBackPressed()
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        channels.onResult(requestCode, resultCode == RESULT_OK, data)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        channels.onPermission(requestCode, grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED)
    }

    // The tabs: a bar at the bottom on a phone, a rail on the left on a TV, where
    // the screen is wide and the remote reaches the side first.
    private fun setUpTabs() {
        val tabs = findViewById<LinearLayout>(R.id.tabs)
        if (!touchDevice(packageManager)) {
            val shell = findViewById<LinearLayout>(R.id.shell)
            val pages = findViewById<View>(R.id.pages)
            shell.orientation = LinearLayout.HORIZONTAL
            shell.removeView(tabs)
            shell.addView(tabs, 0)
            tabs.orientation = LinearLayout.VERTICAL
            tabs.gravity = android.view.Gravity.CENTER_VERTICAL
            val dp = resources.displayMetrics.density
            tabs.layoutParams = LinearLayout.LayoutParams((104 * dp).toInt(), LinearLayout.LayoutParams.MATCH_PARENT)
            pages.layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.MATCH_PARENT, 1f)
            for (id in listOf(R.id.tab_lists, R.id.tab_watch)) {
                tabs.findViewById<View>(id).layoutParams =
                    LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, (88 * dp).toInt()).apply { topMargin = (8 * dp).toInt() }
            }
        }
        fun tab(id: Int, icon: Int, label: Int, lists: Boolean) = findViewById<View>(id).apply {
            findViewById<ImageView>(R.id.tab_icon).setImageResource(icon)
            findViewById<TextView>(R.id.tab_label).setText(label)
            contentDescription = getString(label)
            setOnClickListener { showTab(lists) }
        }
        tab(R.id.tab_lists, R.drawable.ic_tab_lists, R.string.lists_tab, true)
        tab(R.id.tab_watch, R.drawable.ic_tab_watch, R.string.watch_tab, false)
        // Where the viewer was; the first time, Channels if there are lists to show.
        val prefs = getSharedPreferences("settings", MODE_PRIVATE)
        showTab(prefs.getString("tab", null)?.let { it == "lists" } ?: Lists.lists.isNotEmpty(), focus = false)
    }

    private fun showTab(lists: Boolean, focus: Boolean = true) {
        onLists = lists
        getSharedPreferences("settings", MODE_PRIVATE).edit().putString("tab", if (lists) "lists" else "watch").apply()
        findViewById<View>(R.id.lists_page).visibility = if (lists) View.VISIBLE else View.GONE
        findViewById<View>(R.id.watch_page).visibility = if (lists) View.GONE else View.VISIBLE
        for ((id, on) in listOf(R.id.tab_lists to lists, R.id.tab_watch to !lists)) {
            val t = findViewById<View>(id)
            val color = getColor(if (on) R.color.accent else R.color.muted)
            t.findViewById<ImageView>(R.id.tab_icon).setColorFilter(color)
            t.findViewById<TextView>(R.id.tab_label).setTextColor(color)
            t.isSelected = on
        }
        if (started) {
            channels.show(lists)
            if (!lists) renderWatch()
        }
        if (!focus || touchDevice(packageManager)) return
        // On a TV the remote moves into the page it opened.
        findViewById<View>(R.id.pages).post { if (lists) channels.focusFirst() else input.requestFocus() }
    }

    // A TV remote cannot paste into the field. The link goes in and the focus moves
    // to Watch, so the next OK plays it.
    private fun paste() {
        val clip = getSystemService(ClipboardManager::class.java).primaryClip
        val text = clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(this)?.toString()?.trim()
        if (text.isNullOrEmpty()) {
            Toast.makeText(this, R.string.paste_empty, Toast.LENGTH_LONG).show()
            return
        }
        input.setText(text)
        input.setSelection(text.length)
        findViewById<View>(R.id.watch).requestFocus()
    }

    private fun watch() {
        val id = try {
            Mobile.normalize(input.text.toString().trim())
        } catch (e: Exception) {
            showError(true)
            return
        }
        play(id)
    }

    private fun play(id: String) =
        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("acestream://$id"), this, PlayerActivity::class.java)
            .putExtra(EXTRA_FROM_LAUNCHER, true))

    override fun onStart() {
        super.onStart()
        TvReceiver.start(this)
        // Back after a reboot or after the system ended it: the service does not restart itself.
        if (engineOn) EngineService.start(this)
        EngineService.observe(onEngine)
        started = true
        channels.show(onLists)
    }

    // Typing a link with a remote is a chore and many TVs open none from a
    // browser: the phone pastes it into the receiver's own page instead.
    private fun renderPhone() {
        val url = Mobile.receiverURL()
        val qr = if (url.isEmpty()) null else try {
            Mobile.qr(url).let { BitmapFactory.decodeByteArray(it, 0, it.size) }
        } catch (e: Exception) {
            null
        }
        findViewById<View>(R.id.phone).visibility = if (qr == null) View.GONE else View.VISIBLE
        if (qr == null) return
        findViewById<ImageView>(R.id.phone_qr).setImageBitmap(qr)
        findViewById<TextView>(R.id.phone_hint).text = getString(R.string.phone_hint, url)
    }

    override fun onStop() {
        super.onStop()
        TvReceiver.stop()
        EngineService.unobserve(onEngine)
        started = false
        channels.show(false)
    }

    override fun onResume() {
        super.onResume()
        if (!onLists) renderWatch() // the player may have just added a channel
    }

    // The Watch tab's own, filled in only when it shows.
    private fun renderWatch() {
        renderPhone()
        renderRecent()
    }

    // The channels this device played, under Watch. focusAt: the row to put the
    // focus on after a removal, so the remote does not fall off the list.
    private fun renderRecent(focusAt: Int = -1) {
        val list = findViewById<LinearLayout>(R.id.recent_list)
        // Back from the player the remote was on a row: it stays on that channel's row.
        val focusedId = currentFocus?.getTag(R.id.recent_play) as? String
        val entries = parseRecent(Mobile.history(historyDir()))
        list.removeAllViews()
        val shown = if (entries.isEmpty()) View.GONE else View.VISIBLE
        list.visibility = shown
        findViewById<View>(R.id.recent_title).visibility = shown
        val now = System.currentTimeMillis() / 1000
        entries.forEachIndexed { i, e ->
            val row = layoutInflater.inflate(R.layout.recent_row, list, false)
            row.findViewById<TextView>(R.id.recent_name).text =
                e.name.ifEmpty { getString(R.string.recent_unnamed, shortId(e.id)) }
            row.findViewById<TextView>(R.id.recent_when).text = agoText(ago(now, e.at))
            row.findViewById<TextView>(R.id.recent_id).text = shortId(e.id)
            row.findViewById<View>(R.id.recent_play).apply {
                setTag(R.id.recent_play, e.id)
                setOnClickListener { play(e.id) }
                setOnLongClickListener { recentOptions(e); true }
            }
            row.findViewById<View>(R.id.recent_remove).setOnClickListener {
                Mobile.forget(historyDir(), e.id)
                renderRecent(focusAt = i)
            }
            list.addView(row)
        }
        if (focusAt >= 0) {
            val next = list.getChildAt(minOf(focusAt, list.childCount - 1))
            (next?.findViewById<View>(R.id.recent_play) ?: findViewById<View>(R.id.watch)).requestFocus()
        } else if (focusedId != null) {
            (0 until list.childCount).map { list.getChildAt(it).findViewById<View>(R.id.recent_play) }
                .firstOrNull { it.getTag(R.id.recent_play) == focusedId }?.requestFocus()
        }
    }

    // A channel played here: into one of the lists, or its link to paste elsewhere.
    private fun recentOptions(e: RecentEntry) {
        val targets = Lists.lists.withIndex().filter { !it.value.fav }
        val labels = targets.map { getString(R.string.save_to, it.value.name) } + getString(R.string.copy_link)
        dialog().setTitle(e.name.ifEmpty { getString(R.string.recent_unnamed, shortId(e.id)) })
            .setItems(labels.toTypedArray()) { _, i ->
                if (i == targets.size) copyLink(e.id) else Lists.add(ListChannel(e.id, e.name), targets[i].index)
            }.show()
    }

    private fun agoText(a: Ago): String = when (a) {
        Ago.Now -> getString(R.string.recent_now)
        is Ago.Minutes -> getString(R.string.recent_minutes, a.n)
        is Ago.Hours -> getString(R.string.recent_hours, a.n)
        Ago.Yesterday -> getString(R.string.recent_yesterday)
        is Ago.Days -> getString(R.string.recent_days, a.n)
    }

    private fun showError(on: Boolean) {
        error.visibility = if (on) View.VISIBLE else View.GONE
        input.setBackgroundResource(if (on) R.drawable.field_bg_error else R.drawable.field_bg)
        input.setPadding((14 * resources.displayMetrics.density).toInt(), 0, (14 * resources.displayMetrics.density).toInt(), 0)
    }
}
