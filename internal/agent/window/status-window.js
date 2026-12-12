// zeitly status window (status-window spec): remaining time, today's apps and
// asking for more time, in GTK 4 + libadwaita. Started by
// "zeitly-agent status-dialog [--request]" in the account's session, which
// passes the texts of the account's language in ZEITLY_TEXTS (JSON) and
// falls back to zenity if this script exits with code 3 (no GTK 4 or
// libadwaita). It talks to the agent over its socket like the indicator;
// the agent and the server decide everything, this only shows their answer.
//
// Environment for development: ZEITLY_SOCKET (socket path),
// ZEITLY_WINDOW_DEMO (a status answer as JSON instead of the socket),
// ZEITLY_WINDOW_SHOT (save the first view as PNG to this path and quit).

import GLib from 'gi://GLib';
import Gio from 'gi://Gio';
import System from 'system';

const EXIT_MISSING = 3;

let Gtk, Gdk, Adw, Graphene;
try {
    Gtk = (await import('gi://Gtk?version=4.0')).default;
    Gdk = (await import('gi://Gdk?version=4.0')).default;
    Adw = (await import('gi://Adw?version=1')).default;
    Graphene = (await import('gi://Graphene')).default;
} catch (e) {
    printerr(`zeitly: status window not available: ${e.message}`);
    System.exit(EXIT_MISSING);
}

let DesktopAppInfo = null;
try {
    DesktopAppInfo = (await import('gi://GioUnix')).default.DesktopAppInfo;
} catch (e) {
    DesktopAppInfo = Gio.DesktopAppInfo ?? null;
}

Gio._promisify(Gio.SocketClient.prototype, 'connect_async');
Gio._promisify(Gio.OutputStream.prototype, 'write_all_async');
Gio._promisify(Gio.DataInputStream.prototype, 'read_line_async');

const SOCKET = GLib.getenv('ZEITLY_SOCKET') ?? '/run/zeitly/agent.sock';
const DEMO = GLib.getenv('ZEITLY_WINDOW_DEMO');
const SHOT = GLib.getenv('ZEITLY_WINDOW_SHOT');
const REFRESH_SECONDS = 5;
const DECISION_SHOWN_SECONDS = 10 * 60;
const REASON_MAX = 200;

// --- Texts -------------------------------------------------------------------

let TEXTS = {};
try {
    TEXTS = JSON.parse(GLib.getenv('ZEITLY_TEXTS') ?? '{}');
} catch (e) {
    printerr(`zeitly: bad ZEITLY_TEXTS: ${e.message}`);
}

// format fills %s, %d and %% like Go's fmt for the verbs the catalog uses.
function format(s, args) {
    let i = 0;
    return s.replace(/%([sd%])/g, (m, verb) => (verb === '%' ? '%' : String(args[i++])));
}

function T(key, ...args) {
    return format(TEXTS[key] ?? key, args);
}

function N(key, n, ...args) {
    return T(`${key}.${n === 1 ? 'one' : 'other'}`, n, ...args);
}

// label formats minutes briefly like the indicator: "25 min", "1:05 h".
function label(min) {
    if (min < 60)
        return `${min} min`;
    return `${Math.floor(min / 60)}:${String(min % 60).padStart(2, '0')} h`;
}

// duration spells minutes out like the agent: "25 Minuten", "2 Stunden".
function duration(min) {
    if (min < 60)
        return N('agent.minutes', min);
    if (min % 60 === 0)
        return N('agent.hours', min / 60);
    return T('agent.hours_minutes', Math.floor(min / 60), min % 60);
}

function clock(unix) {
    return GLib.DateTime.new_from_unix_local(unix).format('%H:%M');
}

// when mirrors i18n.Lang.When: "ab 14:00" / "ab morgen 07:00" /
// "ab Montag 07:00" for the next window start.
function when(unix) {
    const t = GLib.DateTime.new_from_unix_local(unix);
    const n = GLib.DateTime.new_now_local();
    const today = GLib.DateTime.new_local(n.get_year(), n.get_month(), n.get_day_of_month(), 0, 0, 0);
    const days = Math.floor(t.difference(today) / GLib.TIME_SPAN_DAY);
    if (days < 1)
        return T('agent.when.today', clock(unix));
    if (days < 2)
        return T('agent.when.tomorrow', clock(unix));
    return T('agent.when.weekday', T(`agent.weekday.${t.get_day_of_week() % 7}`), clock(unix));
}

// errorText mirrors statusdialog.RequestErrorText for the codes of the
// agent and the server.
function errorText(code) {
    const [kind, n] = code.split(':');
    if (kind === 'limit')
        return n === '1' ? T('agent.reqerr.limit_one') : T('agent.reqerr.limit', n);
    if (kind === 'pause')
        return n === '1' ? T('agent.reqerr.pause_one') : T('agent.reqerr.pause', n);
    const known = {
        'disabled': 'agent.reqerr.disabled',
        'offline': 'agent.reqerr.offline',
        'locked': 'agent.reqerr.locked',
        'already open': 'agent.reqerr.already_open',
        'not managed': 'agent.reqerr.not_managed',
    };
    return known[code] ? T(known[code]) : T('agent.reqerr.other', code);
}

// --- Agent socket ------------------------------------------------------------

async function call(req) {
    if (DEMO !== null)
        return req.op === 'status' ? JSON.parse(DEMO) : {};
    const client = new Gio.SocketClient({timeout: 30});
    const conn = await client.connect_async(Gio.UnixSocketAddress.new(SOCKET), null);
    try {
        const line = new TextEncoder().encode(`${JSON.stringify(req)}\n`);
        await conn.get_output_stream().write_all_async(line, GLib.PRIORITY_DEFAULT, null);
        const input = new Gio.DataInputStream({base_stream: conn.get_input_stream()});
        const [answer] = await input.read_line_async(GLib.PRIORITY_DEFAULT, null);
        if (answer === null)
            throw new Error('no answer');
        return JSON.parse(new TextDecoder().decode(answer));
    } finally {
        conn.close(null);
    }
}

// --- App icons ---------------------------------------------------------------

function appIcon(key) {
    const i = key.indexOf(':');
    const kind = key.slice(0, i);
    const id = key.slice(i + 1);
    if ((kind === 'desktop' || kind === 'flatpak') && DesktopAppInfo) {
        try {
            const info = DesktopAppInfo.new(`${id}.desktop`);
            const icon = info?.get_icon();
            if (icon)
                return Gtk.Image.new_from_gicon(icon);
        } catch (e) {
            // fall through to a generic icon
        }
    }
    if (kind === 'steam') {
        const theme = Gtk.IconTheme.get_for_display(Gdk.Display.get_default());
        if (theme?.has_icon(`steam_icon_${id}`))
            return Gtk.Image.new_from_icon_name(`steam_icon_${id}`);
    }
    if (kind === 'steam' || kind === 'rule')
        return Gtk.Image.new_from_icon_name('applications-games-symbolic');
    return Gtk.Image.new_from_icon_name('application-x-executable-symbolic');
}

// --- Window ------------------------------------------------------------------

class StatusWindow {
    constructor(app) {
        this.app = app;
        this.dismissedDecision = 0;
        this.sending = false;
        this.lastError = '';
        this.appRows = [];
        this.msgRows = [];
        this.msgKey = '';

        this.win = new Adw.ApplicationWindow({application: app, default_width: 440, default_height: 720,
            title: T('agent.indicator.title')});
        const view = new Adw.ToolbarView();
        const header = new Adw.HeaderBar();
        header.set_title_widget(new Adw.WindowTitle({title: T('agent.indicator.title'), subtitle: GLib.get_user_name()}));
        view.add_top_bar(header);

        this.banner = new Adw.Banner({button_label: T('agent.window.ok')});
        this.banner.connect('button-clicked', () => {
            this.dismissedDecision = this.status?.decision_at ?? 0;
            this.banner.revealed = false;
        });
        view.add_top_bar(this.banner);

        const col = new Gtk.Box({orientation: Gtk.Orientation.VERTICAL, spacing: 24,
            margin_top: 18, margin_bottom: 24, margin_start: 18, margin_end: 18});

        // Unread messages from the parents, until "Read" is clicked.
        this.msgGroup = new Adw.PreferencesGroup({title: T('agent.window.messages.title'), visible: false});
        col.append(this.msgGroup);

        // Notice for locks and other states without a countdown.
        this.notice = new Gtk.Box({orientation: Gtk.Orientation.VERTICAL, spacing: 12, margin_top: 12});
        this.noticeIcon = new Gtk.Image({pixel_size: 96});
        this.noticeIcon.add_css_class('dim-label');
        this.noticeTitle = new Gtk.Label({wrap: true, justify: Gtk.Justification.CENTER});
        this.noticeTitle.add_css_class('title-2');
        this.noticeText = new Gtk.Label({wrap: true, justify: Gtk.Justification.CENTER});
        for (const w of [this.noticeIcon, this.noticeTitle, this.noticeText])
            this.notice.append(w);
        col.append(this.notice);

        // Remaining time.
        this.hero = new Gtk.Box({orientation: Gtk.Orientation.VERTICAL, spacing: 6});
        this.big = new Gtk.Label();
        this.big.add_css_class('title-1');
        this.big.add_css_class('numeric');
        this.sub = new Gtk.Label({wrap: true, justify: Gtk.Justification.CENTER});
        this.sub.add_css_class('dim-label');
        this.bar = new Gtk.LevelBar({min_value: 0, max_value: 1, margin_top: 12});
        this.usedLabel = new Gtk.Label({xalign: 0});
        this.usedLabel.add_css_class('caption');
        this.usedLabel.add_css_class('dim-label');
        for (const w of [this.big, this.sub, this.bar, this.usedLabel])
            this.hero.append(w);
        col.append(this.hero);

        // Request.
        this.requestGroup = new Adw.PreferencesGroup({title: T('agent.window.request.title')});
        this.choiceRow = new Adw.ActionRow({title: T('agent.window.request.amount')});
        this.choiceBox = new Gtk.Box({valign: Gtk.Align.CENTER});
        this.choiceBox.add_css_class('linked');
        this.choiceRow.add_suffix(this.choiceBox);
        this.choices = [];
        this.requestGroup.add(this.choiceRow);
        this.reasonRow = new Adw.EntryRow({title: T('agent.window.request.reason'), max_length: REASON_MAX});
        this.requestGroup.add(this.reasonRow);
        this.pendingRow = new Adw.ActionRow();
        const spinner = new Adw.Spinner();
        spinner.set_size_request(24, 24);
        this.pendingRow.add_prefix(spinner);
        this.requestGroup.add(this.pendingRow);
        this.infoRow = new Adw.ActionRow({title_lines: 0, subtitle_lines: 0});
        this.infoRow.add_prefix(Gtk.Image.new_from_icon_name('dialog-information-symbolic'));
        this.requestGroup.add(this.infoRow);
        this.sendButton = new Gtk.Button({label: T('agent.window.request.send'), halign: Gtk.Align.END, margin_top: 12});
        this.sendButton.add_css_class('suggested-action');
        this.sendButton.add_css_class('pill');
        this.sendButton.connect('clicked', () => this.send().catch(logError));
        this.requestGroup.add(this.sendButton);
        col.append(this.requestGroup);

        // Today's apps.
        this.appsGroup = new Adw.PreferencesGroup({title: T('agent.window.apps.title')});
        this.noApps = new Adw.ActionRow({title: T('agent.window.apps.none')});
        this.appsGroup.add(this.noApps);
        col.append(this.appsGroup);

        const clamp = new Adw.Clamp({maximum_size: 400, child: col});
        view.set_content(new Gtk.ScrolledWindow({child: clamp, propagate_natural_height: true,
            hscrollbar_policy: Gtk.PolicyType.NEVER}));
        this.win.set_content(view);

        this.timer = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, REFRESH_SECONDS, () => {
            this.refresh().catch(logError);
            return GLib.SOURCE_CONTINUE;
        });
        this.win.connect('close-request', () => {
            GLib.source_remove(this.timer);
            return false;
        });
    }

    present(focusRequest) {
        this.win.present();
        this.refresh().then(() => {
            if (focusRequest && this.sendButton.sensitive)
                this.choices.find(b => b.active)?.grab_focus();
            if (SHOT)
                GLib.timeout_add(GLib.PRIORITY_DEFAULT, 800, () => this.shot(SHOT));
        }).catch(logError);
    }

    async refresh() {
        let r = null;
        try {
            r = await call({op: 'status'});
        } catch (e) {
            r = {error: e.message};
        }
        this.status = r;
        this.render(r);
    }

    setChoices(choices) {
        const want = (choices?.length ? choices : [15, 30, 60]).join(',');
        if (this.choiceKey === want)
            return;
        this.choiceKey = want;
        const active = this.choices.find(b => b.active)?.minutes;
        for (const b of this.choices)
            this.choiceBox.remove(b);
        this.choices = [];
        const list = want.split(',').map(Number);
        const pick = list.includes(active) ? active : list[Math.min(1, list.length - 1)];
        for (const m of list) {
            const b = new Gtk.ToggleButton({label: `${m} min`, active: m === pick});
            b.minutes = m;
            if (this.choices.length)
                b.set_group(this.choices[0]);
            this.choiceBox.append(b);
            this.choices.push(b);
        }
    }

    setApps(apps) {
        for (const row of this.appRows)
            this.appsGroup.remove(row);
        this.appRows = [];
        this.noApps.visible = !apps?.length;
        for (const a of apps ?? []) {
            const row = new Adw.ActionRow({title: a.name});
            row.add_prefix(appIcon(a.key));
            const mins = new Gtk.Label({label: label(a.minutes)});
            mins.add_css_class('dim-label');
            mins.add_css_class('numeric');
            row.add_suffix(mins);
            this.appsGroup.add(row);
            this.appRows.push(row);
        }
    }

    setMessages(msgs) {
        const key = (msgs ?? []).map(m => m.id).join(',');
        this.msgGroup.visible = key !== '';
        if (key === this.msgKey)
            return;
        this.msgKey = key;
        for (const row of this.msgRows)
            this.msgGroup.remove(row);
        this.msgRows = [];
        for (const m of msgs ?? []) {
            const row = new Adw.ActionRow({title: GLib.markup_escape_text(m.text, -1), title_lines: 0,
                subtitle: GLib.markup_escape_text(T('agent.window.messages.from',
                    m.sent_by || T('agent.message.title_parents'), clock(m.sent_at)), -1)});
            row.add_prefix(Gtk.Image.new_from_icon_name('mail-unread-symbolic'));
            const read = new Gtk.Button({label: T('agent.message.read'), valign: Gtk.Align.CENTER});
            read.add_css_class('suggested-action');
            read.connect('clicked', () => this.ack(m.id, read).catch(logError));
            row.add_suffix(read);
            this.msgGroup.add(row);
            this.msgRows.push(row);
        }
    }

    async ack(id, button) {
        button.sensitive = false;
        try {
            await call({op: 'ack', id});
        } catch (e) {
            button.sensitive = true;
        }
        await this.refresh();
    }

    showNotice(icon, title, description) {
        this.notice.visible = true;
        this.noticeIcon.icon_name = icon;
        this.noticeTitle.label = title;
        this.noticeText.label = description ?? '';
        this.noticeText.visible = !!description;
    }

    render(r) {
        const now = GLib.get_real_time() / 1e6;
        this.notice.visible = false;
        this.hero.visible = false;
        this.requestGroup.visible = false;
        this.appsGroup.visible = false;
        this.banner.revealed = false;

        if (r.error) {
            this.setMessages([]);
            this.showNotice('network-offline-symbolic', T('agent.status.unreachable'));
            return;
        }
        if (!r.managed) {
            this.setMessages([]);
            this.showNotice('preferences-system-time-symbolic', T('agent.status.not_managed'));
            return;
        }
        this.setMessages(r.messages);

        if (r.decision && r.decision_at > now - DECISION_SHOWN_SECONDS && r.decision_at !== this.dismissedDecision) {
            this.banner.title = r.decision === 'approved'
                ? N('agent.request.approved', r.decision_minutes) : T('agent.request.denied');
            this.banner.revealed = true;
        }

        this.appsGroup.visible = true;
        this.setApps(r.apps);

        let canAsk = false;
        switch (r.verdict) {
        case 'locked_manual':
            this.showNotice('system-lock-screen-symbolic', T('agent.status.locked_manual'));
            return;
        case 'locked_network':
            this.showNotice('network-offline-symbolic', T('agent.status.offline'));
            return;
        case 'locked_window': {
            const left = r.grace_until ? Math.max(Math.ceil((r.grace_until - now) / 60), 0) : 0;
            this.showNotice('system-lock-screen-symbolic', T('agent.lock.window.title'),
                r.window_next ? T('agent.window.locked_window.body', when(r.window_next), left)
                    : T('agent.lock.window.none'));
            canAsk = true;
            break;
        }
        case 'locked_budget': {
            const left = r.grace_until ? Math.max(Math.ceil((r.grace_until - now) / 60), 0) : 0;
            this.showNotice('system-lock-screen-symbolic', T('agent.lock.budget.title'),
                T('agent.window.locked.body', clock(r.reset_at), left));
            canAsk = true;
            break;
        }
        default:
            if (r.unlimited) {
                this.showNotice('preferences-system-time-symbolic', T('agent.status.unlimited'));
                return;
            }
            this.hero.visible = true;
            this.big.label = label(r.remaining_min ?? 0);
            this.sub.label = r.window_end
                ? `${T('agent.window.left')} · ${T('agent.window.until', clock(r.window_end))}`
                : r.next_budget_min
                ? `${T('agent.window.left')} · ${T('agent.window.reset', duration(r.next_budget_min), clock(r.reset_at))}`
                : T('agent.window.left');
            this.bar.visible = this.usedLabel.visible = !!r.budget_min;
            if (r.budget_min) {
                this.bar.max_value = r.budget_min;
                this.bar.value = Math.min(r.used_min ?? 0, r.budget_min);
                this.usedLabel.label = T('agent.window.used', r.used_min ?? 0, r.budget_min);
            }
            canAsk = true;
        }
        if (canAsk)
            this.renderRequest(r);
    }

    renderRequest(r) {
        this.requestGroup.visible = true;
        this.setChoices(r.choices);
        const open = !!r.request_open;
        const reason = this.lastError || (r.offline ? T('agent.window.offline')
            : r.request_blocked ? errorText(r.blocked_reason || 'disabled') : '');
        const usable = !open && !r.offline && !r.request_blocked && !this.sending;

        this.pendingRow.visible = open;
        if (open) {
            this.pendingRow.title = T('agent.window.pending.title', r.request_minutes || 0);
            this.pendingRow.subtitle = r.request_sent_at ? T('agent.window.pending.body', clock(r.request_sent_at)) : '';
            this.lastError = '';
        }
        this.choiceRow.visible = !open && !r.offline;
        this.reasonRow.visible = usable || !!this.lastError;
        this.sendButton.visible = !open && !r.offline;
        this.infoRow.visible = !open && reason !== '';
        this.infoRow.title = reason;
        for (const b of this.choices)
            b.sensitive = usable;
        this.reasonRow.sensitive = usable;
        this.sendButton.sensitive = usable;
    }

    async send() {
        const minutes = this.choices.find(b => b.active)?.minutes;
        if (!minutes)
            return;
        this.sending = true;
        this.lastError = '';
        this.renderRequest(this.status);
        try {
            const resp = await call({op: 'request', minutes, reason: this.reasonRow.text.trim()});
            if (resp.error)
                this.lastError = errorText(resp.error);
            else
                this.reasonRow.text = '';
        } catch (e) {
            this.lastError = T('agent.status.unreachable');
        }
        this.sending = false;
        await this.refresh();
    }

    shot(path) {
        const w = this.win.get_width(), h = this.win.get_height();
        const paintable = new Gtk.WidgetPaintable({widget: this.win});
        const snap = new Gtk.Snapshot();
        paintable.snapshot(snap, w, h);
        const node = snap.to_node();
        const rect = new Graphene.Rect();
        rect.init(0, 0, w, h);
        this.win.get_native().get_renderer().render_texture(node, rect).save_to_png(path);
        this.app.quit();
        return GLib.SOURCE_REMOVE;
    }
}

// --- Application -------------------------------------------------------------

const app = new Adw.Application({application_id: 'dev.zeitly.Status',
    flags: Gio.ApplicationFlags.HANDLES_COMMAND_LINE});
let window = null;
app.connect('command-line', (_app, cmdline) => {
    const request = cmdline.get_arguments().includes('--request');
    if (!window)
        window = new StatusWindow(app);
    window.present(request);
    return 0;
});
System.exit(await app.runAsync([System.programInvocationName, ...ARGV]));
