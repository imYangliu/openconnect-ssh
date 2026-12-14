package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/imyangliu/tunless/internal/browser"
	"github.com/imyangliu/tunless/internal/buildinfo"
	"github.com/imyangliu/tunless/internal/config"
	"github.com/imyangliu/tunless/internal/daemon"
	"github.com/imyangliu/tunless/internal/discovery"
	"github.com/imyangliu/tunless/internal/forward"
	"github.com/imyangliu/tunless/internal/routing"
	"github.com/imyangliu/tunless/internal/service"
	"github.com/imyangliu/tunless/internal/setup"
	"github.com/imyangliu/tunless/internal/vpn"
)

const version = buildinfo.Version

const help = `tunless — native VPN sessions and SSH routing

  tunless --version                              Show version and platform
  tunless setup [GATEWAY]                         Quick setup or interactive wizard
  tunless add GATEWAY [--name NAME] [--listen PORT]   Add another VPN
  tunless config show [NAME] [--json]             Show saved settings without secrets
  tunless config set NAME.listen PORT             Change the saved loopback proxy port
  tunless remove NAME [--yes]                     Remove a VPN and its listeners
  tunless auth-info --server URL                 Discover public authentication methods
` + serviceHelp + `  tunless serve --config FILE                    Run the shared VPN service
  tunless connect NAME                           Activate a VPN using saved authentication
  tunless disconnect NAME                        Pause this VPN without clearing authentication
  tunless reconnect NAME                         Replace this VPN session
  tunless status [--json|--text] [--watch]       Inspect sessions, connections and bytes
  tunless logs [--tail N] [--follow] [--path]     Inspect private lifecycle logs
  tunless profile list|show|add|remove            Manage VPN profiles
  tunless start|restart [--config FILE]           Start or restart the background service
  tunless stop --config FILE                     Stop this service
  tunless login [--via NAME] [--fresh] [--remember] [--browser PATH]       Authenticate or restore a VPN
  tunless tray [--config FILE]                   Launch the optional desktop menu
  tunless logout [--via NAME]                      Close this VPN and forget saved authentication
  tunless proxy-command --config FILE --via NAME HOST PORT
  tunless proxy-command --config FILE --policy NAME HOST PORT
  tunless tcping [--via NAME] [--count 4] [--interval 1s] [--timeout 2s] HOST PORT
  tunless ping [--via NAME] [--count 4] [--interval 1s] [--timeout 2s] IP_OR_DOMAIN
  tunless doctor [--json] [--timeout 10s]         Check config and service state
  tunless doctor --via NAME HOST PORT            Probe a fixed route
  tunless doctor --policy NAME HOST PORT         Explain and probe the live route
  tunless doctor --ssh NAME [TARGET]              Check native SSH and optional target
  tunless doctor --forward NAME                  Check a saved forwarding rule
  tunless forward [--config FILE] NAME...        Run saved TCP forwarding rules
  tunless forward --ssh NAME LISTEN TARGET       Forward through native SSH
  tunless forward --reverse --ssh NAME LISTEN TARGET
  tunless forward --via NAME LISTEN TARGET       Forward directly through a VPN

SOCKS5 and HTTP listeners use the fixed VPN profile in the configuration.
Policies match domain/domain_suffix/CIDR in order; unmatched targets connect directly.
`

func Run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Print(help)
		return nil
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Printf("tunless %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	if args[0] == "status" || args[0] == "logs" || args[0] == "profile" || args[0] == "config" || args[0] == "remove" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		var err error
		switch args[0] {
		case "status":
			err = runStatus(ctx, args[1:])
		case "logs":
			err = logsCommand(ctx, args[1:])
		case "config":
			err = configCommand(ctx, args[1:], os.Stdout)
		case "remove":
			err = removeCommand(ctx, args[1:])
		case "profile":
			err = profileCommand(ctx, args[1:], os.Stdout)
		}
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	var action string
	command := args[0]
	addOnly := command == "add"
	if addOnly {
		command = "setup"
	}
	arguments := args[1:]
	if command == "start" || command == "restart" {
		action, command = command, "service"
	} else if command == "service" {
		if len(arguments) == 0 || arguments[0] == "-h" || arguments[0] == "--help" {
			fmt.Print(serviceHelp)
			return nil
		}
		action, arguments = arguments[0], arguments[1:]
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	configFile := flags.String("config", config.DefaultPath(), "configuration file")
	selectProfile := command == "ping" || command == "tcping" || command == "login" || command == "logout"
	var via, policy, browserPath, server, protocol string
	var remember, fresh, serviceJSON bool
	if command == "service" && action == "status" {
		flags.BoolVar(&serviceJSON, "json", false, "machine-readable status")
	}
	var sshName string
	var reverse bool
	var doctorJSON bool
	var doctorTimeout time.Duration
	var ping pingOptions
	var forwardName string
	var setupOptions setup.Options
	if command == "proxy-command" || command == "login" || command == "logout" || command == "forward" || command == "doctor" || command == "ping" || command == "tcping" {
		description := "fixed VPN profile (or direct)"
		if selectProfile {
			description = "VPN profile (defaults to default_profile or the only configured VPN)"
		}
		flags.StringVar(&via, "via", "", description)
	}
	if command == "ping" || command == "tcping" {
		flags.IntVar(&ping.count, "count", 4, "number of probe attempts (1-65535)")
		flags.DurationVar(&ping.interval, "interval", time.Second, "minimum interval between probe starts (10ms-60s)")
		flags.DurationVar(&ping.timeout, "timeout", 2*time.Second, "per-probe timeout (up to 60s)")
	}
	if command == "doctor" {
		flags.BoolVar(&doctorJSON, "json", false, "print a structured diagnostic report")
		flags.DurationVar(&doctorTimeout, "timeout", 10*time.Second, "overall diagnostic timeout")
		flags.StringVar(&forwardName, "forward", "", "saved forwarding rule to probe")
	}
	if command == "forward" || command == "doctor" {
		flags.StringVar(&sshName, "ssh", "", "native SSH profile from Tunless YAML")
		if command == "forward" {
			flags.BoolVar(&reverse, "reverse", false, "listen on the SSH host and connect the target from Tunless")
		}
	}
	if command == "proxy-command" || command == "doctor" {
		flags.StringVar(&policy, "policy", "", "routing policy")
	}
	if command == "login" || command == "setup" {
		flags.StringVar(&browserPath, "browser", "", "Chrome/Chromium/Edge executable")
	}
	if command == "login" {
		flags.BoolVar(&fresh, "fresh", false, "replace the active session and authenticate without cached state")
		flags.BoolVar(&remember, "remember", false, "retain a private Tunless browser login profile")
	}
	if command == "setup" || command == "auth-info" {
		flags.StringVar(&server, "server", "", "HTTPS VPN gateway")
		flags.StringVar(&protocol, "protocol", "", "explicit anyconnect or atrust when needed")
	}
	var noRemember bool
	if command == "setup" {
		flags.Usage = func() {
			fmt.Fprintf(flags.Output(), "Usage: tunless %s [GATEWAY] [flags]\nExample: tunless %s vpn.example.edu --listen 10808\n", args[0], args[0])
			flags.PrintDefaults()
		}
		flags.StringVar(&setupOptions.Name, "name", "", "VPN profile name")
		flags.StringVar(&setupOptions.AuthType, "auth-type", "", "advertised authentication type")
		flags.StringVar(&setupOptions.LoginDomain, "login-domain", "", "advertised login domain")
		flags.StringVar(&setupOptions.AuthGroup, "auth-group", "", "AnyConnect authentication group")
		flags.StringVar(&setupOptions.Username, "username", "", "VPN username")
		flags.StringVar(&setupOptions.Listen, "listen", "", "mixed proxy port or loopback IP:port")
		flags.StringVar(&setupOptions.PasswordEnv, "password-env", "", "read an initial password from this environment variable")
		flags.BoolVar(&setupOptions.NonInteractive, "non-interactive", false, "require all choices in flags; never approve new certificates")
		flags.BoolVar(&setupOptions.NoStart, "no-start", false, "save configuration without starting a service")
		flags.BoolVar(&setupOptions.SkipLogin, "skip-login", false, "write an unauthenticated draft (requires --no-start)")
		flags.BoolVar(&setupOptions.InstallService, "install-service", false, "install a user login service after authentication")
		flags.BoolVar(&noRemember, "no-remember", false, "discard the dedicated browser profile after setup")
	}
	switch command {
	case "tray", "connect", "disconnect", "reconnect", "serve", "status", "stop", "proxy-command", "login", "logout", "setup", "auth-info", "service", "forward", "doctor", "ping", "tcping":
	default:
		return errors.New("unknown command; run tunless --help")
	}
	parse := flags.Parse
	if command == "setup" {
		parse = func(a []string) error { return parseSettings(flags, a) }
	}
	if err := parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := filepath.Abs(*configFile)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if command == "tray" {
		if flags.NArg() != 0 {
			return errors.New("tray accepts only --config")
		}
		return launchTray(path)
	}
	if command == "auth-info" {
		if server == "" || flags.NArg() != 0 {
			return errors.New("auth-info requires --server URL and no positional arguments")
		}
		result, err := (discovery.Client{}).Discover(ctx, server, protocol)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if command == "setup" {
		setupOptions.Server, setupOptions.Quick, err = setupGateway(flags, server, addOnly)
		if err != nil {
			return err
		}
		setupOptions.AddOnly = addOnly
		setupOptions.ConfigPath, setupOptions.Protocol = path, protocol
		runner := setup.Runner{ReadSecret: readPassword, BrowserFor: func(name string, p config.Profile) vpn.CASCallback {
			return browserHandler(name, p, browserPath, !noRemember)
		}}
		return runner.Run(ctx, setupOptions)
	}
	if command == "service" {
		if flags.NArg() != 0 {
			return errors.New("service takes no positional arguments after its subcommand")
		}
		return runService(ctx, action, path, serviceJSON)
	}
	if command == "doctor" {
		return runDoctor(ctx, path, os.Stdout, doctorOptions{via: via, policy: policy, ssh: sshName, forward: forwardName, json: doctorJSON, timeout: doctorTimeout, args: flags.Args()})
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	if selectProfile {
		var viaSet bool
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "via" {
				viaSet = true
			}
		})
		if viaSet && via == "" {
			return errors.New("--via requires a VPN profile name")
		}
		via, err = c.ResolveVPNProfile(via)
		if err != nil {
			return err
		}
	}
	switch command {
	case "connect", "disconnect", "reconnect":
		if flags.NArg() != 1 {
			return fmt.Errorf("use tunless %s NAME", command)
		}
		name := flags.Arg(0)
		if _, ok := c.Profiles[name]; !ok || name == "direct" {
			return fmt.Errorf("unknown VPN profile %q", name)
		}
		if command != "disconnect" && !service.IsRunning(ctx, c) {
			exe, e := os.Executable()
			if e != nil {
				return e
			}
			if err = service.StartManaged(ctx, exe, path, c); err != nil {
				return err
			}
		}
		if err = daemon.Control(ctx, c, command, name); err != nil {
			return err
		}
		if command == "disconnect" {
			fmt.Printf("%s paused; authentication retained\n", name)
		} else {
			fmt.Printf("%s connected\n", name)
		}
		return nil
	case "tcping":
		ping.via, ping.args = via, flags.Args()
		return runTCPing(ctx, c, ping, os.Stdout)
	case "ping":
		ping.via, ping.args = via, flags.Args()
		return runPing(ctx, c, ping, os.Stdout)
	case "forward":
		rules, err := forwardingRules(c, flags.Args(), sshName, via, reverse)
		if err != nil {
			return err
		}
		return forward.Run(ctx, c, rules, forwardingDialer(c), func(e forward.Event) {
			if e.Err != nil {
				fmt.Fprintf(os.Stderr, "forward %s %s: %v\n", e.Name, e.State, e.Err)
			} else {
				fmt.Fprintf(os.Stderr, "forward %s %s %s\n", e.Name, e.State, e.Address)
			}
		})
	case "login":
		if flags.NArg() != 0 {
			return errors.New("login takes no positional arguments")
		}
		if err := daemon.Login(ctx, c, via, vpn.BootstrapOptions{Fresh: fresh, Browser: browserHandler(via, c.Profiles[via], browserPath, remember), PasswordPrompt: readPassword}); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "VPN authentication complete")
		return nil
	case "logout":
		if flags.NArg() != 0 {
			return errors.New("logout takes no positional arguments")
		}
		if service.IsRunning(ctx, c) {
			err = daemon.Logout(ctx, c, via)
		} else {
			manager := vpn.NewManager(ctx, c.Profiles, vpn.NewNativeSession)
			err = manager.Logout(ctx, via)
			manager.Close()
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "VPN session stopped and saved authentication removed. Remembered browser SSO state is unchanged.")
		return nil
	case "serve":
		if flags.NArg() != 0 {
			return errors.New("serve takes no positional arguments")
		}
		return daemon.Serve(ctx, c, vpn.NewNativeSession, func(map[string]string) { fmt.Fprintln(os.Stderr, "Tunless ready:", c.Socket) })
	case "stop":
		if flags.NArg() != 0 {
			return errors.New(command + " takes no positional arguments")
		}
		conn, reply, err := daemon.RequestControl(ctx, c, daemon.Request{Action: command})
		if err != nil {
			return err
		}
		defer conn.Close()
		return json.NewEncoder(os.Stdout).Encode(reply)
	case "proxy-command":
		if flags.NArg() != 2 {
			return errors.New("proxy-command requires HOST PORT")
		}
		if (via == "") == (policy == "") {
			return errors.New("specify exactly one of --via or --policy")
		}
		return daemon.ProxyCommand(ctx, c, daemon.Request{Action: "connect", Request: routing.Request{Host: flags.Arg(0), Port: flags.Arg(1), Via: via, Policy: policy}}, os.Stdin, os.Stdout)
	}
	return io.EOF
}
func browserHandler(via string, p config.Profile, executable string, remember bool) vpn.CASCallback {
	return func(ctx context.Context, loginURL string) (string, error) {
		fmt.Fprintln(os.Stderr, "Complete authentication in the dedicated browser window.")
		options := browser.Options{Executable: executable}
		if remember {
			key := sha256.Sum256([]byte(via + "\x00" + p.Server + "\x00" + p.LoginDomain))
			options.ProfileDirectory = filepath.Join(filepath.Dir(config.DefaultPath()), "browser", fmt.Sprintf("%x", key[:16]))
		}
		return browser.OpenCAS(ctx, loginURL, options)
	}
}
