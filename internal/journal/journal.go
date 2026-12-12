// Package journal owns the bounded, private OCH lifecycle log. It accepts
// only state transitions, never raw authentication or transport errors.
package journal

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

const (
	MaxSize = 1 << 20
	Backups = 3
)

func Path(socket string) string { return socket + ".events.log" }

type Log struct {
	Path  string
	Limit int64
}

// Rotate checks an existing destination before replacing it. The only writer
// is the daemon that holds the corresponding IPC listener.
func Rotate(path string, limit int64) error {
	f, err := privatefs.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := f.Stat()
	f.Close()
	if err != nil || info.Size() < limit {
		return err
	}
	for i := Backups; i > 0; i-- {
		from := path
		if i > 1 {
			from += "." + strconv.Itoa(i-1)
		}
		to := path + "." + strconv.Itoa(i)
		f, err := privatefs.Read(from)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		f.Close()
		f, err = privatefs.Read(to)
		if err == nil {
			f.Close()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err = privatefs.Replace(from, to); err != nil {
			return err
		}
	}
	return nil
}

func New(socket string) (*Log, error) {
	path := Path(socket)
	if err := privatefs.EnsureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	l := &Log{path, MaxSize}
	return l, l.Record("", "started", "")
}

func (l *Log) Record(name, state, reason string) error {
	if len(name) > 128 {
		name = name[:128]
	}
	msg := time.Now().UTC().Format(time.RFC3339) + "  " + state
	if name != "" {
		msg += "  profile=" + strconv.Quote(name)
	}
	if reason != "" {
		msg += "  reason=" + reason
	}
	msg += "\n"
	if err := Rotate(l.Path, l.Limit-int64(len(msg))); err != nil {
		return err
	}
	f, err := privatefs.Append(l.Path)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, msg)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// Cursor does not keep an open file between polls. Windows must be able to
// rename a log while another process is following it.
type Cursor struct {
	info   os.FileInfo
	offset int64
}

func (c *Cursor) Read(path string, lines int) (string, error) {
	f, err := privatefs.Read(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	pos := c.offset
	if c.info == nil || !os.SameFile(info, c.info) || info.Size() < pos {
		pos = 0
	}
	if info.Size()-pos > MaxSize {
		pos = info.Size() - MaxSize
	}
	if _, err = f.Seek(pos, io.SeekStart); err != nil {
		return "", err
	}
	r := bufio.NewReader(io.LimitReader(f, MaxSize))
	var data []string
	for {
		line, e := r.ReadString('\n')
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
		data = append(data, line)
		pos += int64(len(line))
	}
	c.info, c.offset = info, pos
	if lines > 0 && len(data) > lines {
		data = data[len(data)-lines:]
	}
	return strings.Join(data, ""), nil
}
