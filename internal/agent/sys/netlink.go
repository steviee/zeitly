package sys

import (
	"os"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

// nmConnectedLocal ist NM_STATE_CONNECTED_LOCAL: ein Gerät hat eine
// Verbindung, ggf. ohne Internet. Das reicht: zeitly braucht nur das Heimnetz.
const nmConnectedLocal = 50

// NetLink fragt NetworkManager über D-Bus. Ist NetworkManager nicht
// erreichbar, entscheidet die Default-Route in /proc/net/route.
type NetLink struct {
	RouteFile string // Standard /proc/net/route
}

func (n *NetLink) Up() (bool, error) {
	if up, err := nmUp(); err == nil {
		return up, nil
	}
	path := n.RouteFile
	if path == "" {
		path = "/proc/net/route"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return hasDefaultRoute(string(b)), nil
}

func nmUp() (bool, error) {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return false, err
	}
	defer c.Close()
	v, err := c.Object("org.freedesktop.NetworkManager", "/org/freedesktop/NetworkManager").
		GetProperty("org.freedesktop.NetworkManager.State")
	if err != nil {
		return false, err
	}
	state, _ := v.Value().(uint32)
	return state >= nmConnectedLocal, nil
}

// hasDefaultRoute prüft, ob /proc/net/route eine aktive Default-Route enthält.
func hasDefaultRoute(table string) bool {
	for i, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 4 || f[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err == nil && flags&0x1 != 0 { // RTF_UP
			return true
		}
	}
	return false
}
