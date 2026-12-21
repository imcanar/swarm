package com.canalpeer.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.ProgressBar
import android.widget.TextView
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import java.text.DateFormat
import java.util.Date

/** The channels the player's arrows and swipes go through: the panel's list, in the order it shows them. */
fun neighbours(l: ChannelList?): List<ListChannel> =
    if (l == null || l.channels.size < 2) emptyList() else grouped(l.channels).flatMap { it.items }

/** The channel [step] places from [current] in [all], wrapping round; null if there is none to go to. */
fun zapTarget(all: List<ListChannel>, current: String, step: Int): String? {
    if (all.isEmpty()) return null
    val i = all.indexOfFirst { it.id == current }.let { if (it >= 0) it else if (step > 0) -1 else 0 }
    val n = all.size
    return all[((i + step) % n + n) % n].id.takeIf { it != current }
}

/** The channels whose rows (tagged with their id) are on screen. */
fun RecyclerView.channels(): List<String> = (0 until childCount).mapNotNull { getChildAt(it).tag as? String }

/** What a channel shows now, and what comes next, for the player's line under its name. */
fun Activity.nowLine(n: OnNow): String = n.title + (n.next?.let { next ->
    " · " + getString(R.string.guide_next, next, DateFormat.getTimeInstance(DateFormat.SHORT).format(Date((n.nextStart ?: 0) * 1000)))
} ?: "")

/**
 * The channels of the list playing, over the right of the picture, as the iPhone's
 * and the desktop player's panel: pick one to change to it.
 */
class ChannelPanel(
    private val a: Activity,
    root: View,
    private val current: () -> String,
    private val play: (String) -> Unit,
) {
    private val view = root.findViewById<View>(R.id.channel_panel)
    private val recycler = root.findViewById<RecyclerView>(R.id.panel_channels)
    private val empty = root.findViewById<View>(R.id.panel_empty)
    private val title = root.findViewById<TextView>(R.id.panel_title)
    private val adapter = Adapter()
    val isOpen get() = view.visibility == View.VISIBLE
    val visible get() = if (isOpen) recycler.channels() else emptyList()

    private sealed class Item {
        data class Group(val name: String) : Item()
        data class Row(val c: ListChannel) : Item()
    }

    init {
        recycler.layoutManager = LinearLayoutManager(a)
        recycler.adapter = adapter
        recycler.itemAnimator = null
        root.findViewById<View>(R.id.panel_close).setOnClickListener { close() }
        // At most 90% of a narrow phone.
        val max = (a.resources.displayMetrics.widthPixels * 0.9).toInt()
        view.layoutParams = view.layoutParams.apply { if (width > max) width = max }
    }

    fun open() {
        view.visibility = View.VISIBLE
        render()
        Lists.poke() // closed, only the channel playing was asked about
        val at = adapter.items.indexOfFirst { it is Item.Row && it.c.id == current() }
        if (at >= 0) (recycler.layoutManager as LinearLayoutManager).scrollToPositionWithOffset(at, recycler.height / 3)
        // The remote starts on the channel playing.
        recycler.post {
            val v = recycler.findViewHolderForAdapterPosition(maxOf(at, 0))?.itemView?.findViewById<View>(R.id.channel)
            (v ?: view.findViewById(R.id.panel_close)).requestFocus()
        }
    }

    fun close() {
        view.visibility = View.GONE
    }

    /** Redraws with what the lists, the guide and the signal say now. */
    @SuppressLint("NotifyDataSetChanged") // another list or new groups: the rows change wholesale
    fun render() {
        if (!isOpen) return
        val l = Lists.panelList(current())
        title.text = l?.name ?: a.getString(R.string.channels)
        empty.visibility = if (l == null) View.VISIBLE else View.GONE
        val items = if (l == null) emptyList() else Lists.groups(l).flatMap { g ->
            (if (g.key.isEmpty()) emptyList() else listOf(Item.Group(g.name))) + g.items.map { Item.Row(it) }
        }
        val same = items == adapter.items
        adapter.items = items
        if (same) adapter.notifyItemRangeChanged(0, items.size) else adapter.notifyDataSetChanged()
    }

    private inner class Adapter : RecyclerView.Adapter<RecyclerView.ViewHolder>() {
        var items: List<Item> = emptyList()

        override fun getItemCount() = items.size
        override fun getItemViewType(position: Int) = if (items[position] is Item.Group) 0 else 1

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): RecyclerView.ViewHolder {
            val v = LayoutInflater.from(a).inflate(if (viewType == 0) R.layout.panel_group else R.layout.channel_row, parent, false)
            if (viewType == 1) v.findViewById<View>(R.id.star).visibility = View.GONE
            return object : RecyclerView.ViewHolder(v) {}
        }

        override fun onBindViewHolder(h: RecyclerView.ViewHolder, position: Int) {
            when (val it = items[position]) {
                is Item.Group -> (h.itemView as TextView).text = it.name
                is Item.Row -> bind(h.itemView, it.c)
            }
        }
    }

    private fun bind(v: View, c: ListChannel) {
        v.tag = c.id
        val row = v.findViewById<View>(R.id.channel)
        val name = a.title(c)
        v.findViewById<TextView>(R.id.name).text = name
        val sub = v.findViewById<TextView>(R.id.sub)
        val bar = v.findViewById<ProgressBar>(R.id.progress)
        val now = Lists.now[c.id]
        sub.text = now?.title ?: c.group?.takeIf { it.isNotEmpty() } ?: shortId(c.id)
        sub.setTextColor(a.getColor(if (now != null) R.color.text else R.color.muted))
        bar.visibility = if (now != null) View.VISIBLE else View.GONE
        if (now != null) bar.progress = (now.progress(System.currentTimeMillis() / 1000.0) * 1000).toInt()
        Logos.show(a, c.logo, name, v.findViewById(R.id.logo), v.findViewById(R.id.initial))
        val live = Lists.signal(c.id)
        v.findViewById<View>(R.id.dot).apply {
            visibility = if (live == null) View.GONE else View.VISIBLE
            setBackgroundResource(if (live?.on == true) R.drawable.dot_on else R.drawable.dot_off)
        }
        row.setBackgroundResource(if (c.id == current()) R.drawable.panel_current_bg else R.drawable.channel_row_bg)
        row.contentDescription = listOfNotNull(name, now?.title).joinToString(", ")
        row.setOnClickListener { play(c.id) }
        row.setOnLongClickListener(null)
    }
}
