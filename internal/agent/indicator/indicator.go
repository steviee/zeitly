// Package indicator is the status indicator in the top bar (more-time
// spec 5): a StatusNotifierItem with the remaining time as its label and a
// menu via com.canonical.dbusmenu. GNOME shows it with the extension
// "AppIndicator and KStatusNotifierItem Support".
package indicator

import (
	"fmt"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/steviee/zeitly/internal/i18n"
)

const (
	itemPath    = dbus.ObjectPath("/StatusNotifierItem")
	menuPath    = dbus.ObjectPath("/MenuBar")
	itemIface   = "org.kde.StatusNotifierItem"
	menuIface   = "com.canonical.dbusmenu"
	watchName   = "org.kde.StatusNotifierWatcher"
	watchPath   = dbus.ObjectPath("/StatusNotifierWatcher")
	iconName    = "alarm-symbolic"
	menuInfoID  = 1
	menuReqID   = 2
	menuResetID = 3
	menuSepID   = 4
	menuOpenID  = 5
)

// View is what the indicator currently shows. All texts are already in the
// account's language.
type View struct {
	Label        string // next to the icon, e.g. "25 min"; empty: icon only
	Info         string // first menu line, e.g. "25 minutes of screen time left today"
	CanRequest   bool   // menu item "Ask for more time …" enabled
	Title        string // item title and tooltip heading, e.g. "Screen time"
	RequestLabel string // label of the request menu item
	Reset        string // second, dimmed menu line, e.g. "back to 2 hours at 04:00"; empty: none
	OpenLabel    string // label of the menu item that opens the status window
}

// Indicator is a StatusNotifierItem on the session bus.
type Indicator struct {
	conn      *dbus.Conn
	name      string
	props     *prop.Properties
	onRequest func()
	onOpen    func()

	mu       sync.Mutex
	view     View
	revision uint32
}

// New connects to the session bus and exports item and menu. onRequest is
// called for "Ask for more time …", onOpen for "Open screen time" (both in
// a goroutine). lang sets the texts until the first Show.
func New(lang i18n.Lang, onRequest, onOpen func()) (*Indicator, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	in := &Indicator{conn: conn, onRequest: onRequest, onOpen: onOpen, revision: 1,
		name: fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid()),
		view: View{Title: lang.T("agent.indicator.title"), RequestLabel: lang.T("agent.indicator.request"),
			OpenLabel: lang.T("agent.indicator.open")}}
	if err := in.export(); err != nil {
		conn.Close()
		return nil, err
	}
	reply, err := conn.RequestName(in.name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		conn.Close()
		return nil, fmt.Errorf("bus name %s: %v", in.name, err)
	}
	return in, nil
}

// Close drops the connection (the indicator disappears).
func (in *Indicator) Close() { in.conn.Close() }

// Lost is closed when the connection to the session bus is gone, for
// example because the user's bus was restarted after a logout while the
// user manager kept running. The indicator can no longer be seen then and
// has to start over on the new bus.
func (in *Indicator) Lost() <-chan struct{} { return in.conn.Context().Done() }

// WatcherChanged signals when the watcher (the AppIndicator extension in
// GNOME Shell) appears or goes away, so that the item can register again
// right away instead of at the next periodic Register. If the signal
// cannot be subscribed, the channel never fires and the periodic Register
// still covers it.
func (in *Indicator) WatcherChanged() <-chan struct{} {
	out := make(chan struct{}, 1)
	err := in.conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watchName),
	)
	if err != nil {
		return out
	}
	sigs := make(chan *dbus.Signal, 4)
	in.conn.Signal(sigs)
	go func() {
		for s := range sigs {
			if s.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(s.Body) == 0 || s.Body[0] != watchName {
				continue
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}

func (in *Indicator) export() error {
	in.props = prop.New(in.conn, itemPath, prop.Map{itemIface: {
		"Category":           {Value: "ApplicationStatus", Emit: prop.EmitFalse},
		"Id":                 {Value: "zeitly", Emit: prop.EmitFalse},
		"Title":              {Value: in.view.Title, Emit: prop.EmitFalse},
		"Status":             {Value: "Active", Emit: prop.EmitFalse},
		"WindowId":           {Value: int32(0), Emit: prop.EmitFalse},
		"IconName":           {Value: iconName, Emit: prop.EmitFalse},
		"IconThemePath":      {Value: "", Emit: prop.EmitFalse},
		"ItemIsMenu":         {Value: true, Emit: prop.EmitFalse},
		"Menu":               {Value: menuPath, Emit: prop.EmitFalse},
		"ToolTip":            {Value: tooltip(in.view.Title, ""), Emit: prop.EmitFalse},
		"XAyatanaLabel":      {Value: "", Emit: prop.EmitFalse},
		"XAyatanaLabelGuide": {Value: "00:00", Emit: prop.EmitFalse},
	}})
	if err := in.conn.Export(itemMethods{in}, itemPath, itemIface); err != nil {
		return err
	}
	if err := in.conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(itemPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: itemIface, Properties: in.props.Introspection(itemIface),
				Methods: introspect.Methods(itemMethods{in}),
				Signals: []introspect.Signal{{Name: "NewToolTip"}, {Name: "NewIcon"}, {Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
					{Name: "XAyatanaNewLabel", Args: []introspect.Arg{{Name: "label", Type: "s"}, {Name: "guide", Type: "s"}}}}},
		},
	}), itemPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	menuProps := prop.New(in.conn, menuPath, prop.Map{menuIface: {
		"Version":       {Value: uint32(3), Emit: prop.EmitFalse},
		"TextDirection": {Value: "ltr", Emit: prop.EmitFalse},
		"Status":        {Value: "normal", Emit: prop.EmitFalse},
		"IconThemePath": {Value: []string{}, Emit: prop.EmitFalse},
	}})
	m := menuMethods{in}
	if err := in.conn.Export(m, menuPath, menuIface); err != nil {
		return err
	}
	return in.conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: menuIface, Properties: menuProps.Introspection(menuIface), Methods: introspect.Methods(m),
				Signals: []introspect.Signal{
					{Name: "LayoutUpdated", Args: []introspect.Arg{{Name: "revision", Type: "u"}, {Name: "parent", Type: "i"}}},
					{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{{Name: "updatedProps", Type: "a(ia{sv})"}, {Name: "removedProps", Type: "a(ias)"}}},
				}},
		},
	}), menuPath, "org.freedesktop.DBus.Introspectable")
}

// Register registers the item with the watcher (the AppIndicator
// extension). It is idempotent and called regularly, because the watcher
// forgets everything after a shell restart.
func (in *Indicator) Register() error {
	w := in.conn.Object(watchName, watchPath)
	if v, err := w.GetProperty(watchName + ".RegisteredStatusNotifierItems"); err == nil {
		if items, ok := v.Value().([]string); ok {
			for _, it := range items {
				if it == in.name || it == in.name+string(itemPath) {
					return nil
				}
			}
		}
	}
	return w.Call(watchName+".RegisterStatusNotifierItem", 0, in.name).Err
}

// Show updates label, tooltip and menu.
func (in *Indicator) Show(v View) {
	in.mu.Lock()
	changed := v != in.view
	in.view = v
	if changed {
		in.revision++
	}
	rev := in.revision
	in.mu.Unlock()
	if !changed {
		return
	}
	in.props.SetMust(itemIface, "XAyatanaLabel", v.Label)
	in.props.SetMust(itemIface, "Title", v.Title)
	in.props.SetMust(itemIface, "ToolTip", tooltip(v.Title, v.Info))
	_ = in.conn.Emit(itemPath, itemIface+".XAyatanaNewLabel", v.Label, "00:00")
	_ = in.conn.Emit(itemPath, itemIface+".NewToolTip")
	_ = in.conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
}

type pixmap struct {
	W, H int32
	Data []byte
}

type tip struct {
	Icon   string
	Images []pixmap
	Title  string
	Text   string
}

func tooltip(title, text string) tip {
	return tip{Icon: iconName, Images: []pixmap{}, Title: title, Text: text}
}

// --- org.kde.StatusNotifierItem ------------------------------------------------

type itemMethods struct{ in *Indicator }

func (itemMethods) Activate(x, y int32) *dbus.Error          { return nil }
func (itemMethods) SecondaryActivate(x, y int32) *dbus.Error { return nil }
func (itemMethods) ContextMenu(x, y int32) *dbus.Error       { return nil }
func (itemMethods) Scroll(delta int32, dir string) *dbus.Error {
	return nil
}

// --- com.canonical.dbusmenu ---------------------------------------------------------

type menuItem struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuMethods struct{ in *Indicator }

func (in *Indicator) items() (uint32, []menuItem) {
	in.mu.Lock()
	v, rev := in.view, in.revision
	in.mu.Unlock()
	info := v.Info
	if info == "" {
		info = v.Title
	}
	item := func(id int32, props ...any) menuItem {
		it := menuItem{ID: id, Props: map[string]dbus.Variant{}, Children: []dbus.Variant{}}
		for i := 0; i+1 < len(props); i += 2 {
			it.Props[props[i].(string)] = dbus.MakeVariant(props[i+1])
		}
		return it
	}
	items := []menuItem{item(menuInfoID, "label", info, "enabled", false)}
	if v.Reset != "" {
		items = append(items, item(menuResetID, "label", v.Reset, "enabled", false))
	}
	items = append(items,
		item(menuSepID, "type", "separator"),
		item(menuReqID, "label", v.RequestLabel, "enabled", v.CanRequest))
	if v.OpenLabel != "" {
		items = append(items, item(menuOpenID, "label", v.OpenLabel, "enabled", true))
	}
	return rev, items
}

func (m menuMethods) GetLayout(parentID int32, depth int32, names []string) (uint32, menuItem, *dbus.Error) {
	rev, items := m.in.items()
	root := menuItem{ID: 0, Props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}}
	for _, it := range items {
		if parentID == it.ID {
			return rev, it, nil
		}
		root.Children = append(root.Children, dbus.MakeVariant(it))
	}
	return rev, root, nil
}

func (m menuMethods) GetGroupProperties(ids []int32, names []string) ([]menuProps, *dbus.Error) {
	_, items := m.in.items()
	var out []menuProps
	for _, it := range items {
		for _, id := range ids {
			if id == it.ID {
				out = append(out, menuProps{ID: it.ID, Props: it.Props})
			}
		}
	}
	return out, nil
}

func (m menuMethods) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	_, items := m.in.items()
	for _, it := range items {
		if it.ID == id {
			if v, ok := it.Props[name]; ok {
				return v, nil
			}
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m menuMethods) Event(id int32, event string, data dbus.Variant, ts uint32) *dbus.Error {
	if id == menuOpenID && event == "clicked" && m.in.onOpen != nil {
		go m.in.onOpen()
	}
	if id == menuReqID && event == "clicked" && m.in.onRequest != nil {
		m.in.mu.Lock()
		ok := m.in.view.CanRequest
		m.in.mu.Unlock()
		if ok {
			go m.in.onRequest()
		}
	}
	return nil
}

type menuEvent struct {
	ID    int32
	Event string
	Data  dbus.Variant
	Time  uint32
}

func (m menuMethods) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.Event, e.Data, e.Time)
	}
	return []int32{}, nil
}

func (m menuMethods) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (m menuMethods) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}
