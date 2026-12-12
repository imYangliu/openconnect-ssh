package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/imyangliu/openconnect-ssh/internal/privatefs"
)

// This LaunchAgent is separate from the VPN daemon. Writing the definition
// enables the menu on the next login without starting a duplicate now.
func trayDefinition(exe, path string) (string, []byte, error) {
	if !filepath.IsAbs(exe) || !filepath.IsAbs(path) || strings.ContainsAny(exe+path, "\x00\r\n") {
		return "", nil, errors.New("invalid desktop application path")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	label := Label(path) + ".tray"
	esc := func(s string) string { var b strings.Builder; xml.EscapeText(&b, []byte(s)); return b.String() }
	doc := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>--config</string><string>%s</string></array>
<key>LimitLoadToSessionType</key><string>Aqua</string>
<key>RunAtLoad</key><true/>
</dict></plist>
`, label, esc(exe), esc(path))
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), []byte(doc), nil
}
func TrayInstalled(ctx context.Context, exe, path string) (bool, error) {
	file, data, err := trayDefinition(exe, path)
	if err != nil {
		return false, err
	}
	f, err := privatefs.Read(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	actual, err := io.ReadAll(io.LimitReader(f, int64(len(data)+1)))
	if err != nil {
		return false, err
	}
	if !bytes.Equal(actual, data) {
		return false, errors.New("different LaunchAgent already present")
	}
	return true, nil
}
func SetTrayStartup(ctx context.Context, exe, path string, enabled bool) error {
	file, data, err := trayDefinition(exe, path)
	if err != nil {
		return err
	}
	on, err := TrayInstalled(ctx, exe, path)
	if err != nil || on == enabled {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !enabled {
		return os.Remove(file)
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := privatefs.Create(file)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		os.Remove(file)
		return err
	}
	return closeErr
}
