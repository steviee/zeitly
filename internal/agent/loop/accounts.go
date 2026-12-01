package loop

import (
	"bufio"
	"os"
	"strconv"
	"strings"

	"github.com/steviee/zeitly/internal/protocol"
)

// PasswdEntry is a manageable account from /etc/passwd.
type PasswdEntry struct {
	protocol.Account
	Home string
}

// ReadPasswd reads the manageable accounts: UID ≥ 1000 (without nobody)
// and a login shell that is not nologin or false.
func ReadPasswd(path string) ([]PasswdEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []PasswdEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), ":")
		if len(fields) < 7 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		uid, err := strconv.Atoi(fields[2])
		if err != nil || uid < 1000 || uid == 65534 {
			continue
		}
		shell := fields[6]
		if strings.HasSuffix(shell, "/nologin") || strings.HasSuffix(shell, "/false") || shell == "" {
			continue
		}
		out = append(out, PasswdEntry{Account: protocol.Account{UID: uid, Username: fields[0], Shell: shell}, Home: fields[5]})
	}
	return out, sc.Err()
}
