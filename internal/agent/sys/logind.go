package sys

import (
	"github.com/godbus/dbus/v5"

	"github.com/steviee/zeitly/internal/enforce"
)

const (
	logindDest    = "org.freedesktop.login1"
	logindPath    = "/org/freedesktop/login1"
	logindManager = "org.freedesktop.login1.Manager"
	logindSession = "org.freedesktop.login1.Session"
)

// Logind spricht über den System-Bus mit systemd-logind.
type Logind struct {
	conn *dbus.Conn
}

// NewLogind verbindet sich mit dem System-Bus.
func NewLogind() (*Logind, error) {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return &Logind{conn: c}, nil
}

func (l *Logind) manager() dbus.BusObject { return l.conn.Object(logindDest, logindPath) }

// List liefert alle Sitzungen mit Class=user.
func (l *Logind) List() ([]enforce.Session, error) {
	var raw []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if err := l.manager().Call(logindManager+".ListSessions", 0).Store(&raw); err != nil {
		return nil, err
	}
	var out []enforce.Session
	for _, s := range raw {
		obj := l.conn.Object(logindDest, s.Path)
		class, err := obj.GetProperty(logindSession + ".Class")
		if err != nil || class.Value() != "user" {
			continue
		}
		active, _ := obj.GetProperty(logindSession + ".Active")
		idle, _ := obj.GetProperty(logindSession + ".IdleHint")
		a, _ := active.Value().(bool)
		i, _ := idle.Value().(bool)
		out = append(out, enforce.Session{ID: s.ID, UID: int(s.UID), Active: a, Idle: i})
	}
	return out, nil
}

func (l *Logind) Lock(id string) error {
	return l.manager().Call(logindManager+".LockSession", 0, id).Err
}

func (l *Logind) Terminate(id string) error {
	return l.manager().Call(logindManager+".TerminateSession", 0, id).Err
}
