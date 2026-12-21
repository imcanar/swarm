-- Swarm's controls over the video, like the iPhone app's: they show on
-- mouse move, hide after 4 s unless paused, and every button sends the same
-- script-message the keys do (input.conf), so the app decides everything.

local assdraw = require "mp.assdraw"
local utils = require "mp.utils"

local HIDE_AFTER = 4
local INK = "F4F2F1" -- BGR of #f1f2f4
local ACCENT = "3DB3F2" -- BGR of #f2b33d
local PANEL = "1F1917" -- BGR of #17191f
-- No dimming of the picture: a thin dark outline keeps the icons readable on any frame.
local OUTLINE = "\\bord1.5\\3c&H15110F&\\shad0"

local overlay = mp.create_osd_overlay("ass-events")

-- The mouse-pos property is mpv 0.37's. An older mpv (a distribution's, on
-- Linux) has mp.get_mouse_pos instead, in the same OSD pixels, and no hover:
-- the pointer counts as over the window.
local HAS_MOUSE_POS = mp.get_property_native("mouse-pos") ~= nil
local function mouse_pos()
    local pos = mp.get_property_native("mouse-pos")
    if pos or not mp.get_mouse_pos then return pos end
    local x, y = mp.get_mouse_pos()
    if x then return {x = x, y = y, hover = true} end
end
local visible, paused, hide_timer = false, false, nil
local buttons = {} -- {x1, y1, x2, y2, action}, rebuilt on every draw
local bar = nil -- {x1, y1, x2, y2} of the progress bar, movies only
local vbar = nil -- {x1, y1, x2, y2} of the volume bar
local audio_menu = false -- the list of audio tracks is open
local rows = {} -- {x1, y1, x2, y2, track id} of the list's rows
local last_click = 0
-- The mini player ("p", player.go): the app says when the window is one, and
-- the controls keep to what fits it.
local mini = false
-- Send to TV: the app lists the TVs (script-message canalpeer-tvs) and asks
-- for the list to choose from when there are several (canalpeer-tv-choose).
local tvs, tv_on = {}, ""
local tv_menu = false
local tv_rows = {} -- {x1, y1, x2, y2, name} of the list's rows
-- The settings panel: the app tells the mode (script-message canalpeer-vpn).
local settings_open = false
local vpn_mode, vpn_inuse = "auto", false
local panel_x = nil -- left edge of the open panel
local vpn_rows = {} -- {x1, y1, x2, y2, mode} of its options
local VPN_MODES = {
    {"auto", "Automatic", "Direct; through WARP if nothing connects."},
    {"on", "On", "All the app goes through WARP."},
    {"off", "Off", "Never through WARP."},
}
-- The app passes --script-opts=canalpeer-lang=es on a Spanish system; the
-- wording is the Android app's (values-es/strings.xml).
local ES = mp.get_opt("canalpeer-lang") == "es"
-- nolists is ASS: \N breaks the line.
local TXT = {
    settings = "Settings", inuse = "In use now: through WARP", track = "Track ",
    channels = "Channels", other = "Other", nolists = "No lists yet.\\NMake one on the start screen.",
}
if ES then
    VPN_MODES = {
        {"auto", "Automática", "Directo; por WARP si no conecta."},
        {"on", "Activada", "Toda la app pasa por WARP."},
        {"off", "Desactivada", "Nunca por WARP."},
    }
    TXT = {
        settings = "Ajustes", inuse = "En uso ahora: por WARP", track = "Pista ",
        channels = "Canales", other = "Otros", nolists = "Aún no tienes listas.\\NCrea una en la pantalla de inicio.",
    }
end

local function send(action) mp.commandv("script-message", "canalpeer", action) end

-- The channel panel, over the left of the picture: the app sends the channels
-- of one of the viewer's lists (script-message canalpeer-channels, panel.go),
-- with what each shows now from the list's guide and its logo, a raw BGRA
-- picture that overlay-add draws over the controls.
local DIM = "B8B2AD" -- BGR of #adb2b8
local SELECT = "3A332E" -- BGR of #2e333a
local LOGO_BG = "312822" -- BGR of #222831, the launcher's
local LIVE_ON = "6ECF3E" -- BGR of #3ecf6e: someone broadcasts the channel
local LIVE_OFF = "4D48E5" -- BGR of #e5484d: nobody does
local MAX_LOGOS = 40 -- mpv keeps 64 overlays
local chan = nil -- {list, current, px, items = {{id, name, group, logo, now = {t, s, e, n, ns}}}}
local chan_open = false
local chan_view = {} -- its rows, in the list's order: {item = ...} or {group = name}
local chan_sel, chan_top, chan_follow = 1, 1, true -- the selected row, the first shown, and whether to keep the first in view
local chan_rows = {} -- {x1, y1, x2, y2, id, row} of the rows drawn
local chan_x2 = nil -- right edge of the open panel
local chan_page = 1 -- the rows that fit
local logos_shown = {} -- overlay id -> what it shows

-- shape draws one button centred on (cx, cy), r = half its size.
local function shape(ass, kind, cx, cy, r)
    ass:new_event()
    ass:append(string.format("{\\an7\\pos(0,0)%s\\1c&H%s&}", OUTLINE, INK))
    ass:draw_start()
    if kind == "play" then
        ass:move_to(cx - r * 0.5, cy - r * 0.7); ass:line_to(cx + r * 0.7, cy); ass:line_to(cx - r * 0.5, cy + r * 0.7)
    elseif kind == "pause" then
        ass:rect_cw(cx - r * 0.55, cy - r * 0.7, cx - r * 0.15, cy + r * 0.7)
        ass:rect_cw(cx + r * 0.15, cy - r * 0.7, cx + r * 0.55, cy + r * 0.7)
    elseif kind == "stop" then -- back to the launcher: an arrow pointing left
        local t = r * 0.13
        ass:move_to(cx - r * 0.7, cy); ass:line_to(cx - r * 0.1, cy - r * 0.6); ass:line_to(cx + r * 0.05, cy - r * 0.45)
        ass:line_to(cx - r * 0.3, cy - t); ass:line_to(cx + r * 0.7, cy - t); ass:line_to(cx + r * 0.7, cy + t)
        ass:line_to(cx - r * 0.3, cy + t); ass:line_to(cx + r * 0.05, cy + r * 0.45); ass:line_to(cx - r * 0.1, cy + r * 0.6)
    elseif kind == "volume" or kind == "mute" then -- a speaker, with sound or crossed out
        ass:move_to(cx - r * 0.8, cy - r * 0.3); ass:line_to(cx - r * 0.4, cy - r * 0.3); ass:line_to(cx, cy - r * 0.75)
        ass:line_to(cx, cy + r * 0.75); ass:line_to(cx - r * 0.4, cy + r * 0.3); ass:line_to(cx - r * 0.8, cy + r * 0.3)
        if kind == "volume" then
            ass:rect_cw(cx + r * 0.25, cy - r * 0.3, cx + r * 0.4, cy + r * 0.3)
            ass:rect_cw(cx + r * 0.55, cy - r * 0.6, cx + r * 0.7, cy + r * 0.6)
        else
            local t = r * 0.1
            for _, d in ipairs({1, -1}) do
                local x1, y1, x2, y2 = cx + r * 0.25, cy - d * r * 0.35, cx + r * 0.85, cy + d * r * 0.35
                ass:move_to(x1 - t, y1 + d * t); ass:line_to(x1 + t, y1 - d * t); ass:line_to(x2 + t, y2 - d * t); ass:line_to(x2 - t, y2 + d * t)
            end
        end
    elseif kind == "audio" then -- a speech bubble
        ass:round_rect_cw(cx - r * 0.75, cy - r * 0.6, cx + r * 0.75, cy + r * 0.35, r * 0.2)
        ass:move_to(cx - r * 0.45, cy + r * 0.3); ass:line_to(cx - r * 0.45, cy + r * 0.8); ass:line_to(cx - r * 0.05, cy + r * 0.3)
    elseif kind == "gear" then -- eight teeth round a hole
        local n, ro, ri = 8, r * 0.8, r * 0.58
        for i = 0, n * 4 - 1 do
            local a = (i - 0.5) * math.pi * 2 / (n * 4)
            local rr = (i % 4 < 2) and ro or ri
            local x, y = cx + rr * math.cos(a), cy + rr * math.sin(a)
            if i == 0 then ass:move_to(x, y) else ass:line_to(x, y) end
        end
        local hole = r * 0.25 -- drawn the other way round: a hole in the fill
        for i = 0, 11 do
            local a = -i * math.pi * 2 / 12
            local x, y = cx + hole * math.cos(a), cy + hole * math.sin(a)
            if i == 0 then ass:move_to(x, y) else ass:line_to(x, y) end
        end
    elseif kind == "list" then -- the channels: three rows, each a dot and a line
        local t = r * 0.11
        for i = -1, 1 do
            local y = cy + i * r * 0.5
            ass:rect_cw(cx - r * 0.75, y - t, cx - r * 0.5, y + t)
            ass:rect_cw(cx - r * 0.3, y - t, cx + r * 0.75, y + t)
        end
    elseif kind == "mini" then -- a window with a smaller one in its corner
        local t = r * 0.12
        ass:rect_cw(cx - r * 0.8, cy - r * 0.6, cx + r * 0.8, cy + r * 0.6)
        ass:rect_ccw(cx - r * 0.8 + t, cy - r * 0.6 + t, cx + r * 0.8 - t, cy + r * 0.6 - t)
        ass:rect_cw(cx + r * 0.05, cy + r * 0.05, cx + r * 0.6, cy + r * 0.45)
    elseif kind == "tv" then -- a screen on its stand
        local t = r * 0.12
        ass:rect_cw(cx - r * 0.8, cy - r * 0.6, cx + r * 0.8, cy + r * 0.4)
        ass:rect_ccw(cx - r * 0.8 + t, cy - r * 0.6 + t, cx + r * 0.8 - t, cy + r * 0.4 - t)
        ass:rect_cw(cx - r * 0.4, cy + r * 0.55, cx + r * 0.4, cy + r * 0.55 + t)
    elseif kind == "fullscreen" then
        local a, t = r * 0.7, r * 0.18
        for _, s in ipairs({{-1, -1}, {1, -1}, {-1, 1}, {1, 1}}) do
            local x, y = cx + s[1] * a, cy + s[2] * a
            ass:rect_cw(math.min(x, x - s[1] * a * 0.6), math.min(y, y - s[2] * t), math.max(x, x - s[1] * a * 0.6), math.max(y, y - s[2] * t))
            ass:rect_cw(math.min(x, x - s[1] * t), math.min(y, y - s[2] * a * 0.6), math.max(x, x - s[1] * t), math.max(y, y - s[2] * a * 0.6))
        end
    end
    ass:draw_stop()
end

local function label(ass, text, cx, cy, size, color)
    ass:new_event()
    ass:append(string.format("{\\an5\\pos(%d,%d)\\fs%d\\b1%s\\1c&H%s&}%s", cx, cy, size, OUTLINE, color, text))
end

-- line writes text starting at x, centred on y.
local function line(ass, text, x, y, size, color, bold)
    ass:new_event()
    ass:append(string.format("{\\an4\\pos(%d,%d)\\fs%d\\b%d%s\\1c&H%s&}%s", x, y, size, bold and 1 or 0, OUTLINE, color, text))
end

-- panel draws the settings over the right of the picture, under the top buttons.
local function panel(ass, w, h, s, top)
    vpn_rows, panel_x = {}, nil
    if not settings_open then return end
    panel_x = w * 0.52
    ass:new_event()
    ass:append(string.format("{\\an7\\pos(0,0)\\bord0\\shad0\\1c&H%s&\\1a&H20&}", PANEL))
    ass:draw_start()
    ass:rect_cw(panel_x, 0, w, h)
    ass:draw_stop()
    local x, y = panel_x + 32 * s, top + 64 * s
    line(ass, TXT.settings, x, y, 30 * s, INK, true)
    y = y + 52 * s
    line(ass, "VPN (WARP)", x, y, 24 * s, INK, true)
    local help = VPN_MODES[1][3]
    for _, m in ipairs(VPN_MODES) do
        y = y + 40 * s
        local on = m[1] == vpn_mode
        if on then help = m[3] end
        line(ass, (on and "● " or "    ") .. m[2], x, y, 24 * s, on and ACCENT or INK, on)
        vpn_rows[#vpn_rows + 1] = {panel_x, y - 18 * s, w, y + 18 * s, m[1]}
    end
    y = y + 44 * s
    line(ass, help, x, y, 19 * s, INK, false)
    if vpn_inuse then line(ass, TXT.inuse, x, y + 30 * s, 19 * s, ACCENT, false) end
end

local LANGS = {
    spa = "Spanish", es = "Spanish", eng = "English", en = "English", cat = "Catalan", ca = "Catalan",
    fra = "French", fre = "French", fr = "French", deu = "German", ger = "German", de = "German",
    ita = "Italian", it = "Italian", por = "Portuguese", pt = "Portuguese", eus = "Basque", baq = "Basque",
    glg = "Galician", gl = "Galician", rus = "Russian", ru = "Russian", ara = "Arabic", ar = "Arabic",
}
local LANGS_ES = {
    Spanish = "Español", English = "Inglés", Catalan = "Catalán", French = "Francés", German = "Alemán",
    Italian = "Italiano", Portuguese = "Portugués", Basque = "Euskera", Galician = "Gallego",
    Russian = "Ruso", Arabic = "Árabe",
}

local function audio_tracks()
    local list = {}
    for _, t in ipairs(mp.get_property_native("track-list") or {}) do
        if t.type == "audio" then list[#list + 1] = t end
    end
    return list
end

-- track_name says what a viewer needs to choose: language, title, channels.
local function track_name(t, n)
    local parts = {}
    local lang = t.lang and (LANGS[t.lang:lower()] or t.lang:upper())
    if ES and lang then lang = LANGS_ES[lang] or lang end
    parts[#parts + 1] = lang or (TXT.track .. n)
    if t.title and t.title ~= "" then parts[#parts + 1] = t.title end
    local ch = t["demux-channel-count"]
    if ch == 6 then parts[#parts + 1] = "5.1" elseif ch == 8 then parts[#parts + 1] = "7.1" elseif ch == 1 then parts[#parts + 1] = "Mono" end
    return table.concat(parts, " · ")
end

local function clock(t)
    t = math.max(0, math.floor(t))
    local h, m, sec = math.floor(t / 3600), math.floor(t / 60) % 60, t % 60
    if h > 0 then return string.format("%d:%02d:%02d", h, m, sec) end
    return string.format("%d:%02d", m, sec)
end

-- rect draws a bar's stretch from xa to xb, alpha "00" solid to "A0" faint.
local function rect(ass, xa, xb, y, t, alpha)
    ass:new_event()
    ass:append(string.format("{\\an7\\pos(0,0)%s\\1c&H%s&\\1a&H%s&}", OUTLINE, INK, alpha))
    ass:draw_start()
    ass:rect_cw(xa, y - t, xb, y + t)
    ass:draw_stop()
end

-- progress draws the movie's bar along the bottom. Live streams report a
-- growing duration too, but are not seekable (measured).
local function progress(ass, w, h, s)
    bar = nil
    local dur = mp.get_property_number("duration")
    if not dur or dur <= 0 or not mp.get_property_bool("seekable") then return end
    local pos = mp.get_property_number("time-pos") or 0
    local x1, x2, y, t = 120 * s, w - 120 * s, h - 40 * s, 3 * s
    rect(ass, x1, x2, y, t, "A0")
    rect(ass, x1, x1 + (x2 - x1) * math.min(pos / dur, 1), y, t, "00")
    label(ass, clock(pos), 60 * s, y, 22 * s, INK)
    label(ass, clock(dur), w - 60 * s, y, 22 * s, INK)
    bar = {x1, y - 16 * s, x2, y + 16 * s, dur}
end

-- esc keeps a list's text from being read as ASS tags.
local function esc(text)
    return (text:gsub("\\", "\\\239\187\191"):gsub("{", "\\{"):gsub("[\r\n]", " "))
end

-- fit cuts text to about width pixels at size, by characters (UTF-8); a clip
-- catches what the estimate lets through.
local function fit(text, width, size, bold)
    local max, n, out = math.floor(width / (size * (bold and 0.54 or 0.47))), 0, {}
    for ch in text:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
        n = n + 1
        if n > max then
            if #out > 0 then out[#out] = "…" end
            return table.concat(out)
        end
        out[n] = ch
    end
    return text
end

-- chars splits text into its UTF-8 characters.
local function chars(text)
    local out = {}
    for ch in text:gmatch("[%z\1-\127\194-\244][\128-\191]*") do out[#out + 1] = ch end
    return out
end

-- wrap breaks text into lines of about width pixels at size, between words
-- (a word longer than a line is cut), max_lines at most, the last one ending
-- in "…" when text goes on.
local function wrap(text, width, size, max_lines)
    local per = math.max(1, math.floor(width / (size * 0.44)))
    local lines, line, n = {}, {}, 0
    local function push()
        lines[#lines + 1] = table.concat(line)
        line, n = {}, 0
    end
    for word in text:gmatch("%S+") do
        local cs = chars(word)
        if n > 0 and n + 1 + #cs > per then push() end
        if n > 0 then line[#line + 1] = " "; n = n + 1 end
        for _, ch in ipairs(cs) do
            if n >= per then push() end
            line[#line + 1] = ch
            n = n + 1
        end
    end
    if n > 0 then push() end
    if #lines > max_lines then
        local kept = {}
        for k = 1, max_lines do kept[k] = lines[k] end
        local last = chars(kept[max_lines])
        if #last >= per then last[#last] = nil end
        kept[max_lines] = table.concat(last) .. "…"
        lines = kept
    end
    return lines
end

-- upper is string.upper that knows the accented letters of a group's name.
local UPPER = {["á"] = "Á", ["é"] = "É", ["í"] = "Í", ["ó"] = "Ó", ["ú"] = "Ú", ["ñ"] = "Ñ", ["ü"] = "Ü", ["ç"] = "Ç", ["à"] = "À", ["è"] = "È", ["ò"] = "Ò"}
local function upper(text)
    return (text:upper():gsub("\195[\160-\191]", UPPER))
end

-- box fills a rectangle, alpha "00" solid.
local function box(ass, x1, y1, x2, y2, color, alpha, round)
    ass:new_event()
    ass:append(string.format("{\\an7\\pos(0,0)\\bord0\\shad0\\1c&H%s&\\1a&H%s&}", color, alpha))
    ass:draw_start()
    if round then ass:round_rect_cw(x1, y1, x2, y2, round) else ass:rect_cw(x1, y1, x2, y2) end
    ass:draw_stop()
end

-- text writes one line from x, centred on y, cut at the clip's right edge.
local function text(ass, str, x, y, size, color, bold, clip)
    ass:new_event()
    ass:append(string.format("{\\an4\\pos(%d,%d)\\fs%d\\b%d\\bord0\\shad0\\1c&H%s&\\clip(0,0,%d,%d)}%s",
        x, y, size, bold and 1 or 0, color, clip[1], clip[2], str))
end

-- The groups opened in the panel, by list and name: closed at first, like the
-- launcher's, except the one of the channel playing when the panel opens.
local chan_opened = {}
local function group_key(g) return (chan and chan.list or "") .. "\1" .. g end

local function chan_build()
    chan_view = {}
    local items = chan and chan.items or {}
    local grouped, count = false, {}
    for _, it in ipairs(items) do
        local g = it.group or ""
        if g ~= "" then grouped = true end
        count[g] = (count[g] or 0) + 1
    end
    -- As the launcher shows it: a group's name heads its channels, once each
    -- time the group changes; they follow while it is open.
    local group, open = nil, true
    for _, it in ipairs(items) do
        local g = it.group or ""
        if grouped and g ~= group then
            group = g
            open = chan_opened[group_key(g)] == true
            chan_view[#chan_view + 1] = {group = g ~= "" and g or TXT.other, key = group_key(g), open = open, count = count[g]}
        end
        if open then chan_view[#chan_view + 1] = {item = it} end
    end
end

-- chan_find is the row of channel id, or nil.
local function chan_find(id)
    if not id then return nil end
    for i, v in ipairs(chan_view) do
        if v.item and v.item.id == id then return i end
    end
end

local function chan_first() return 1 end

-- chan_move moves the selection d rows, groups' names included (Enter opens them).
local function chan_move(d)
    chan_sel = math.max(1, math.min(#chan_view, chan_sel + d))
    chan_follow = true
end

-- chan_toggle opens or closes the group headed by row i, or set to open.
local function chan_toggle(i, open)
    local v = chan_view[i]
    if not v or not v.group then return end
    if open == nil then open = not v.open end
    chan_opened[v.key] = open or nil
    chan_build()
    for j, w in ipairs(chan_view) do -- the same header, wherever it is now
        if w.key == v.key then chan_sel = j break end
    end
    chan_follow = true
end

-- chan_group_of is the header row above row i.
local function chan_group_of(i)
    for j = i, 1, -1 do
        if chan_view[j] and chan_view[j].group then return j end
    end
end

local function chan_current()
    for _, it in ipairs(chan and chan.items or {}) do
        if it.id == chan.current then return it end
    end
end

local function clock_of(t) return os.date("%H:%M", t) end

-- sync_logos shows the pictures list asks for and removes the rest, touching
-- only what changed: the controls are drawn again every second.
local function sync_logos(list)
    local px = chan and chan.px or 56
    for n = 1, MAX_LOGOS do
        local l = list[n]
        local key = l and string.format("%s|%d|%d", l.file, l.x, l.y)
        if key ~= logos_shown[n] then
            if l then
                mp.command_native({name = "overlay-add", id = n, x = l.x, y = l.y, file = l.file,
                    offset = 0, fmt = "bgra", w = px, h = px, stride = px * 4})
            else
                mp.command_native({name = "overlay-remove", id = n})
            end
            logos_shown[n] = key
        end
    end
end

-- chan_panel draws the channels over the left of the picture, under the top
-- buttons, and returns the logos to show.
local function chan_panel(ass, w, h, s, top)
    chan_rows, chan_x2 = {}, nil
    local logos = {}
    if not chan_open or not chan then return logos end
    local x2 = math.floor(math.min(math.max(w * 0.34, 360 * s), w * 0.9))
    chan_x2 = x2
    box(ass, 0, 0, x2, h, PANEL, "20")
    local x, y = math.floor(24 * s), top + 60 * s
    local clip = {x2 - 12 * s, h}
    local head = TXT.channels
    if (chan.list or "") ~= "" then head = head .. " · " .. chan.list end
    text(ass, esc(fit(head, x2 - x - 16 * s, 26 * s, true)), x, y, 26 * s, INK, true, clip)
    if #chan_view == 0 then
        text(ass, TXT.nolists, x, y + 56 * s, 19 * s, DIM, false, clip)
        return logos
    end
    local px = chan.px or 56
    local rh, gh = math.max(math.floor(64 * s), px + 10), math.floor(40 * s)
    local y0, bottom = math.floor(y + 28 * s), h - 12 * s
    local tx = x + px + math.floor(14 * s)
    local tw = x2 - tx - 18 * s
    -- A row grows with its programme, shown whole over as many lines as it
    -- takes (6 at most): a name line, then those, then the bar.
    local PAD, NAME_H, LINE_H, BAR_H = 9 * s, 26 * s, 21 * s, 10 * s
    local progs = {} -- row -> its programme's lines, made once per draw
    local function prog_lines(i)
        local p = chan_view[i].item and chan_view[i].item.now
        if not p then return nil end
        if not progs[i] then
            progs[i] = wrap(clock_of(p.s) .. "–" .. clock_of(p.e) .. " · " .. (p.t or ""), tw, 17 * s, 6)
        end
        return progs[i]
    end
    local function height(i)
        if chan_view[i].group then return gh end
        local l = prog_lines(i)
        if not l then return rh end
        return math.max(rh, math.floor(PAD * 2 + NAME_H + #l * LINE_H + BAR_H))
    end
    -- last_shown is the last row that fits when the panel starts at row first.
    local function last_shown(first)
        local yy, last = y0, first - 1
        for i = first, #chan_view do
            yy = yy + height(i)
            if yy > bottom then break end
            last = i
        end
        return last
    end
    chan_page = math.max(1, math.floor((bottom - y0) / rh))
    chan_top = math.max(1, math.min(chan_top, #chan_view))
    if chan_follow then
        if chan_sel < chan_top then chan_top = chan_sel end
        if chan_top > 1 and chan_view[chan_top - 1].group then chan_top = chan_top - 1 end -- with its group's name
        while chan_top < chan_sel and last_shown(chan_top) < chan_sel do chan_top = chan_top + 1 end
    end
    -- No empty space at the end while rows above are hidden.
    while chan_top > 1 do
        local yy = y0
        for i = chan_top - 1, #chan_view do
            yy = yy + height(i)
            if yy > bottom then break end
        end
        if yy > bottom then break end
        chan_top = chan_top - 1
    end

    local now = os.time()
    local yy = y0
    for i = chan_top, #chan_view do
        local v, hh = chan_view[i], height(i)
        if yy + hh > bottom then break end
        if v.group then
            -- A button: the arrow points down while open, the count on the right.
            if i == chan_sel then box(ass, 0, yy, x2, yy + hh, SELECT, "30") end
            local cy, r = yy + hh / 2, 5 * s
            ass:new_event()
            ass:append(string.format("{\\an7\\pos(0,0)\\bord0\\shad0\\1c&H%s&}", DIM))
            ass:draw_start()
            if v.open then
                ass:move_to(x, cy - r * 0.6); ass:line_to(x + 2 * r, cy - r * 0.6); ass:line_to(x + r, cy + r * 0.8)
            else
                ass:move_to(x + r * 0.3, cy - r); ass:line_to(x + r * 1.9, cy); ass:line_to(x + r * 0.3, cy + r)
            end
            ass:draw_stop()
            local n = tostring(v.count or 0)
            text(ass, esc(fit(upper(v.group), x2 - x - 70 * s, 16 * s, true)), x + 18 * s, cy, 16 * s, v.open and INK or DIM, true, clip)
            ass:new_event()
            ass:append(string.format("{\\an6\\pos(%d,%d)\\fs%d\\b0\\bord0\\shad0\\1c&H%s&}%s", x2 - 16 * s, cy, 15 * s, DIM, n))
            chan_rows[#chan_rows + 1] = {0, yy, x2, yy + hh, nil, i}
        else
            local it = v.item
            local cur = it.id == chan.current
            if i == chan_sel then box(ass, 0, yy, x2, yy + hh, SELECT, "30") end
            if cur then box(ass, 0, yy + 6 * s, 4 * s, yy + hh - 6 * s, ACCENT, "00") end
            local lx, ly = x, math.floor(yy + (hh - px) / 2)
            -- Whether anyone broadcasts it now (status.go), left of the logo:
            -- overlay-add pictures cover whatever ASS draws under them.
            if it.live == "on" or it.live == "off" then
                local d, cy = 5 * s, yy + hh / 2
                box(ass, x / 2 - d, cy - d, x / 2 + d, cy + d, it.live == "on" and LIVE_ON or LIVE_OFF, "00", d)
            end
            box(ass, lx, ly, lx + px, ly + px, LOGO_BG, "00", 8 * s)
            if it.logo and #logos < MAX_LOGOS then
                logos[#logos + 1] = {file = it.logo, x = lx, y = ly}
            else -- the launcher's stand-in: the name's first letter
                local first = (it.name or "?"):match("^[%z\1-\127\194-\244][\128-\191]*") or "?"
                label(ass, esc(first:upper()), lx + px / 2, ly + px / 2, 24 * s, DIM)
            end
            local p, lines = it.now, prog_lines(i)
            local name_y = lines and yy + PAD + NAME_H / 2 or yy + hh / 2
            text(ass, esc(fit(it.name or "", tw, 22 * s, true)), tx, name_y, 22 * s, cur and ACCENT or INK, true, clip)
            if lines then
                for k, l in ipairs(lines) do
                    text(ass, esc(l), tx, yy + PAD + NAME_H + (k - 0.5) * LINE_H, 17 * s, DIM, false, clip)
                end
                if p.e and p.s and p.e > p.s then
                    local by = yy + PAD + NAME_H + #lines * LINE_H + BAR_H / 2
                    local done = math.max(0, math.min(1, (now - p.s) / (p.e - p.s)))
                    box(ass, tx, by - 1.5 * s, tx + tw, by + 1.5 * s, INK, "C0")
                    box(ass, tx, by - 1.5 * s, tx + tw * done, by + 1.5 * s, ACCENT, "00")
                end
            end
            chan_rows[#chan_rows + 1] = {0, yy, x2, yy + hh, it.id, i}
        end
        yy = yy + hh
    end
    return logos
end

local function draw()
    local w, h = mp.get_osd_size()
    if not visible or not w or w == 0 then
        overlay:remove()
        buttons, bar, vbar, rows, audio_menu, vpn_rows, panel_x = {}, nil, nil, {}, false, {}, nil
        tv_menu, tv_rows = false, {}
        chan_rows, chan_x2 = {}, nil
        sync_logos({})
        return
    end
    local s = math.max(0.6, math.min(h / 720, 2))
    local ass = assdraw.ass_new()
    local top, r = 48 * s, 18 * s
    panel(ass, w, h, s, top) -- first: the top buttons stay on them
    local logos = chan_panel(ass, w, h, s, top)

    buttons = {}
    local function button(kind, action, cx, cy, r)
        if kind == "-5" or kind == "+5" then
            label(ass, kind, cx, cy, 44 * s, INK)
        elseif kind == "info" then
            label(ass, "i", cx, cy, 40 * s, INK)
        else
            shape(ass, kind, cx, cy, r)
        end
        buttons[#buttons + 1] = {cx - r * 1.4, cy - r * 1.4, cx + r * 1.4, cy + r * 1.4, action}
    end
    local cx, cy, gap = w / 2, h / 2, 150 * s
    button("-5", "back", cx - gap, cy, 26 * s)
    button(paused and "play" or "pause", "pause", cx, cy, 36 * s)
    button("+5", "forward", cx + gap, cy, 26 * s)
    button("stop", "stop", 48 * s, top, r)
    if mini then -- a small window: back, the centre's buttons, a movie's bar, and out of it
        rows, tv_rows, vbar = {}, {}, nil
        button("mini", "mini", w - 48 * s, top, r)
        progress(ass, w, h, s)
        overlay.res_x, overlay.res_y, overlay.data = w, h, ass.text
        overlay:update()
        sync_logos(logos)
        return
    end
    -- Volume: the speaker mutes, the bar beside it sets the level (0-100).
    local muted, vol = mp.get_property_bool("mute"), mp.get_property_number("volume") or 100
    button((muted or vol == 0) and "mute" or "volume", "mute", 104 * s, top, r)
    local vx1, vx2 = 134 * s, 254 * s
    rect(ass, vx1, vx2, top, 3 * s, "A0")
    if not muted then rect(ass, vx1, vx1 + (vx2 - vx1) * math.min(vol / 100, 1), top, 3 * s, "00") end
    vbar = {vx1, top - 16 * s, vx2, top + 16 * s}
    if chan then button("list", "channels", 296 * s, top, r) end
    -- What plays, at the top: the channel and, with a guide, what it shows.
    local playing = not chan_open and not settings_open and chan_current()
    local room = w - 2 * (#tvs > 0 and 410 or 350) * s
    if playing and room > 120 * s then
        local title = playing.name or ""
        if playing.now and (playing.now.t or "") ~= "" then title = title .. " · " .. playing.now.t end
        label(ass, esc(fit(title, room, 22 * s, true)), w / 2, top, 22 * s, INK)
    end
    button("mini", "mini", w - 110 * s, top, r)
    button("info", "info", w - 172 * s, top, r)
    button("gear", "settings", w - 234 * s, top, r)
    -- Send to TV, with a TV to send to; lit while one plays the channel.
    tv_rows = {}
    if #tvs > 0 then
        local tx = w - 358 * s
        if tv_on ~= "" then box(ass, tx - r * 1.2, top - r * 1.2, tx + r * 1.2, top + r * 1.2, ACCENT, "60", 6 * s) end
        button("tv", "tv", tx, top, r)
        if tv_menu then
            local y, size = top + 56 * s, 24 * s
            for _, name in ipairs(tvs) do
                ass:new_event()
                ass:append(string.format("{\\an6\\pos(%d,%d)\\fs%d\\b1%s\\1c&H%s&}%s", w - 48 * s, y, size, OUTLINE, INK, esc(name)))
                tv_rows[#tv_rows + 1] = {w - 420 * s, y - 18 * s, w - 40 * s, y + 18 * s, name}
                y = y + 40 * s
            end
        end
    else
        tv_menu = false
    end
    local tracks = audio_tracks()
    rows = {}
    if #tracks > 1 then
        button("audio", "audiomenu", w - 296 * s, top, r)
        if audio_menu then
            local y, size = top + 56 * s, 24 * s
            for n, t in ipairs(tracks) do
                -- A track's language and title come from the stream: never ASS tags.
                local text = (t.selected and "● " or "    ") .. esc(track_name(t, n))
                ass:new_event()
                ass:append(string.format("{\\an6\\pos(%d,%d)\\fs%d\\b1%s\\1c&H%s&}%s", w - 48 * s, y, size, OUTLINE, INK, text))
                rows[#rows + 1] = {w - 420 * s, y - 18 * s, w - 40 * s, y + 18 * s, t.id}
                y = y + 40 * s
            end
        end
    else
        audio_menu = false
    end
    button("fullscreen", "fullscreen", w - 48 * s, top, r)
    if not settings_open and not chan_open then progress(ass, w, h, s) else bar = nil end
    overlay.res_x, overlay.res_y, overlay.data = w, h, ass.text
    overlay:update()
    sync_logos(logos)
end

local set_chan -- below: the two panels open one at a time

-- Esc closes the open panel instead of leaving the channel.
local function set_settings(open)
    settings_open = open
    if open then
        audio_menu = false
        set_chan(false)
        mp.add_forced_key_binding("ESC", "canalpeer-settings-esc", function()
            set_settings(false)
            draw()
        end)
    else
        mp.remove_key_binding("canalpeer-settings-esc")
    end
end

local function show()
    visible = true
    if hide_timer then hide_timer:kill() end
    hide_timer = mp.add_timeout(HIDE_AFTER, function()
        if not paused and not settings_open and not chan_open then
            visible = false
            draw()
        end
    end)
    draw()
end

-- chan_play plays the selected channel and closes the panel.
local function chan_play(id)
    if id and chan and id ~= chan.current then send("play " .. id) end
    set_chan(false)
end

-- chan_enter plays the selected channel, or opens or closes the selected group.
local function chan_enter()
    local v = chan_view[chan_sel]
    if v and v.item then chan_play(v.item.id) elseif v then chan_toggle(chan_sel) end
end

local function over_panel()
    local pos = mouse_pos()
    return pos and chan_x2 and pos.x <= chan_x2
end

-- While the panel is open the keys move in it: arrows, pages, Enter plays,
-- Esc closes, and the wheel over it scrolls (elsewhere it is still the volume).
local CHAN_KEYS = {
    {"ESC", function() set_chan(false) end},
    {"UP", function() chan_move(-1) end},
    {"DOWN", function() chan_move(1) end},
    {"PGUP", function() chan_move(-chan_page) end},
    {"PGDWN", function() chan_move(chan_page) end},
    {"HOME", function() chan_move(-#chan_view) end},
    {"END", function() chan_move(#chan_view) end},
    {"ENTER", function() chan_enter() end},
    {"KP_ENTER", function() chan_enter() end},
    {"RIGHT", function() if chan_view[chan_sel] and chan_view[chan_sel].group then chan_toggle(chan_sel, true) end end},
    {"LEFT", function()
        local g = chan_group_of(chan_sel)
        if g then chan_toggle(g, false) end
    end},
    {"WHEEL_UP", function()
        if over_panel() then chan_top, chan_follow = math.max(1, chan_top - 3), false
        else mp.commandv("add", "volume", "5") end
    end},
    {"WHEEL_DOWN", function()
        if over_panel() then chan_top, chan_follow = chan_top + 3, false
        else mp.commandv("add", "volume", "-5") end
    end},
}

set_chan = function(open)
    if open == chan_open then return end
    chan_open = open
    send(open and "channels-open" or "channels-close") -- the app looks for signal only while it shows
    for n, k in ipairs(CHAN_KEYS) do
        local name = "canalpeer-chan-" .. n
        if open then
            mp.add_forced_key_binding(k[1], name, function() k[2](); show() end, {repeatable = true})
        else
            mp.remove_key_binding(name)
        end
    end
    if open then
        if settings_open then set_settings(false) end
        audio_menu = false
        -- The group of the channel playing opens, to show where it is.
        local it = chan_current()
        if it and (it.group or "") ~= "" then chan_opened[group_key(it.group)] = true end
        chan_build()
        chan_sel = chan_find(chan and chan.current) or chan_first()
        chan_follow = true
        send("channels-state") -- what is on now
    end
end

local function hit(x, y)
    for _, b in ipairs(buttons) do
        if x >= b[1] and x <= b[3] and y >= b[2] and y <= b[4] then return b[5] end
    end
end

-- A click on a button acts; elsewhere it shows the controls, and a double click
-- toggles full screen (kept here, so two quick clicks on +5 are not a double click).
mp.add_forced_key_binding("MBTN_LEFT", "canalpeer-click", function()
    local pos = mouse_pos()
    local action = visible and pos and hit(pos.x, pos.y)
    local now = mp.get_time()
    local row, vrow, crow, trow = nil, nil, nil, nil
    for _, rw in ipairs(visible and pos and tv_rows or {}) do
        if pos.x >= rw[1] and pos.x <= rw[3] and pos.y >= rw[2] and pos.y <= rw[4] then trow = rw end
    end
    for _, rw in ipairs(visible and pos and chan_rows or {}) do
        if pos.x >= rw[1] and pos.x <= rw[3] and pos.y >= rw[2] and pos.y <= rw[4] then crow = rw end
    end
    for _, rw in ipairs(visible and pos and rows or {}) do
        if pos.x >= rw[1] and pos.x <= rw[3] and pos.y >= rw[2] and pos.y <= rw[4] then row = rw end
    end
    for _, rw in ipairs(visible and pos and vpn_rows or {}) do
        if pos.x >= rw[1] and pos.x <= rw[3] and pos.y >= rw[2] and pos.y <= rw[4] then vrow = rw end
    end
    if crow and not action then
        if crow[5] then chan_play(crow[5]) else chan_toggle(crow[6]) end
        last_click = 0
    elseif trow and not action then
        send("tv " .. trow[5])
        tv_menu = false
        last_click = 0
    elseif vrow then
        -- Always sent: the app ignores its own mode, and what is drawn may be
        -- stale. A new one it saves and starts the channel again.
        if vrow[5] ~= vpn_mode then vpn_inuse = false end
        vpn_mode = vrow[5]
        send("vpn " .. vrow[5])
        last_click = 0
    elseif action == "settings" then
        set_settings(not settings_open)
        last_click = 0
    elseif action == "channels" then
        set_chan(not chan_open)
        last_click = 0
    elseif visible and pos and panel_x and pos.x >= panel_x and not action then
        last_click = 0 -- the panel's empty space: no double click to full screen
    elseif row then
        mp.set_property_number("aid", row[5]) -- kept across reloads; the app resets it per link
        audio_menu = false
        last_click = 0
    elseif visible and pos and vbar and pos.x >= vbar[1] and pos.x <= vbar[3] and pos.y >= vbar[2] and pos.y <= vbar[4] then
        mp.set_property_number("volume", math.floor((pos.x - vbar[1]) / (vbar[3] - vbar[1]) * 100 + 0.5))
        mp.set_property_bool("mute", false)
        last_click = 0
    elseif action == "mute" then -- the player's own, not the app's: nothing to decide
        mp.commandv("cycle", "mute")
        last_click = 0
    elseif action == "audiomenu" then
        audio_menu = not audio_menu
        if audio_menu then set_settings(false); tv_menu = false end
        last_click = 0
    elseif action == "tv" and tv_menu then -- the list open: the button closes it
        tv_menu = false
        last_click = 0
    elseif visible and pos and bar and pos.x >= bar[1] and pos.x <= bar[3] and pos.y >= bar[2] and pos.y <= bar[4] then
        -- A movie: jump to the clicked moment (live streams draw no bar).
        mp.commandv("seek", tostring((pos.x - bar[1]) / (bar[3] - bar[1]) * bar[5]), "absolute+exact")
        last_click = 0
    elseif visible and pos and chan_x2 and pos.x <= chan_x2 and not action then
        last_click = 0 -- the channel panel's empty space
    elseif action then
        send(action)
        last_click = 0
    elseif chan_open then -- a click on the picture closes the panel
        set_chan(false)
        last_click = 0
    elseif now - last_click < 0.35 then
        send("fullscreen")
        last_click = 0
    else
        last_click = now
    end
    show()
end)

mp.register_script_message("canalpeer-mini", function(on)
    mini = on == "yes"
    if mini then -- no room for the panels in a small window
        set_settings(false)
        set_chan(false)
        audio_menu, tv_menu = false, false
    end
    draw()
end)

mp.register_script_message("canalpeer-tvs", function(json)
    local d = utils.parse_json(json or "")
    if type(d) ~= "table" then return end
    tvs = type(d.tvs) == "table" and d.tvs or {}
    tv_on = type(d.on) == "string" and d.on or ""
    if #tvs < 2 then tv_menu = false end
    draw()
end)
mp.register_script_message("canalpeer-tv-choose", function()
    tv_menu = #tvs > 1 and not mini -- the mini player draws no list: P first
    if tv_menu then
        audio_menu = false
        set_settings(false)
        set_chan(false)
    end
    show()
end)

mp.register_script_message("canalpeer-vpn", function(mode, inuse)
    vpn_mode, vpn_inuse = mode, inuse == "true"
    draw()
end)
-- Ask for the mode: what the app told before this handler existed is lost.
-- At load the app may not be connected yet (IPC), so again with each file.
send("vpn-state")
mp.register_event("file-loaded", function() send("vpn-state") end)

mp.register_script_message("canalpeer-channels", function(json)
    local d = utils.parse_json(json or "")
    if type(d) ~= "table" then return end
    local v = chan_view[chan_sel]
    local keep = chan_open and v and v.item and v.item.id
    local keep_group = chan_open and v and v.key
    chan = d
    chan.items = type(chan.items) == "table" and chan.items or {}
    chan_build()
    chan_sel = chan_find(keep)
    for j, w in ipairs(keep_group and chan_view or {}) do
        if w.key == keep_group then chan_sel = j break end
    end
    chan_sel = chan_sel or chan_find(chan.current) or chan_first()
    draw()
end)
send("channels-state")
-- Again with each file until the panel arrives; not after: a live stream
-- reloads on every seek and reconnect, and the app sends changes itself.
mp.register_event("file-loaded", function() if not chan then send("channels-state") end end)
-- c, from input.conf: the app ignores messages that are not its own.
mp.register_script_message("canalpeer-panel", function()
    if mini then return end -- no room for it: P first
    set_chan(not chan_open)
    show()
end)

local function moved(pos)
    if pos and pos.hover then
        for _, rw in ipairs(chan_open and chan_rows or {}) do -- the pointer selects
            if pos.x >= rw[1] and pos.x <= rw[3] and pos.y >= rw[2] and pos.y <= rw[4] then
                chan_sel, chan_follow = rw[6], false
            end
        end
        show()
    end
end
if HAS_MOUSE_POS then
    mp.observe_property("mouse-pos", "native", function(_, pos) moved(pos) end)
elseif mp.get_mouse_pos then
    -- Nothing to observe before mpv 0.37: the pointer is looked at instead.
    local last = mouse_pos() or {}
    mp.add_periodic_timer(0.1, function()
        local pos = mouse_pos()
        if pos and (pos.x ~= last.x or pos.y ~= last.y) then
            last = pos
            moved(pos)
        end
    end)
end
mp.observe_property("pause", "bool", function(_, v)
    paused = v
    if v then show() elseif visible then show() end
end)
-- The wheel and m change it too (input.conf): show where it ended up. Not at
-- start, when mpv reports the initial values.
for _, name in ipairs({"volume", "mute"}) do
    local first = true
    mp.observe_property(name, "native", function()
        if first then first = false return end
        show()
    end)
end
mp.observe_property("osd-dimensions", "native", function() draw() end)
mp.observe_property("duration", "number", function() draw() end)
mp.observe_property("seekable", "bool", function() draw() end)
mp.observe_property("track-list", "native", function() draw() end)
-- The bar's clock moves once a second while it shows.
local last_second = -1
mp.observe_property("time-pos", "number", function(_, t)
    if visible and t and math.floor(t) ~= last_second then
        last_second = math.floor(t)
        draw()
    end
end)
