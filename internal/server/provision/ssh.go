// Package provision installs the agent on a device over SSH and removes it
// again (spec 7.3). Passwords are never stored: a sudo password lives only
// in memory for the duration of one run.
package provision

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	keyFile        = "ssh_ed25519"
	knownHostsFile = "known_hosts"
	keyComment     = "zeitly-server"
)

// EnsureKeypair loads the server's SSH key pair from dir or creates it
// once. authorizedLine is the line for authorized_keys.
func EnsureKeypair(dir string) (signer ssh.Signer, authorizedLine string, err error) {
	path := filepath.Join(dir, keyFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		_, priv, gerr := ed25519.GenerateKey(rand.Reader)
		if gerr != nil {
			return nil, "", gerr
		}
		block, merr := ssh.MarshalPrivateKey(priv, keyComment)
		if merr != nil {
			return nil, "", merr
		}
		b = pem.EncodeToMemory(block)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return nil, "", err
		}
	} else if err != nil {
		return nil, "", err
	}
	signer, err = ssh.ParsePrivateKey(b)
	if err != nil {
		return nil, "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " " + keyComment
	return signer, line, nil
}

// Runner runs commands as root on the device.
type Runner interface {
	Run(cmd string, stdin []byte) (stdout []byte, err error)
}

// shQuote wraps s in single quotes. That works in sh and in fish (root's
// login shell may be fish).
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// command builds the command line: always sh -c, prefixed for sudo users
// with "sudo -S -p" and an empty prompt (the password arrives on stdin,
// never on the command line).
func command(cmd string, sudo bool) string {
	c := "sh -c " + shQuote(cmd)
	if sudo {
		return "sudo -S -p '' " + c
	}
	return c
}

// HostKeys remembers the devices' SSH host keys (trust on first use).
type HostKeys struct {
	Path string
	mu   sync.Mutex
}

// Callback accepts an unknown host once and stores its key. If the key
// changes later, the connection fails.
func (h *HostKeys) Callback(hostname string, remote net.Addr, key ssh.PublicKey) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	host := knownHostKey(hostname)
	want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	b, err := os.ReadFile(h.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 2)
		if len(f) == 2 && f[0] == host {
			if f[1] == want {
				return nil
			}
			return fmt.Errorf("%w: %s now has %s", ErrHostKey, hostname, ssh.FingerprintSHA256(key))
		}
	}
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(h.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s %s\n", host, want)
	return err
}

// Forget drops the stored key of host, as given to Dial, after a parent
// confirmed that the device was reinstalled.
func (h *HostKeys) Forget(host string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, err := os.ReadFile(h.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	name := knownHostKey(withPort(host))
	var keep []string
	for _, l := range strings.SplitAfter(string(b), "\n") {
		if n, _, _ := strings.Cut(l, " "); n != name {
			keep = append(keep, l)
		}
	}
	tmp := h.Path + ".new"
	if err := os.WriteFile(tmp, []byte(strings.Join(keep, "")), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, h.Path)
}

// withPort adds port 22 if host names none.
func withPort(host string) string {
	if _, _, err := net.SplitHostPort(host); err != nil {
		return net.JoinHostPort(host, "22")
	}
	return host
}

func knownHostKey(hostname string) string {
	h, port, err := net.SplitHostPort(hostname)
	if err != nil {
		return hostname
	}
	if port == "22" {
		return h
	}
	return "[" + h + "]:" + port
}

// NewHostKeys returns the known_hosts file in the data directory.
func NewHostKeys(dir string) *HostKeys { return &HostKeys{Path: filepath.Join(dir, knownHostsFile)} }

type sshRunner struct {
	client   *ssh.Client
	sudo     bool
	password []byte
}

// Why Dial failed, where the parent can do something about it.
var (
	ErrHostKey     = errors.New("SSH host key has changed")
	ErrAuth        = errors.New("SSH login refused")
	ErrUnreachable = errors.New("SSH not reachable")
)

// Dial connects to host as user (port 22 if none is given), with the
// server's key or else the password. If user is not root, commands run via
// sudo with the same password; it may be empty (key login, NOPASSWD).
func Dial(host, user string, signer ssh.Signer, password []byte, hk *HostKeys) (Runner, error) {
	host = withPort(host)
	auth := []ssh.AuthMethod{ssh.PublicKeys(signer)}
	if len(password) > 0 {
		pw := string(password)
		auth = append(auth, ssh.Password(pw), ssh.KeyboardInteractive(
			func(_, _ string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					if !echos[i] {
						answers[i] = pw
					}
				}
				return answers, nil
			}))
	}
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: hk.Callback,
		Timeout:         10 * time.Second,
	}
	c, err := ssh.Dial("tcp", host, cfg)
	var op *net.OpError
	switch {
	case err == nil:
	case errors.Is(err, ErrHostKey):
		return nil, err
	case errors.As(err, &op) && op.Op == "dial":
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	case strings.Contains(err.Error(), "unable to authenticate"):
		return nil, fmt.Errorf("%w: %v", ErrAuth, err)
	default:
		return nil, err
	}
	return &sshRunner{client: c, sudo: user != "root", password: password}, nil
}

// Close ends the connection and forgets the password.
func Close(r Runner) {
	if s, ok := r.(*sshRunner); ok {
		for i := range s.password {
			s.password[i] = 0
		}
		s.client.Close()
	}
}

func (r *sshRunner) exec(cmd string, stdin []byte) ([]byte, error) {
	sess, err := r.client.NewSession()
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	var out, errb bytes.Buffer
	sess.Stdout, sess.Stderr = &out, &errb
	sess.Stdin = bytes.NewReader(stdin)
	if err := sess.Run(cmd); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return out.Bytes(), fmt.Errorf("%w: %s", err, msg)
	}
	return out.Bytes(), nil
}

// Run runs cmd as root. With sudo, stdin is uploaded to a file first,
// because sudo -S needs stdin for the password.
func (r *sshRunner) Run(cmd string, stdin []byte) ([]byte, error) {
	if !r.sudo {
		return r.exec(command(cmd, false), stdin)
	}
	if len(stdin) > 0 {
		tmp, err := r.exec(command("f=$(mktemp) && cat > \"$f\" && echo \"$f\"", false), stdin)
		if err != nil {
			return nil, err
		}
		f := strings.TrimSpace(string(tmp))
		cmd = "trap 'rm -f " + f + "' EXIT; (" + cmd + ") < " + f
	}
	pw := append(append([]byte(nil), r.password...), '\n')
	defer func() {
		for i := range pw {
			pw[i] = 0
		}
	}()
	return r.exec(command(cmd, true), pw)
}
