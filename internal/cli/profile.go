package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/imyangliu/openconnect-ssh/internal/config"
	"github.com/imyangliu/openconnect-ssh/internal/daemon"
)

func loadConfig(path string) (config.Config, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(absolute)
}

type profileSummary struct {
	ConfigStale     *bool    `json:"config_stale,omitempty"`
	VersionMismatch bool     `json:"version_mismatch,omitempty"`
	Name            string   `json:"name"`
	Protocol        string   `json:"protocol"`
	Gateway         string   `json:"gateway"`
	State           string   `json:"state"`
	Authentication  string   `json:"authentication"`
	Persistent      bool     `json:"persistent"`
	Listeners       []string `json:"listeners"`
}

func summarizeProfiles(c config.Config, r daemon.Reply, name string) []profileSummary {
	out := []profileSummary{}
	for _, key := range sortedKeys(c.Profiles) {
		if name != "" && name != key {
			continue
		}
		p := c.Profiles[key]
		summary := profileSummary{ConfigStale: r.ConfigStale, VersionMismatch: r.VersionMismatch, Name: key, Protocol: p.Protocol, State: r.Profiles[key], Authentication: p.AuthType, Persistent: p.AuthStateFile != "", Listeners: []string{}}
		if summary.State == "" {
			summary.State = "unavailable"
		}
		if summary.Authentication == "" {
			summary.Authentication = "default"
		}
		server := p.Server
		if !strings.Contains(server, "://") {
			server = "https://" + server
		}
		if u, err := url.Parse(server); err == nil {
			summary.Gateway = u.Host
		}
		for _, id := range sortedKeys(c.Listeners) {
			l := c.Listeners[id]
			if l.Via != key {
				continue
			}
			address := r.Listeners[id]
			if address == "" || r.ConfigStale != nil && *r.ConfigStale {
				address = l.Listen
			}
			summary.Listeners = append(summary.Listeners, address)
		}
		out = append(out, summary)
	}
	return out
}

func profileCommand(ctx context.Context, args []string, out io.Writer) error {
	const usage = "use och profile list | show NAME | add NAME [setup flags] | remove NAME --yes"
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, usage)
		return nil
	}
	action := args[0]
	args = args[1:]
	name := ""
	if action != "list" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if action == "add" {
		if name == "" {
			return errors.New(usage)
		}
		for _, arg := range args {
			if strings.SplitN(strings.TrimLeft(arg, "-"), "=", 2)[0] == "name" {
				return errors.New("provide the profile name only once")
			}
		}
		return Run(append([]string{"setup", "--name", name}, args...))
	}
	fs := flag.NewFlagSet("profile "+action, flag.ContinueOnError)
	path := fs.String("config", config.DefaultPath(), "configuration file")
	jsonMode := fs.Bool("json", false, "print JSON")
	yes := fs.Bool("yes", false, "confirm removing the profile and its listeners")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if action != "list" && name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return errors.New(usage)
	}
	if action != "list" && name == "" || action != "list" && action != "show" && action != "remove" {
		return errors.New(usage)
	}
	if action == "remove" {
		if !*yes {
			return errors.New("removal also deletes the associated listener definitions; use --yes to confirm, and logout first if you want to erase saved authentication")
		}
		return removeProfile(ctx, *path, name)
	}
	c, err := loadConfig(*path)
	if err != nil {
		return err
	}
	if name != "" {
		if _, ok := c.Profiles[name]; !ok {
			return fmt.Errorf("unknown VPN profile %q", name)
		}
	}
	status, _ := daemon.Status(ctx, c)
	rows := summarizeProfiles(c, status, name)
	if *jsonMode {
		if name != "" {
			return json.NewEncoder(out).Encode(rows[0])
		}
		return json.NewEncoder(out).Encode(rows)
	}
	writeSyncWarnings(out, status, *path)
	if status.ConfigStale != nil && *status.ConfigStale {
		fmt.Fprintln(out, "Gateway and listeners are saved settings. Status is reported by name by the running service.")
	}
	w := tabwriter.NewWriter(out, 0, 4, 3, ' ', 0)
	fmt.Fprintln(w, "PROFILE\tPROTOCOL\tGATEWAY\tSTATUS\tAUTH\tSAVED STATE ENABLED\tLISTENERS")
	for _, item := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%t\t%s\n", label(item.Name), item.Protocol, label(item.Gateway), item.State, label(item.Authentication), item.Persistent, strings.Join(item.Listeners, ", "))
	}
	return w.Flush()
}
