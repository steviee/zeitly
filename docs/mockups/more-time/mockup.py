#!/usr/bin/env python3
"""Mockup of the zeitly status window (GTK 4 + libadwaita).

Not product code: it only draws the planned window in a few states and saves
each one as a PNG, so the design can be discussed before it is built.

    python3 mockup.py OUTDIR          # render all states to OUTDIR/*.png
    python3 mockup.py --show STATE    # open one state interactively
"""
import sys

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
from gi.repository import Adw, Gdk, GLib, Graphene, Gtk  # noqa: E402

WIDTH = 400

APPS = [("Minecraft", "applications-games-symbolic", 55),
        ("Firefox", "web-browser-symbolic", 25),
        ("0 A.D.", "applications-games-symbolic", 15)]


def fmt(minutes):
    if minutes < 60:
        return f"{minutes} min"
    return f"{minutes // 60}:{minutes % 60:02d} h"


def hero(remaining, used, budget, note):
    box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=6)
    big = Gtk.Label(label=fmt(remaining))
    big.add_css_class("title-1")
    big.add_css_class("numeric")
    box.append(big)
    sub = Gtk.Label(label=note)
    sub.add_css_class("dim-label")
    box.append(sub)
    bar = Gtk.LevelBar(min_value=0, max_value=budget, value=used)
    bar.set_margin_top(12)
    box.append(bar)
    cap = Gtk.Label(label=f"{used} von {budget} Minuten genutzt", xalign=0)
    cap.add_css_class("caption")
    cap.add_css_class("dim-label")
    box.append(cap)
    return box


def apps_group():
    g = Adw.PreferencesGroup(title="Heute genutzt")
    for name, icon, mins in APPS:
        row = Adw.ActionRow(title=name)
        row.add_prefix(Gtk.Image(icon_name=icon))
        lab = Gtk.Label(label=fmt(mins))
        lab.add_css_class("dim-label")
        lab.add_css_class("numeric")
        row.add_suffix(lab)
        g.add(row)
    return g


def choice_row(selected=30, sensitive=True):
    row = Adw.ActionRow(title="Wie viel?")
    box = Gtk.Box(spacing=0, valign=Gtk.Align.CENTER)
    box.add_css_class("linked")
    first = None
    for m in (15, 30, 60):
        b = Gtk.ToggleButton(label=f"{m} min", active=(m == selected))
        if first:
            b.set_group(first)
        else:
            first = b
        b.set_sensitive(sensitive)
        box.append(b)
    row.add_suffix(box)
    return row


def request_group(state):
    g = Adw.PreferencesGroup(title="Mehr Zeit anfragen")
    if state in ("ask", "approved"):
        g.add(choice_row())
        reason = Adw.EntryRow(title="Grund (optional)")
        if state == "ask":
            reason.set_text("Wir spielen gerade zu dritt eine Runde")
        g.add(reason)
        btn = Gtk.Button(label="Anfrage senden", halign=Gtk.Align.END)
        btn.add_css_class("suggested-action")
        btn.add_css_class("pill")
        btn.set_margin_top(12)
        g.add(btn)
    elif state == "pending":
        row = Adw.ActionRow(title="Anfrage über 30 Minuten ist unterwegs",
                            subtitle="Du bekommst gleich Bescheid. Gesendet um 19:42.")
        sp = Adw.Spinner()
        sp.set_size_request(24, 24)
        row.add_prefix(sp)
        g.add(row)
        btn = Gtk.Button(label="Anfrage zurückziehen", halign=Gtk.Align.END)
        btn.add_css_class("flat")
        btn.set_margin_top(6)
        g.add(btn)
    elif state == "blocked":
        g.add(choice_row(sensitive=False))
        row = Adw.ActionRow(title="Bitte warte noch 8 Minuten, bevor du wieder fragst.",
                            subtitle="Deine letzte Anfrage wurde um 19:30 abgelehnt.")
        row.add_prefix(Gtk.Image(icon_name="dialog-information-symbolic"))
        g.add(row)
        btn = Gtk.Button(label="Anfrage senden", halign=Gtk.Align.END, sensitive=False)
        btn.add_css_class("suggested-action")
        btn.add_css_class("pill")
        btn.set_margin_top(12)
        g.add(btn)
    return g


def page(state):
    tv = Adw.ToolbarView()
    hb = Adw.HeaderBar()
    hb.set_title_widget(Adw.WindowTitle(title="Bildschirmzeit", subtitle="elijah"))
    tv.add_top_bar(hb)

    if state == "locked":
        sp = Adw.StatusPage(icon_name="system-lock-screen-symbolic",
                            title="Bildschirmzeit für heute aufgebraucht",
                            description="Wieder ab 04:00. Du kannst noch mehr Zeit anfragen, "
                                        "die Sitzung endet sonst in 2 Minuten.")
        inner = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=18)
        inner.append(request_group("ask"))
        clamp = Adw.Clamp(maximum_size=WIDTH, child=inner)
        sp.set_child(clamp)
        tv.set_content(sp)
        return tv

    remaining, used, budget = {"approved": (55, 95, 150)}.get(state, (25, 95, 120))
    note = "heute noch übrig · ab 04:00 wieder 2 h"
    col = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=24,
                  margin_top=18, margin_bottom=24, margin_start=18, margin_end=18)
    col.append(hero(remaining, used, budget, note))
    col.append(request_group(state))
    col.append(apps_group())
    clamp = Adw.Clamp(maximum_size=WIDTH, child=col)
    scroller = Gtk.ScrolledWindow(child=clamp, propagate_natural_height=True,
                                  hscrollbar_policy=Gtk.PolicyType.NEVER)
    if state == "approved":
        overlay = Adw.ToastOverlay(child=scroller)
        banner = Adw.Banner(title="+30 Minuten genehmigt", revealed=True)
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL)
        box.append(banner)
        box.append(overlay)
        tv.set_content(box)
    else:
        tv.set_content(scroller)
    return tv


def menu_mock():
    """Approximation of the top bar menu (GNOME draws the real one)."""
    outer = Gtk.Box(orientation=Gtk.Orientation.VERTICAL)
    bar = Gtk.CenterBox()
    bar.add_css_class("zbar")
    clock = Gtk.Label(label="So 6. Dez  19:58")
    clock.add_css_class("zbar-text")
    bar.set_center_widget(clock)
    right = Gtk.Box(spacing=8, margin_end=10)
    tray = Gtk.Box(spacing=4)
    tray.add_css_class("zbar-pill")
    tray.append(Gtk.Image(icon_name="alarm-symbolic"))
    tl = Gtk.Label(label="25 min")
    tl.add_css_class("zbar-text")
    tray.append(tl)
    right.append(tray)
    for ic in ("network-wireless-symbolic", "audio-volume-high-symbolic", "battery-good-symbolic"):
        im = Gtk.Image(icon_name=ic)
        im.add_css_class("zbar-text")
        right.append(im)
    bar.set_end_widget(right)
    outer.append(bar)

    menu = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=2,
                   halign=Gtk.Align.END, margin_end=60, margin_top=4, margin_bottom=16)
    menu.add_css_class("zmenu")
    def item(text, cls=None, sensitive=True):
        l = Gtk.Label(label=text, xalign=0, sensitive=sensitive)
        l.add_css_class("zmenu-item")
        if cls:
            l.add_css_class(cls)
        menu.append(l)
    item("Heute noch 25 Minuten Bildschirmzeit", "zmenu-head")
    item("ab 04:00 wieder 2 h", "zmenu-sub")
    menu.append(Gtk.Separator(margin_top=4, margin_bottom=4))
    item("Mehr Zeit anfragen …")
    item("Bildschirmzeit öffnen")
    outer.append(menu)
    return outer


CSS = """
.zbar { background: #000; min-height: 32px; }
.zbar-text { color: #fff; font-weight: bold; }
.zbar-pill { background: rgba(255,255,255,0.17); border-radius: 99px; padding: 2px 10px; color: #fff; }
.zbar-pill image { color: #fff; }
.zmenu { background: #2e2e33; border-radius: 14px; padding: 8px; min-width: 300px;
         box-shadow: 0 2px 8px rgba(0,0,0,.4); }
.zmenu separator { background: rgba(255,255,255,.12); }
.zmenu-item { color: #fff; padding: 8px 12px; border-radius: 8px; }
.zmenu-head { font-weight: bold; padding-bottom: 0; }
.zmenu-sub { color: rgba(255,255,255,.6); padding-top: 2px; font-size: smaller; }
.mock-bg { background: #8a8a92; }
"""

STATES = ["ask", "pending", "approved", "blocked", "locked", "menu"]


def save(win, path):
    w, h = win.get_width(), win.get_height()
    paintable = Gtk.WidgetPaintable(widget=win)
    snap = Gtk.Snapshot()
    paintable.snapshot(snap, w, h)
    node = snap.to_node()
    renderer = win.get_native().get_renderer()
    rect = Graphene.Rect().init(0, 0, w, h)
    tex = renderer.render_texture(node, rect)
    tex.save_to_png(path)


def main():
    show = len(sys.argv) > 2 and sys.argv[1] == "--show"
    outdir = None if show else (sys.argv[1] if len(sys.argv) > 1 else ".")
    todo = [sys.argv[2]] if show else list(STATES)
    Adw.init()
    prov = Gtk.CssProvider()
    prov.load_from_string(CSS)
    Gtk.StyleContext.add_provider_for_display(
        Gdk.Display.get_default(), prov, Gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
    loop = GLib.MainLoop()

    def next_state():
        if not todo:
            if not show:
                loop.quit()
            return False
        st = todo.pop(0)
        if st == "menu":
            win = Gtk.Window(decorated=False)
            content = menu_mock()
            content.add_css_class("mock-bg")
            win.set_child(content)
            win.set_default_size(720, -1)
        else:
            win = Adw.Window(title="Bildschirmzeit")
            win.set_content(page(st))
            win.set_default_size(WIDTH + 36, 720 if st != "locked" else 640)
        if show:
            win.connect("close-request", lambda *_: loop.quit())
        win.present()
        if not show:
            def grab():
                save(win, f"{outdir}/{st}.png")
                print(f"{outdir}/{st}.png")
                win.destroy()
                GLib.idle_add(next_state)
                return False
            GLib.timeout_add(900, grab)
        return False

    GLib.idle_add(next_state)
    loop.run()


if __name__ == "__main__":
    main()
