package setup

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/imyangliu/tunless/internal/privatefs"
)

var sshName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var sshUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]*$`)

func (r *Runner) ssh(configPath, via string) error {
	host, e := r.ask("SSH target host", "")
	if e != nil {
		return e
	}
	fallback := os.Getenv("USER")
	if runtime.GOOS == "windows" {
		fallback = os.Getenv("USERNAME")
	}
	user, e := r.ask("SSH username", fallback)
	if e != nil {
		return e
	}
	port, e := r.ask("SSH port", "22")
	if e != nil {
		return e
	}
	alias, e := r.ask("SSH alias", via)
	if e != nil {
		return e
	}
	if e = WriteSSH(r.Home, r.Executable, configPath, via, alias, host, user, port); e != nil {
		return e
	}
	fmt.Fprintf(r.Output, "SSH configured. Run: ssh %s\n", alias)
	fmt.Fprintf(r.Output, "If other Include files define this alias, verify the effective configuration with ssh -G %s.\n", alias)
	return nil
}
func WriteSSH(home, executable, configPath, via, alias, host, user, port string) error {
	if !sshName.MatchString(alias) || !sshUser.MatchString(user) || !validName.MatchString(via) {
		return errors.New("invalid SSH alias, user or VPN profile name")
	}
	if net.ParseIP(strings.Trim(host, "[]")) == nil && !sshName.MatchString(host) {
		return errors.New("invalid SSH target host")
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return errors.New("invalid SSH port")
	}
	if !filepath.IsAbs(home) || !filepath.IsAbs(executable) || !filepath.IsAbs(configPath) || strings.ContainsAny(home+executable+configPath, "\r\n\x00") {
		return errors.New("SSH ProxyCommand requires absolute single-line paths")
	}
	if runtime.GOOS == "windows" && (strings.Contains(home+executable+configPath, "\"") || !filepath.IsLocal(strings.SplitN(alias, ".", 2)[0]) || !filepath.IsLocal(alias+".config")) {
		return errors.New("invalid Windows SSH alias or path")
	}
	dir := filepath.Join(home, ".ssh")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("SSH directory must not be a symlink")
	}
	main := filepath.Join(dir, "config")
	if i, e := os.Lstat(main); e == nil && !i.Mode().IsRegular() {
		return errors.New("SSH config must be a regular file, not a symlink")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	old, e := os.ReadFile(main)
	existed := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	managed := filepath.Join(dir, "tunless.d")
	if i, e := os.Lstat(managed); e == nil && (!i.IsDir() || i.Mode()&os.ModeSymlink != 0) {
		return errors.New("SSH managed directory must not be a symlink")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	entries, err := os.ReadDir(managed)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	contents := [][]byte{old}
	for _, entry := range entries {
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".config") {
			continue
		}
		if !entry.Type().IsRegular() {
			return errors.New("SSH alias file must be a regular file")
		}
		b, e := os.ReadFile(filepath.Join(managed, entry.Name()))
		if e != nil {
			return e
		}
		contents = append(contents, b)
	}
	for _, b := range contents {
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(strings.Replace(strings.TrimPrefix(line, "\ufeff"), "=", " ", 1))
			if len(fields) > 1 && strings.EqualFold(fields[0], "Host") {
				for _, h := range fields[1:] {
					if strings.HasPrefix(h, "#") {
						break
					}
					if strings.EqualFold(strings.Trim(h, "\"'"), alias) {
						return errors.New("SSH alias already exists; choose another alias or edit it explicitly")
					}
				}
			}
		}
	}
	if e = os.MkdirAll(managed, 0700); e != nil {
		return e
	}
	quote := func(s string) string {
		s = strings.ReplaceAll(s, "%", "%%")
		if runtime.GOOS == "windows" {
			return "\"" + filepath.ToSlash(s) + "\""
		}
		return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
	}
	text := fmt.Sprintf("Host %s\n  HostName %s\n  User %s\n  Port %d\n  ProxyCommand %s proxy-command --config %s --via %s %%h %%p\n", alias, host, user, n, quote(executable), quote(configPath), via)
	path := filepath.Join(managed, alias+".config")
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		return errors.New("SSH managed file already exists")
	}
	if e = writeNewAtomic(path, []byte(text)); e != nil {
		return e
	}
	include := sshInclude(home)
	// The include must precede existing Host/Match sections for all new aliases.
	present := false
	for _, line := range strings.Split(string(old), "\n") {
		fields := strings.Fields(strings.Replace(strings.TrimPrefix(line, "\ufeff"), "=", " ", 1))
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if strings.EqualFold(fields[0], "Host") || strings.EqualFold(fields[0], "Match") {
			break
		}
		if strings.TrimSpace(line) == include || strings.TrimSpace(line) == "Include ~/.ssh/tunless.d/*.config" {
			present = true
		}
	}
	if !present {
		current, readErr := os.ReadFile(main)
		if existed && (readErr != nil || !bytes.Equal(current, old)) || !existed && !os.IsNotExist(readErr) {
			os.Remove(path)
			return errors.New("SSH configuration changed during setup; existing edits were preserved")
		}
		newline := "\n"
		if bytes.Contains(old, []byte("\r\n")) {
			newline = "\r\n"
		}
		if e = writeAtomic(main, append([]byte(include+newline), bytes.TrimPrefix(old, []byte("\xef\xbb\xbf"))...)); e != nil {
			os.Remove(path)
			return e
		}
	}
	return nil
}

func writeNewAtomic(path string, data []byte) error {
	f, e := privatefs.Temp(filepath.Dir(path), ".tunless-ssh-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), path)
}

func sshInclude(home string) string {
	if runtime.GOOS == "windows" {
		return "Include \"" + filepath.ToSlash(filepath.Join(home, ".ssh", "tunless.d", "*.config")) + "\""
	}
	return "Include ~/.ssh/tunless.d/*.config"
}
