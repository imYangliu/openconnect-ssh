package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/imyangliu/tunless/internal/config"
	"github.com/imyangliu/tunless/internal/daemon"
	"github.com/imyangliu/tunless/internal/setup"
	"golang.org/x/term"
)

// The standard flag parser stops at the first positional. Limit interspersed
// flags to the configuration commands; never rearrange SSH or proxy arguments.
func parseSettings(fs *flag.FlagSet, args []string) error {
	var options, positionals []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			positionals = append(positionals, args...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positionals = append(positionals, arg)
			continue
		}
		key, _, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		opt := fs.Lookup(key)
		if opt == nil {
			return fs.Parse([]string{arg})
		}
		options = append(options, arg)
		boolean, ok := opt.Value.(interface{ IsBoolFlag() bool })
		if !hasValue && (!ok || !boolean.IsBoolFlag()) {
			if len(args) == 0 {
				return fmt.Errorf("missing value for --%s", key)
			}
			options = append(options, args[0])
			args = args[1:]
		}
	}
	options = append(options, "--")
	return fs.Parse(append(options, positionals...))
}

func setupGateway(fs *flag.FlagSet, server string, add bool) (string, bool, error) {
	if fs.NArg() > 1 {
		return "", false, errors.New("provide one VPN gateway")
	}
	if fs.NArg() == 1 {
		duplicate := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "server" {
				duplicate = true
			}
		})
		if duplicate {
			return "", false, errors.New("provide the gateway once, as HOST or --server URL")
		}
		if strings.TrimSpace(fs.Arg(0)) == "" {
			return "", false, errors.New("empty VPN gateway")
		}
		return fs.Arg(0), true, nil
	}
	if add && server == "" {
		return "", false, errors.New("use tunless add GATEWAY [--name NAME] [--listen PORT]")
	}
	return server, add, nil
}

const configUsage = `tunless config show [NAME] [--json] [--config FILE]
tunless config set NAME.listen PORT [--config FILE]
tunless config set listeners.ID.listen ADDRESS [--config FILE]`

func configCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, configUsage)
		return nil
	}
	action := args[0]
	fs := flag.NewFlagSet("config "+action, flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "configuration file")
	var asJSON bool
	if action == "show" {
		fs.BoolVar(&asJSON, "json", false, "print a safe configuration summary as JSON")
	}
	fs.Usage = func() { fmt.Fprintln(fs.Output(), configUsage) }
	if err := parseSettings(fs, args[1:]); err != nil {
		return err
	}
	switch action {
	case "show":
		if fs.NArg() > 1 {
			return errors.New(configUsage)
		}
		c, err := loadConfig(*path)
		if err != nil {
			return err
		}
		name := fs.Arg(0)
		if name != "" {
			if _, ok := c.Profiles[name]; !ok {
				return fmt.Errorf("unknown VPN profile %q", name)
			}
		}
		return showConfig(out, c, name, asJSON)
	case "set":
		if fs.NArg() != 2 {
			return errors.New(configUsage)
		}
		result, err := setup.SetListener(ctx, *path, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		if !result.Changed {
			fmt.Fprintf(out, "Unchanged: %s = %s\n", label(result.Name), result.Address)
			return nil
		}
		fmt.Fprintf(out, "Saved: %s = %s\n", label(result.Name), result.Address)
		if result.Running {
			absolute, _ := filepath.Abs(*path)
			fmt.Fprintf(out, "Active connections were preserved. Apply with tunless service restart --config %s\n", cliQuote(absolute))
		}
		return nil
	default:
		return errors.New(configUsage)
	}
}

// Show disk settings, not the daemon snapshot. Map private paths to booleans
// and strip userinfo, paths and queries from the gateway before printing.
func showConfig(out io.Writer, c config.Config, name string, asJSON bool) error {
	type summary struct {
		Name           string            `json:"name"`
		Gateway        string            `json:"gateway"`
		Protocol       string            `json:"protocol"`
		Authentication string            `json:"authentication"`
		LoginDomain    string            `json:"login_domain,omitempty"`
		SavedAuth      bool              `json:"persistent"`
		Pinned         bool              `json:"tunnel_certificate_configured"`
		Listeners      map[string]string `json:"listeners"`
	}
	rows := []summary{}
	for _, p := range summarizeProfiles(c, daemon.Reply{}, name) {
		profile := c.Profiles[p.Name]
		item := summary{Name: p.Name, Gateway: p.Gateway, Protocol: p.Protocol, Authentication: p.Authentication, LoginDomain: profile.LoginDomain, SavedAuth: p.Persistent, Pinned: profile.TunnelCertificateFile != "", Listeners: map[string]string{}}
		for id, l := range c.Listeners {
			if l.Via == p.Name {
				item.Listeners[id] = l.Listen
			}
		}
		rows = append(rows, item)
	}
	if asJSON {
		if name != "" && len(rows) == 1 {
			return json.NewEncoder(out).Encode(rows[0])
		}
		return json.NewEncoder(out).Encode(rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "No VPN profiles. Run tunless setup GATEWAY.")
	}
	for i, row := range rows {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "%s  ·  %s  ·  %s\n", label(row.Name), row.Protocol, label(row.Authentication))
		fmt.Fprintln(out, "  Gateway     ", label(row.Gateway))
		if row.LoginDomain != "" {
			fmt.Fprintln(out, "  Login domain", label(row.LoginDomain))
		}
		for _, id := range sortedKeys(row.Listeners) {
			fmt.Fprintf(out, "  Proxy        %s  (%s)\n", row.Listeners[id], label(id))
		}
		fmt.Fprintf(out, "  Save login   %t\n  Tunnel pins  %t\n", row.SavedAuth, row.Pinned)
	}
	return nil
}

func removeCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "confirm removal without prompting")
	path := fs.String("config", config.DefaultPath(), "configuration file")
	if err := parseSettings(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("use tunless remove NAME [--yes]")
	}
	name := fs.Arg(0)
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("removal requires confirmation; use tunless remove NAME --yes")
		}
		confirmed, err := setup.ConfirmRemoval(ctx, os.Stdin, os.Stderr, name)
		if err != nil {
			return err
		}
		if !confirmed {
			return errors.New("removal canceled; configuration unchanged")
		}
	}
	return removeProfile(ctx, *path, name)
}

func removeProfile(ctx context.Context, path, name string) error {
	if err := setup.RemoveProfile(ctx, path, name); err != nil {
		return err
	}
	fmt.Printf("Removed %s and associated listeners; authentication files were not changed.\n", label(name))
	return nil
}
