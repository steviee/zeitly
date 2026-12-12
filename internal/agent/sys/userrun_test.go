package sys

import (
	"reflect"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

func TestNotifyCommand(t *testing.T) {
	env := []string{"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus", "XDG_RUNTIME_DIR=/run/user/1000"}
	got := buildNotify("ben", env, enforce.Action{Title: "Noch 5 Minuten Bildschirmzeit", Body: "Danach wird die Sitzung gesperrt.", RequestButton: true, Lang: i18n.DE}, 42)
	want := []string{"runuser", "-u", "ben", "--", "env",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus", "XDG_RUNTIME_DIR=/run/user/1000",
		"notify-send", "-u", "critical", "-a", "Bildschirmzeit (zeitly)", "-p", "-r", "42", "-A", "request=Mehr Zeit anfragen",
		"Noch 5 Minuten Bildschirmzeit", "Danach wird die Sitzung gesperrt."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	got = buildNotify("ben", env, enforce.Action{Title: "5 minutes of screen time left", Body: "B", RequestButton: true, Lang: i18n.EN}, 0)
	want = []string{"runuser", "-u", "ben", "--", "env",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus", "XDG_RUNTIME_DIR=/run/user/1000",
		"notify-send", "-u", "critical", "-a", "Screen time (zeitly)", "-p", "-A", "request=Ask for more time",
		"5 minutes of screen time left", "B"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("english: got  %q\nwant %q", got, want)
	}
	got = buildNotify("ben", env, enforce.Action{Title: "T", Body: "B"}, 0)
	for _, a := range got {
		if a == "-A" || a == "-r" {
			t.Errorf("no -A without RequestButton: %q", got)
		}
	}
}

func TestBaseEnv(t *testing.T) {
	got := baseEnv(1000)
	if got[0] != "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus" || got[1] != "XDG_RUNTIME_DIR=/run/user/1000" {
		t.Errorf("got %q", got)
	}
}

func TestParseShowEnvironment(t *testing.T) {
	out := "HOME=/home/ben\nWAYLAND_DISPLAY=wayland-0\nDISPLAY=:0\nXAUTHORITY=/run/user/1000/.mutter-Xwaylandauth.ABC\nLANG=de_DE.UTF-8\nEVIL=$(rm -rf)\n"
	got := strings.Join(parseShowEnvironment(out), " ")
	want := "WAYLAND_DISPLAY=wayland-0 DISPLAY=:0 XAUTHORITY=/run/user/1000/.mutter-Xwaylandauth.ABC LANG=de_DE.UTF-8"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestParseZenity(t *testing.T) {
	cases := []struct {
		out    string
		exit   int
		min    int
		reason string
		ok     bool
	}{
		{"30|no homework\n", 0, 30, "no homework", true},
		{"15|\n", 0, 15, "", true},
		{"60|a|b\n", 0, 60, "a|b", true},
		{"", 1, 0, "", false},
		{"|x\n", 0, 0, "", false},
		{"45|x\n", 0, 0, "", false}, // only 15/30/60 allowed
	}
	for _, c := range cases {
		m, r, ok := parseZenity(c.out, c.exit)
		if m != c.min || r != c.reason || ok != c.ok {
			t.Errorf("parseZenity(%q,%d) = %d,%q,%v", c.out, c.exit, m, r, ok)
		}
	}
}

func TestZenityCommand(t *testing.T) {
	got := strings.Join(buildRequestDialog("ben", []string{"A=1"}, i18n.DE), " ")
	want := `runuser -u ben -- env A=1 zenity --forms --title=Mehr Zeit anfragen --text=Wie viel Zeit möchtest du zusätzlich? --add-combo=Minuten --combo-values=15|30|60 --add-entry=Grund (optional)`
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	got = strings.Join(buildRequestDialog("ben", []string{"A=1"}, i18n.EN), " ")
	want = `runuser -u ben -- env A=1 zenity --forms --title=Ask for more time --text=How much extra time would you like? --add-combo=Minutes --combo-values=15|30|60 --add-entry=Reason (optional)`
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestDefaultRoute(t *testing.T) {
	withDefault := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"enp5s0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"enp5s0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	if !hasDefaultRoute(withDefault) {
		t.Error("default route not detected")
	}
	without := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"enp5s0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	if hasDefaultRoute(without) {
		t.Error("false default route")
	}
	// Default route that is not UP (flags without 0x1).
	down := "Iface\tDestination\tGateway \tFlags\n" + "enp5s0\t00000000\t0101A8C0\t0002\n"
	if hasDefaultRoute(down) {
		t.Error("route without RTF_UP counted")
	}
}

func TestRequestDialogArgs(t *testing.T) {
	got := RequestDialogArgs(i18n.EN)
	if got[0] != "zenity" || got[1] != "--forms" {
		t.Errorf("got %q", got)
	}
}

func TestStrv(t *testing.T) {
	if got := parseStrv("@as []"); len(got) != 0 {
		t.Errorf("empty: %q", got)
	}
	got := parseStrv("['dash-to-dock@micxgx.gmail.com', 'x@y']")
	if len(got) != 2 || got[0] != "dash-to-dock@micxgx.gmail.com" {
		t.Fatalf("%q", got)
	}
	list, changed := addStrv(got, IndicatorExtension)
	if !changed || formatStrv(list) != "['dash-to-dock@micxgx.gmail.com', 'x@y', 'appindicatorsupport@rgcjonas.gmail.com']" {
		t.Fatalf("%s", formatStrv(list))
	}
	if _, changed := addStrv(list, IndicatorExtension); changed {
		t.Fatal("added twice")
	}
}

// TestNotifyAppNameNeverDesktopName: GNOME drops notifications whose sender
// name matches a .desktop file such as zeitly.desktop, in every language.
func TestNotifyAppNameNeverDesktopName(t *testing.T) {
	for _, l := range i18n.All {
		n := NotifyAppName(l)
		if strings.EqualFold(n, "zeitly") || n == "" || n == "agent.notify.app" {
			t.Errorf("%s: sender name %q", l, n)
		}
	}
}

func TestParseIdletime(t *testing.T) {
	if ms, err := parseIdletime("(uint64 184213,)\n"); err != nil || ms != 184213 {
		t.Fatalf("got %d, %v", ms, err)
	}
	if _, err := parseIdletime("Error: GDBus.Error:org.freedesktop.DBus.Error.ServiceUnknown"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestMessageCommand(t *testing.T) {
	m := protocol.Message{ID: 8, UID: 1000, Text: "-Zähne putzen", AckRequired: true, SentBy: "Stephan"}
	got := strings.Join(buildMessage("ben", nil, i18n.DE, m, true, 0), " ")
	want := "runuser -u ben -- env notify-send -u critical -a Bildschirmzeit (zeitly) -i mail-unread-symbolic -p " +
		"--hint=string:sound-name:message-new-instant -A read=Gelesen -- Nachricht von Stephan -Zähne putzen"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	m = protocol.Message{ID: 9, Text: "Essen"}
	got = strings.Join(buildMessage("ben", nil, i18n.EN, m, false, 17), " ")
	want = "runuser -u ben -- env notify-send -u critical -a Screen time (zeitly) -i mail-unread-symbolic -p -r 17 " +
		"--hint=boolean:suppress-sound:true -- Message from your parents Essen"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	got = strings.Join(buildCloseNotification("ben", nil, 17), " ")
	if !strings.HasSuffix(got, "--method org.freedesktop.Notifications.CloseNotification 17") || !strings.HasPrefix(got, "runuser -u ben -- env gdbus call --session") {
		t.Errorf("close: %q", got)
	}
}
