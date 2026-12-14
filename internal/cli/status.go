package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
	"github.com/imyangliu/openconnect-ssh/internal/diagnostic"
	"github.com/imyangliu/openconnect-ssh/internal/journal"
	"golang.org/x/term"
)

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for s := range values {
		keys = append(keys, s)
	}
	sort.Strings(keys)
	return keys
}
func label(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, s)
}
func dataSize(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	val := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		val /= 1024
		if val < 1024 {
			return fmt.Sprintf("%.1f %s", val, unit)
		}
	}
	return "—"
}
func since(t, timeNow time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return max(timeNow.Sub(t), 0).Truncate(time.Second).String()
}

func syncWarnings(r daemon.Reply, path string) []diagnostic.Check {
	var checks []diagnostic.Check
	if r.ConfigStale != nil && *r.ConfigStale {
		checks = append(checks, diagnostic.Check{Stage: "config_sync", State: "warn", Code: "config_stale",
			Message: "Saved VPN settings differ from the running service.",
			Advice:  fmt.Sprintf("Run och restart --config %s to apply them. Restarting interrupts active connections.", cliQuote(path))})
	}
	if r.VersionMismatch {
		checks = append(checks, diagnostic.Check{Stage: "version", State: "warn", Code: "version_mismatch",
			Message: fmt.Sprintf("CLI %s and service %s differ.", label(r.CLIVersion), label(r.Version)),
			Advice:  "Check the installed service executable and restart it with the current build."})
	}
	return checks
}

func writeSyncWarnings(out io.Writer, r daemon.Reply, path string) {
	for _, check := range syncWarnings(r, path) {
		fmt.Fprintf(out, "Warning [%s] %s %s\n", check.Code, check.Message, check.Advice)
	}
}

func formatStatus(r, prev daemon.Reply, now time.Time, elapsed time.Duration, configPath string) string {
	var s strings.Builder
	fmt.Fprintf(&s, "OCH %s   •   running   •   uptime %s\n\n", label(r.Version), since(r.Started, now))
	writeSyncWarnings(&s, r, configPath)
	w := tabwriter.NewWriter(&s, 0, 4, 3, ' ', 0)
	fmt.Fprintln(w, "PROFILE\tPROTOCOL\tSTATE\tTCP\tUDP\tECHO\tSENT\tRECEIVED\tIN STATE")
	for _, name := range sortedKeys(r.Details) {
		info := r.Details[name]
		t := info.Traffic
		state := info.State
		if info.Reason != "" && info.Reason != state {
			state += " (" + info.Reason + ")"
		}
		if info.State == "reconnecting" && !info.RetryAt.IsZero() {
			state += fmt.Sprintf(" retry in %s", max(info.RetryAt.Sub(now), 0).Round(time.Second))
		}
		up, down := dataSize(t.Up), dataSize(t.Down)
		if prior, ok := prev.Details[name]; ok && prev.Started.Equal(r.Started) && elapsed > 0 && t.Up >= prior.Traffic.Up && t.Down >= prior.Traffic.Down {
			up += " (" + dataSize(uint64(float64(t.Up-prior.Traffic.Up)/elapsed.Seconds())) + "/s)"
			down += " (" + dataSize(uint64(float64(t.Down-prior.Traffic.Down)/elapsed.Seconds())) + "/s)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n", label(name), info.Protocol, state, t.TCP, t.UDP, t.Echo, up, down, since(info.Since, now))
	}
	w.Flush()
	if len(r.Details) == 0 {
		fmt.Fprintln(&s, "No configured VPN profiles.")
	}
	if len(r.Listeners) > 0 {
		fmt.Fprintln(&s, "\nMIXED PROXIES")
	}
	for _, name := range sortedKeys(r.Listeners) {
		fmt.Fprintf(&s, "  %s  %s\n", label(name), r.Listeners[name])
	}
	for _, name := range sortedKeys(r.Details) {
		if r.Details[name].State == "login_required" {
			fmt.Fprintf(&s, "\nSign in with och login --config %s --via %s\n", cliQuote(configPath), cliQuote(name))
		}
	}
	return s.String()
}

func statusCommand(ctx context.Context, args []string, out io.Writer, terminal bool) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "configuration file")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON (JSON Lines when watching)")
	text := fs.Bool("text", false, "force a table even when redirected")
	watch := fs.Bool("watch", false, "refresh until interrupted")
	interval := fs.Duration("interval", time.Second, "watch refresh interval (250ms to 1m)")
	count := fs.Int("count", 0, "number of watch snapshots; zero runs until interrupted")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 || *text && *asJSON || *interval < 250*time.Millisecond || *interval > time.Minute || *count < 0 || !*watch && *count != 0 {
		return errors.New("use och status [--json | --text] [--watch [--interval 1s] [--count N]]")
	}
	jsonMode := *asJSON || !terminal && !*text && !*watch
	var prev daemon.Reply
	var last time.Time
	for i := 1; ; i++ {
		c, e := loadConfig(*path)
		if e != nil {
			return e
		}
		snapshot, e := daemon.Status(ctx, c)
		if ctx.Err() != nil && *watch {
			return nil
		}
		if e != nil {
			return e
		}
		now := time.Now()
		if jsonMode {
			if e = json.NewEncoder(out).Encode(snapshot); e != nil {
				return e
			}
		} else {
			if terminal && *watch {
				fmt.Fprint(out, "\x1b[H\x1b[2J")
			}
			if _, e = fmt.Fprint(out, formatStatus(snapshot, prev, now, now.Sub(last), *path)); e != nil {
				return e
			}
		}
		if !*watch || *count > 0 && i >= *count {
			return nil
		}
		last, prev = now, snapshot
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(*interval):
		}
	}
}

func runStatus(ctx context.Context, args []string) error {
	return statusCommand(ctx, args, os.Stdout, term.IsTerminal(int(os.Stdout.Fd())))
}
func logsCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "configuration file")
	tail := fs.Int("tail", 50, "initial number of lines")
	follow := fs.Bool("follow", false, "follow log rotation until interrupted")
	printPath := fs.Bool("path", false, "print the event log path")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 || *tail < 1 || *tail > 10000 {
		return errors.New("use och logs [--path] [--tail 1..10000] [--follow]")
	}
	c, e := loadConfig(*path)
	if e != nil {
		return e
	}
	file := journal.Path(c.Socket)
	if *printPath {
		fmt.Println(file)
		return nil
	}
	var cursor journal.Cursor
	lines := *tail
	for {
		text, err := cursor.Read(file, lines)
		if err != nil && (!*follow || !errors.Is(err, os.ErrNotExist)) {
			return err
		}
		if text != "" {
			if _, err = fmt.Print(text); err != nil {
				return err
			}
		}
		if !*follow {
			return nil
		}
		lines = 0
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}
