package web

import "strings"

type fakeHost struct {
	cmds   []string
	config []byte
	pw     string
}

func (f *fakeHost) Run(cmd string, stdin []byte) ([]byte, error) {
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.HasPrefix(cmd, "cat /etc/os-release"):
		return []byte("PRETTY_NAME=\"CachyOS\"\nID=cachyos\nID_LIKE=arch\nZEITLY_ARCH=x86_64\nZEITLY_HOST=testbox\nZEITLY_HAS=gnome-shell\nZEITLY_HAS=notify-send\nZEITLY_HAS=zenity\nZEITLY_HAS=nmcli\nZEITLY_HAS=systemctl\n"), nil
	case cmd == "getent passwd":
		return []byte("root:x:0:0::/root:/bin/bash\nalex:x:1000:1000::/home/alex:/bin/bash\nparent:x:1001:1001::/home/parent:/bin/zsh\n"), nil
	case strings.Contains(cmd, "config.json"):
		f.config = stdin
	}
	return nil, nil
}
