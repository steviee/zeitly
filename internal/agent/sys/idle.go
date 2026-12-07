package sys

import (
	"context"
	"fmt"
	"os/user"
	"strconv"
	"strings"
	"time"
)

// GNOMEIdle reads the idle time from Mutter and the idle inhibitors from
// gnome-session, through gdbus in the account's session. It does not use
// the account's idle settings ("Blank screen", which the account can set
// to "Never"), so the threshold stays the agent's own.
type GNOMEIdle struct{}

// inhibitIdle is gnome-session's inhibit flag for "don't go idle".
const inhibitIdle = "8"

func (GNOMEIdle) Idle(uid int) (time.Duration, bool, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return 0, false, fmt.Errorf("account %d: %w", uid, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	call := func(dest, path, method string, args ...string) (string, error) {
		argv := asUser(u.Username, baseEnv(uid), append([]string{"gdbus", "call", "--session",
			"--dest", dest, "--object-path", path, "--method", method}, args...)...)
		out, _, err := run(ctx, argv)
		return out, err
	}
	out, err := call("org.gnome.Mutter.IdleMonitor", "/org/gnome/Mutter/IdleMonitor/Core", "org.gnome.Mutter.IdleMonitor.GetIdletime")
	if err != nil {
		return 0, false, fmt.Errorf("idle time: %w", err)
	}
	ms, err := parseIdletime(out)
	if err != nil {
		return 0, false, err
	}
	// Without gnome-session (or on error) nothing counts as inhibited.
	inh, _ := call("org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.IsInhibited", inhibitIdle)
	return time.Duration(ms) * time.Millisecond, strings.TrimSpace(inh) == "(true,)", nil
}

// parseIdletime reads gdbus's "(uint64 12345,)".
func parseIdletime(out string) (uint64, error) {
	s := strings.TrimSpace(out)
	s = strings.TrimSuffix(strings.TrimPrefix(s, "(uint64 "), ",)")
	ms, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("idle time: unexpected answer %q", strings.TrimSpace(out))
	}
	return ms, nil
}
