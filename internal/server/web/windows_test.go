package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

func TestWindowsUI(t *testing.T) {
	c := loggedIn(t)
	p, _ := seed(t, c)
	id := strconv.FormatInt(p, 10)
	mia, _ := c.st.CreatePerson("Mia")

	if _, body := c.get("/persons/" + id); !strings.Contains(body, "No time windows: every day is allowed all day.") ||
		!strings.Contains(body, `/persons/`+id+`/windows/1"`) {
		t.Fatal("card missing")
	}

	// Monday: two windows; the second row is removed, the empty ones ignored.
	form := url.Values{"csrf": {c.csrf("/")}, "rows": {"5"},
		"from_0": {"14:00"}, "to_0": {"20:00"},
		"from_1": {"07:00"}, "to_1": {"08:00"},
		"from_2": {"09:00"}, "to_2": {"10:00"}, "del_2": {"on"},
		"from_3": {"20:00"}, "to_3": {"00:00"}}
	resp, _ := c.post("/persons/"+id+"/windows/1", form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save: %d", resp.StatusCode)
	}
	ws, _ := c.st.Windows(p)
	want := []protocol.Window{{Weekday: 1, From: 420, To: 480}, {Weekday: 1, From: 840, To: 1200}, {Weekday: 1, From: 1200, To: 1440}}
	if len(ws) != 3 || ws[0] != want[0] || ws[1] != want[1] || ws[2] != want[2] {
		t.Fatalf("windows %v", ws)
	}
	if _, body := c.get("/persons/" + id); !strings.Contains(body, "07:00–08:00, 14:00–20:00, 20:00–24:00") {
		t.Fatal("list does not show the windows")
	}

	// Overlap: an error, nothing saved.
	bad := url.Values{"csrf": {c.csrf("/")}, "rows": {"2"}, "from_0": {"14:00"}, "to_0": {"16:00"}, "from_1": {"15:00"}, "to_1": {"17:00"}}
	resp, body := c.post("/persons/"+id+"/windows/2", bad)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "The windows overlap.") {
		t.Fatalf("overlap: %d", resp.StatusCode)
	}
	if ws, _ := c.st.Windows(p); len(ws) != 3 {
		t.Fatalf("overlap saved: %v", ws)
	}

	// Take over Monday for Tuesday: the form is filled, nothing saved.
	if _, body := c.get("/persons/" + id + "/windows/2?from=1"); !strings.Contains(body, `value="14:00"`) {
		t.Fatal("take over did not fill the form")
	}

	// For every weekday.
	all := url.Values{"csrf": {c.csrf("/")}, "rows": {"1"}, "from_0": {"15:00"}, "to_0": {"19:00"}, "all": {"1"}}
	c.post("/persons/"+id+"/windows/3", all)
	if ws, _ := c.st.Windows(p); len(ws) != 7 {
		t.Fatalf("all weekdays: %v", ws)
	}

	// Allow all day on Sunday.
	c.post("/persons/"+id+"/windows/0", url.Values{"csrf": {c.csrf("/")}, "clear": {"1"}, "rows": {"1"}, "from_0": {"15:00"}, "to_0": {"19:00"}})
	if ws, _ := c.st.Windows(p); len(ws) != 6 {
		t.Fatalf("clear Sunday: %v", ws)
	}

	// Copy to Mia.
	resp, _ = c.post("/persons/"+strconv.FormatInt(mia, 10)+"/windows/copy", url.Values{"csrf": {c.csrf("/")}, "from": {id}})
	if ws, _ := c.st.Windows(mia); resp.StatusCode != http.StatusSeeOther || len(ws) != 6 {
		t.Fatalf("copy: %d %v", resp.StatusCode, ws)
	}

	// The overview shows the state line.
	// Tuesday 15:00, window 15:00–19:00, 90 minutes of budget left:
	// the budget runs out first.
	if _, body := c.get("/"); !strings.Contains(body, "the daily budget runs out at 16:30, before the time window ends at 19:00") {
		t.Fatal("overview without the limit note")
	}

	// Remove all windows.
	resp, _ = c.post("/persons/"+id+"/windows/clear", url.Values{"csrf": {c.csrf("/")}})
	if ws, _ := c.st.Windows(p); resp.StatusCode != http.StatusSeeOther || len(ws) != 0 {
		t.Fatalf("clear: %d %v", resp.StatusCode, ws)
	}
}
