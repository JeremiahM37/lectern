// Command lectern is the control plane: one binary that serves the API, the
// PWA and the scheduler that drives every dispatched agent.
//
// Usage:
//
//	lectern            run the control plane
//	lectern up         start a private local runtime, register a target/project, open the browser
//	lectern doctor     check tmux/git/agents/auth/TLS/push/hooks and print fixes
//	lectern mcp        speak MCP on stdio against a running control plane
//	lectern relay      run an end-to-end encrypted relay for phones (docs/relay.md)
//	lectern version    print the version
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/JeremiahM37/lectern/v2/cmd/lectern/localruntime"
	"github.com/JeremiahM37/lectern/v2/internal/app"
	"github.com/JeremiahM37/lectern/v2/internal/auth"
	"github.com/JeremiahM37/lectern/v2/internal/config"
	"github.com/JeremiahM37/lectern/v2/internal/helpers"
	"github.com/JeremiahM37/lectern/v2/internal/mcp"
	"github.com/JeremiahM37/lectern/v2/internal/version"
)

// clientVerbs are the subcommands routed through the generic client dispatch:
// explicit LECTERN_API talks straight to it, otherwise the private local
// runtime is started/reused (localCommand). agentQuickVerbs (see
// cmd/lectern/agent_quick.go) shares this exact dispatch.
var clientVerbs = map[string]bool{
	"console": true, "tui": true, "shell": true, "api": true, "agent": true,
	"upload": true, "files": true, "download": true, "post": true, "live": true,
	"expose": true, "skill": true, "clipboard": true, "promote": true, "controls": true, "restore": true, "account": true,
	"browser": true, "computer": true, "plugin": true, "phone": true, "demo": true,
	"remote-control": true, "rc": true, "restart": true,
	"help": true, "--help": true, "-h": true,
}

// reservedVerbs are every other top-level name main.go or localCommand
// (cmd/lectern/local_cli.go) already claims. An agent-quick name landing here
// would be silently shadowed by an existing subcommand — which must always
// win — so a test asserts the sets are disjoint.
var reservedVerbs = map[string]bool{
	"autonomy-overlay": true, "autonomy-overlay-inspect": true,
	"local": true, "up": true, "doctor": true, "serve": true, "attach": true, "split": true, "browse": true,
	"mcp": true, "version": true, "--version": true, "-v": true, "relay": true, "update": true,
	"backup": true, "profile": true,
	// Scribe, Lectern's coding agent (code.go).
	"code": true, "scribe": true,
	// localCommand's own subcommands (cmd/lectern/local_cli.go), a different
	// argument position (after "local") but reserved all the same so
	// `lectern local claude` cannot mean two different things.
	"supervise": true, "status": true, "stop": true,
}

// routesToServer reports whether args name a command that talks to a server
// through the explicit-API-or-local-runtime dispatch below.
func routesToServer(args []string, interactive bool) bool {
	if len(args) == 0 {
		return interactive
	}
	arg := args[0]
	switch {
	case arg == "help" || arg == "--help" || arg == "-h":
		return false
	case arg == "plugin" && len(args) > 1 && (args[1] == "new" || args[1] == "validate"):
		return false
	case arg == "mcp":
		return !hasFlag(args[1:], "--http")
	case arg == "attach" || clientVerbs[arg] || agentQuickVerbs[arg]:
		return true
	case reservedVerbs[arg] || strings.HasPrefix(arg, "-") || arg == "recovery-checkpoint":
		return false
	}
	// An unknown word may be a custom agent (main's default case).
	return true
}

// insecureListen is `lectern serve --insecure-listen` (listen.go).
var insecureListen bool

func main() {
	// A double-click or right-click in a native attachment (native_links.go).
	if len(os.Args) > 1 && os.Args[1] == terminalLinkFlag {
		os.Exit(terminalLinkCommand(os.Args[2:]))
	}
	// The attach bar's "needs you" note (native_status.go).
	if len(os.Args) > 1 && os.Args[1] == attachStatusFlag {
		os.Exit(attachStatusCommand(os.Args[2:]))
	}
	// Scrolling back in a native attachment (native_scrollback.go).
	if len(os.Args) > 1 && os.Args[1] == terminalScrollbackFlag {
		os.Exit(terminalScrollbackCommand(os.Args[2:]))
	}
	// The file pane of a native attachment (native_files.go).
	if len(os.Args) > 1 && os.Args[1] == terminalFilesFlag {
		os.Exit(terminalFilesCommand(os.Args[2:]))
	}
	// A new pane in a native attachment (native_split.go).
	if len(os.Args) > 1 && os.Args[1] == terminalSplitFlag {
		os.Exit(terminalSplitCommand(os.Args[2:]))
	}
	// The PTY host and its tmux-language client (docs/ptyhost.md). Like the
	// helpers below they run on agent machines, before any configuration.
	if len(os.Args) > 1 && os.Args[1] == "pty" {
		os.Exit(ptyCommand(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "ptyhost" {
		os.Exit(ptyhostCommand(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "term-server" {
		os.Exit(termServerCommand(os.Args[2:]))
	}
	// The clipboard bridge's target-side commands (docs/clipboard.md).
	if len(os.Args) > 1 && os.Args[1] == "clipboard" && len(os.Args) > 2 && os.Args[2] != "serve" {
		if code := clipboardCommand(os.Args[2:]); code >= 0 {
			os.Exit(code)
		}
	}
	// A target-side helper (internal/helpers): runs on an agent machine,
	// before any configuration is read, and prints only what it was asked.
	if len(os.Args) > 1 && os.Args[1] == "helper" {
		os.Exit(helpers.Main(os.Args[2:]))
	}
	if len(os.Args) > 1 && (os.Args[1] == "autonomy-overlay" || os.Args[1] == "autonomy-overlay-inspect") {
		os.Exit(autonomyOverlayCommand(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
	}
	// A profile (--profile NAME, --NAME or LECTERN_PROFILE) picks which
	// Lectern the client commands talk to (profile.go). It sets LECTERN_API
	// and the rest before anything below reads them, help and config included.
	if rest, err := useProfile(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
		os.Exit(2)
	} else {
		os.Args = append([]string{os.Args[0]}, rest...)
	}
	// Help never starts a runtime or needs a server (help.go).
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "--local") && os.Args[1] != "--hosted-attach" && os.Args[1] != "relay" {
		if code, handled := helpCommand(os.Args[1:], os.Stdout, os.Stderr); handled {
			os.Exit(code)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "profile" {
		if err := profileCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "lectern profile: "+err.Error())
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	cfg := config.Load()
	if len(os.Args) > 1 && os.Args[1] == "--local-engine" {
		if err := runLocalEngine(cfg, os.Args[2:], log); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--hosted-attach" {
		if err := hostedAttach(cfg, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := backupCommand(cfg, os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "lectern backup: "+err.Error())
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "recovery-checkpoint" {
		if err := recoveryCheckpoint(cfg, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// An agent launched by a hosted server inherits that server's
	// LECTERN_BASE_URL but no LECTERN_API. Its MCP tools and posts belong on
	// the board that launched it, not in a private runtime nobody is watching.
	if len(os.Args) > 1 && (os.Args[1] == "mcp" || os.Args[1] == "post" || os.Args[1] == "live" || os.Args[1] == "expose" ||
		os.Args[1] == "browser" || os.Args[1] == "computer") &&
		strings.TrimSpace(os.Getenv("LECTERN_API")) == "" {
		if hosted := strings.TrimSpace(os.Getenv("LECTERN_BASE_URL")); hosted != "" {
			_ = os.Setenv("LECTERN_API", hosted)
		}
	}
	explicitRemote := strings.TrimSpace(os.Getenv("LECTERN_API")) != ""
	// With no LECTERN_API, a Lectern service on this machine comes before the
	// private local runtime (cmd/lectern/server_choice.go). `lectern local …`
	// never asks.
	if !explicitRemote && routesToServer(os.Args[1:], interactiveTerminal()) {
		explicitRemote = useHostedService(cfg, len(os.Args) > 1 && os.Args[1] == "mcp")
	}
	// Preserve legacy systemd units that explicitly supervise this binary,
	// but a bare invocation from a pipe must never create a server/database.
	if len(os.Args) == 1 && !interactiveTerminal() && os.Getenv("INVOCATION_ID") == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		status, err := localruntime.StatusOf(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(describeLocalStatus(status))
		fmt.Println("Run lectern up to open the browser, or lectern serve to run a server.")
		return
	}
	if len(os.Args) == 1 && interactiveTerminal() {
		var err error
		if explicitRemote {
			err = clientCommand(cfg, "console", nil)
		} else {
			err = localCommand(cfg, nil)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 {
		arg := os.Args[1]
		// clientVerbs and agentQuickVerbs (cmd/lectern/agent_quick.go) share
		// one dispatch: explicit LECTERN_API talks straight to it, otherwise
		// the private local runtime is started/reused. TestDispatch in
		// main_test.go proves this set and reservedVerbs below never collide.
		// `plugin new` and `plugin validate` work on files here and need no
		// server; every other plugin operation goes through the API.
		if arg == "plugin" {
			if handled, err := pluginOffline(os.Args[2:], os.Stdout); handled {
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				return
			}
		}
		if clientVerbs[arg] || agentQuickVerbs[arg] {
			var err error
			if explicitRemote || arg == "help" || arg == "--help" || arg == "-h" {
				err = clientCommand(cfg, arg, os.Args[2:])
			} else {
				err = localCommand(cfg, append([]string{arg}, os.Args[2:]...))
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
		switch arg {
		case "local":
			if err := localCommand(cfg, os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "up":
			if err := upCommand(cfg, os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "update":
			if err := updateCommand(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
				os.Exit(1)
			}
			return
		case "doctor":
			if err := doctorCommand(cfg, os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "serve":
			insecure, help, err := serveArgs(os.Args[2:])
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			if help {
				printCommandHelp(os.Stdout, "serve")
				return
			}
			insecureListen = insecure
		case "browse":
			// The file pane in a terminal window of its own (native_files.go).
			if err := filesCommand(cfg, os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
				os.Exit(1)
			}
			return
		case "split":
			// A shell beside an attached session, from the terminal's own split
			// (native_split.go).
			if err := splitCommand(cfg, os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
				os.Exit(1)
			}
			return
		case "attach":
			if explicitRemote {
				if err := attach(cfg, os.Args[2:]); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
			} else if err := localCommand(cfg, append([]string{"attach"}, os.Args[2:]...)); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "mcp":
			if hasFlag(os.Args[2:], "--http") {
				if err := mcpHTTPCommand(cfg); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				return
			}
			if !explicitRemote {
				if err := localMCPCommand(cfg); err != nil {
					os.Exit(1)
				}
				return
			}
			// stdio belongs to the protocol here — logs would corrupt the stream
			api := env("LECTERN_API", "http://127.0.0.1:"+strconv.Itoa(cfg.Port))
			if err := mcp.New(api, cfg.AuthToken).Serve(os.Stdin, os.Stdout); err != nil {
				os.Exit(1)
			}
			return
		case "relay":
			out := io.Writer(os.Stderr)
			if wantsHelp(os.Args[2:]) {
				out = os.Stdout
			}
			if err := relayCommand(os.Args[2:], out); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "code", "scribe":
			os.Exit(codeCommand(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "version", "--version", "-v":
			fmt.Println(version.Version)
			return
		default:
			// Not a subcommand this binary knows about at compile time — it
			// might be a custom agent registered in Settings → Agents beyond
			// the built-ins already in agentQuickVerbs (claude/codex/gemini,
			// handled above at zero extra cost). Hand it to the same
			// client/local dispatch every other verb uses; clientCommandAt's
			// own default case checks it against the live registry and turns
			// a genuine typo into "unknown command" from there — one network
			// round trip, paid only for a name this switch did not already
			// recognise.
			var dispatchErr error
			if explicitRemote {
				dispatchErr = clientCommand(cfg, arg, os.Args[2:])
			} else {
				dispatchErr = localCommand(cfg, append([]string{arg}, os.Args[2:]...))
			}
			if dispatchErr != nil {
				fmt.Fprintln(os.Stderr, dispatchErr)
				os.Exit(2)
			}
			return
		}
	}

	if err := resolveListen(cfg, insecureListen); err != nil {
		fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
		os.Exit(2)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "lectern: "+err.Error())
		os.Exit(1)
	}
	a, err := app.New(cfg, log)
	if err != nil {
		log.Error("startup failed", "err", err)
		os.Exit(1)
	}
	defer a.Close()

	// Update and restart from the UI (server_update.go).
	restart := make(chan bool, 1)
	selfUpdater, updaterErr := newServerUpdater()
	if updaterErr == nil {
		a.Server.Updater = selfUpdater
		a.Server.Restart = func(restartSessions bool) {
			select {
			case restart <- restartSessions:
			default:
			}
		}
	}
	if os.Getenv(restartSessionsEnv) == "1" {
		_ = os.Unsetenv(restartSessionsEnv)
		log.Info("started by an update; restarting every session with its own conversation shortly")
		a.Server.RestartSessionsAfterUpdate(8 * time.Second)
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	srv := &http.Server{
		Addr:    addr,
		Handler: a.Handler(),
		// no WriteTimeout: SSE streams are open-ended by design and any deadline
		// here silently truncates a live timeline
		ReadHeaderTimeout: 15 * time.Second,
	}

	if aliased := config.LegacyEnvAliased(); len(aliased) > 0 {
		log.Info("reading settings under their old names; rename them to LECTERN_*",
			"legacy", aliased)
	}
	log.Info("lectern listening", "addr", addr, "db", cfg.DBPath, "version", version.Version,
		"mock", cfg.Mock, "auth_mode", a.Server.Auth.Mode)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	tlsSrv := startTLSListener(cfg, a, log)
	a.StartRelay()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	restarting, restartSessions := false, false
	select {
	case <-stop:
	case restartSessions = <-restart:
		restarting = true
	}
	log.Info("shutting down", "restart", restarting)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if tlsSrv != nil {
		_ = tlsSrv.Shutdown(ctx)
	}
	a.Server.DrainStreams()
	_ = srv.Shutdown(ctx)
	if restarting {
		a.Close()
		restartInPlace(selfUpdater.u.exe, restartSessions, log)
	}
}

// startTLSListener brings up the tailnet-bound HTTPS listener (see
// auth.Resolver.TLSListenerConfig): LECTERN_TLS=tailscale, or LECTERN_TLS_PORT
// set while the resolved auth mode is already tailscale. A phone then gets a
// secure context — install, service worker, push — straight from Lectern,
// with no `tailscale serve` in front of it. Returns nil when TLS isn't
// enabled or couldn't be started; plain HTTP on cfg.Port keeps working
// either way.
func startTLSListener(cfg *config.Config, a *app.App, log *slog.Logger) *http.Server {
	wantTLS := cfg.TLS == "tailscale" || a.Server.Auth.Mode == auth.ModeTailscale
	if !wantTLS || cfg.TLSPort <= 0 {
		if cfg.TLS == "tailscale" && cfg.TLSPort <= 0 {
			log.Warn("LECTERN_TLS=tailscale set with no LECTERN_TLS_PORT; the tailnet HTTPS listener is off")
		}
		log.Info("tailnet TLS listener: off", "reason", tlsOffReason(cfg, a))
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tlsCfg, err := a.Server.Auth.TLSListenerConfig(ctx, cfg.TLSPort)
	if err != nil {
		log.Warn("tailnet TLS listener: could not resolve tailnet addresses/cert; staying HTTP-only",
			"err", err)
		return nil
	}
	tlsSrv := &http.Server{Handler: a.Handler(), TLSConfig: tlsCfg.TLS, ReadHeaderTimeout: 15 * time.Second}
	// Dev server views answer https with the same certificate, so the
	// Browser pane can frame them from this secure origin.
	a.Server.TLS = tlsCfg.TLS
	started := 0
	for _, listenAddr := range tlsCfg.Addrs {
		ln, err := tls.Listen("tcp", listenAddr, tlsCfg.TLS)
		if err != nil {
			log.Warn("tailnet TLS listener: could not bind", "addr", listenAddr, "err", err)
			continue
		}
		started++
		a.Server.PhoneURL = "https://" + tlsCfg.DNSName + ":" + strconv.Itoa(cfg.TLSPort)
		log.Info("lectern tailnet TLS listener", "addr", listenAddr)
		go func(ln net.Listener) {
			if err := tlsSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Error("tailnet TLS listener failed", "addr", ln.Addr().String(), "err", err)
			}
		}(ln)
	}
	if started == 0 {
		return nil
	}
	return tlsSrv
}

func tlsOffReason(cfg *config.Config, a *app.App) string {
	if cfg.TLSPort <= 0 {
		return "LECTERN_TLS_PORT is not set"
	}
	return fmt.Sprintf("auth mode is %s, not tailscale, and LECTERN_TLS is not \"tailscale\"", a.Server.Auth.Mode)
}

func runLocalEngine(cfg *config.Config, args []string, log *slog.Logger) error {
	values := map[string]string{}
	for len(args) > 0 {
		if len(args) < 2 {
			return errors.New("usage: --local-engine --local-state-dir DIR --local-token-fd FD --local-lock-fd FD")
		}
		key, value := args[0], args[1]
		if key != "--local-state-dir" && key != "--local-token-fd" && key != "--local-lock-fd" {
			return fmt.Errorf("unknown local engine option %q", key)
		}
		values[key] = value
		args = args[2:]
	}
	fd, err := strconv.Atoi(values["--local-lock-fd"])
	tokenFD, tokenErr := strconv.Atoi(values["--local-token-fd"])
	if err != nil || fd < 3 || tokenErr != nil || tokenFD < 3 || values["--local-state-dir"] == "" {
		return errors.New("usage: --local-engine --local-state-dir DIR --local-token-fd FD --local-lock-fd FD")
	}
	tokenFile := os.NewFile(uintptr(tokenFD), "lectern-local-token")
	if tokenFile == nil {
		return errors.New("local engine token pipe is unavailable")
	}
	tokenBytes, err := io.ReadAll(io.LimitReader(tokenFile, 1024))
	_ = tokenFile.Close()
	if err != nil {
		return fmt.Errorf("read local runtime token: %w", err)
	}
	token := strings.TrimSpace(string(tokenBytes))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return errors.New("local engine token is invalid")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return localruntime.Engine(ctx, cfg, values["--local-state-dir"], token, fd, log)
}

// env reads an environment variable with a fallback.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
