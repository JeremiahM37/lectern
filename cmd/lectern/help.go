package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// commandDoc is one command's help: `lectern help NAME` and `lectern NAME
// --help` print it, and `lectern help` lists every one by group.
type commandDoc struct {
	Name     string   // "up", or "local stop" for a subcommand
	Aliases  []string // other names that print the same help
	Group    string   // "" keeps it out of the overview (a subcommand)
	Synopsis string   // the overview's left column
	Summary  string   // the overview's right column, and the help's first line
	Usage    []string
	About    string
	Examples []string
}

const (
	groupStart    = "Getting started"
	groupSessions = "Sessions"
	groupProjects = "Projects & machines"
	groupAdvanced = "Advanced"
)

var helpGroups = []string{groupStart, groupSessions, groupProjects, groupAdvanced}

var commandDocs = []commandDoc{
	{
		Name: "up", Group: groupStart, Synopsis: "up",
		Summary: "Start Lectern on this computer and open it in your browser",
		Usage:   []string{"lectern up [--no-browser] [--service]"},
		About: `Starts your private Lectern (or reuses the one already running), adds the
current folder as a project when it is a git repository, and opens your
browser on "Start an agent", already signed in. Run it again any time: it
picks up agents you have installed since, and signs in another browser.

  --no-browser   Print the sign-in link instead of opening a browser (over SSH)
  --service      Also start Lectern when you log in: a systemd user unit on
                 Linux, a launchd agent on macOS, and on Windows an entry in
                 your account's startup list (the HKCU ...\CurrentVersion\Run
                 registry key; no administrator rights needed)`,
		Examples: []string{"cd ~/myapp && lectern up", "lectern up --no-browser"},
	},
	{
		Name: "claude", Aliases: []string{"codex", "gemini"}, Group: groupStart, Synopsis: "claude | codex | gemini",
		Summary: "Start an agent in this folder and talk to it right here",
		Usage:   []string{"lectern claude [--new | --attach] [--model NAME] [--resume] [--remote-control | --no-remote-control]", "lectern codex  [--new | --attach] [--model NAME] [--resume]"},
		About: `Starts a session for this folder (or reuses the one already running) and
connects this terminal to it. A git folder becomes a project the first time.
The session keeps running when you leave; it is on the web page and your
phone too. Leave with Ctrl+] d, come back with the same command.

  --new          Always start a new session
  --attach       Only reuse a running one (fails if there is none)
  --model NAME   Pick the model, for example opus or sonnet
  --resume       Continue the agent's last conversation in this folder
  --remote-control  claude only: also open it in claude.ai/code and the
                 Claude app (Remote Control); turns it on for a reused one.
                 New claude sessions get it anyway unless the default is off
                 (lectern remote-control --default off)
  --no-remote-control  Start this one without it

Any agent added under Settings → Agents works the same way: lectern NAME.`,
		Examples: []string{"cd ~/myapp && lectern claude", "lectern codex --resume", "lectern claude --model opus --new"},
	},
	{
		Name: "demo", Group: groupStart, Synopsis: "demo",
		Summary: "Try Lectern with a demo agent that needs nothing installed",
		Usage:   []string{"lectern demo [--new]"},
		About: `Starts a stand-in agent in a throwaway folder and connects this terminal to
it — the same demo as "Try a demo agent" on the web page. It uses no AI:
type a message and it writes it to a file, asking you first, so you can try
approvals (Ctrl+] y allows), leaving and coming back, and reviewing a change.

  --new   Start another demo instead of going back to the running one`,
		Examples: []string{"lectern demo"},
	},
	{
		Name: "code", Aliases: []string{"scribe"}, Group: groupStart, Synopsis: "code [PROMPT]",
		Summary: "Lectern's own coding agent, in this terminal",
		Usage: []string{
			"lectern code [PROMPT] [--model P/M] [--mode MODE] [--cwd DIR]     the full-screen terminal UI",
			"lectern code [--resume [ID] | --continue]                         reopen a session (no ID: pick one)",
			"lectern code -p PROMPT [flags]                                    one prompt, answer on stdout",
			"lectern code --chat [flags]                                       line-based chat on stdin",
			"lectern code --list-providers | --list-models [PROVIDER] | --set-key PROVIDER KEY",
		},
		About: `Scribe edits code, runs commands and answers questions about a folder, with
the model you choose. The terminal UI runs when you give no headless flag and
stdin is a terminal. Piped stdin runs headless, reading the prompt from it.

Terminal UI:
  -m, --model P/M       model for this session, e.g. anthropic/claude-sonnet-5-5
  --mode MODE           default, architect, socratic, challenge, plan or auto
  --cwd DIR             project folder (default: the current folder)
  --preset NAME         apply a config preset for this session
  --plugin NAME         apply a preset for this run only; nothing is written to
                        config (repeatable; SCRIBE_PRESETS=a,b does the same)
  --verbose-presets     print what each applied preset changes
  --presets             list the presets for this folder and exit
  -s, --session, --resume [ID]
                        reopen a session by id prefix; with no ID, pick one
  -c, --continue        reopen the newest session in this folder
  --demo                the TUI with a stand-in model, to try it without a key
  --wizard              open the setup wizard (providers, keys, model, icons)
  --telegram            turn on the Telegram surface: approvals and questions go to
                        paired chats, and their messages go to this tab. Needs
                        SCRIBE_TELEGRAM_TOKEN. Pair from the TUI with /remote pair

Headless (any of these switches it on):
  -p, --print, --headless PROMPT
                        run one prompt; the prompt may also come from stdin
  --json                one JSON object with the answer, steps, tokens, cost
                        and tool calls (chat: one object per turn)
  --events              JSONL events: start, text, tool-call, tool-result,
                        step, retry, warning, error, done (chat adds ready,
                        turn-done, chat-done; --save-session adds session-saved)
  --chat                many turns, one line each from stdin; end with EOF;
                        a line ending in \ continues onto the next line
  -q, --quiet           no progress on stderr
  --max-steps N         stop after N model steps (exit 1)
  --timeout T           abort after T: milliseconds (600000) or a duration (10m)
                        (exit 2; in chat it aborts each turn instead)
  --system TEXT         extra instructions for this run only
  --plugin NAME         apply a preset for this run only (repeatable)
  --verbose-presets     print what each applied preset changes
  --include FILE        put FILE in the prompt first, as [FILE] (repeatable;
                        a missing file is skipped with a warning)
  --diff                list the files this run edited (text mode)
  --no-repomap          skip the code map (same as SCRIBE_NO_REPOMAP=1)
  --save-session        keep the session so --resume can continue it
  -s, --session ID      continue a saved session (also --resume ID)
  --render, --no-render render the final Markdown (default: on for a terminal)
  -v, --version         print the version and exit

Providers and models:
  --list-providers      each provider with its key status and default model
  --list-models [P]     the models of provider P as provider/model
  --set-key P KEY       store an API key for P (an environment variable wins)

Exit codes: 0 done, 1 error or max steps, 2 timeout, 130 interrupted. Ctrl+C
during a headless turn aborts that turn; a second Ctrl+C ends the run.
Headless approvals: shell commands, edits outside the project and other
risky actions are denied unless --mode auto is set.`,
		Examples: []string{
			"cd ~/myapp && lectern code",
			`lectern code -p "why does TestParse fail?" --json`,
			"git diff | lectern code -p 'review this change' --quiet",
			`lectern code --chat --save-session`,
			"lectern code --events --max-steps 20 -p 'fix the failing test'",
			"lectern code --resume 3f2a --model openai/gpt-5.4",
			"lectern code --list-models anthropic",
			"lectern code --set-key anthropic sk-ant-...",
		},
	},
	{
		Name: "doctor", Group: groupStart, Synopsis: "doctor",
		Summary: "Check this computer and say how to fix anything missing",
		Usage:   []string{"lectern doctor"},
		About: `Checks Git and installed agents, optional tools (tmux and Python 3),
the built-in web terminal and push alerts, which server
your commands talk to, and whether agents can reach it to report status and
ask for approval. Every problem comes with the command that fixes it.

Exits 0 when Lectern can run an agent here, and 1 when something required is
missing or broken. Optional things never fail it.`,
		Examples: []string{"lectern doctor"},
	},
	{
		Name: "phone", Group: groupStart, Synopsis: "phone",
		Summary: "Connect your phone to this Lectern, with a QR code to pair it",
		Usage:   []string{"lectern phone [--no-qr]", "lectern phone --off"},
		About: `Prints a QR code that pairs your phone with this Lectern (the same sessions
you already have). Scan it with the phone's camera: the link pairs the phone
once and works for 5 minutes.

When Lectern already has an address a phone can reach (your tailnet, or a
server's network address) that one is used. Your private Lectern, which
otherwise only answers this computer, is made reachable on this computer's
Wi-Fi address instead. Only paired devices can use it from the network, but
the connection is not encrypted, so use it on a network you trust. It stops
when the private Lectern stops, or with --off.

Away from home, use Tailscale (install it on this computer and the phone) or
a relay (lectern relay, see docs/relay.md) instead.

  --off     Stop listening on the Wi-Fi address
  --no-qr   Print only the link`,
		Examples: []string{"lectern phone", "lectern phone --off"},
	},
	{
		Name: "update", Group: groupStart, Synopsis: "update",
		Summary: "Update this lectern to the latest release",
		Usage:   []string{"lectern update [--check] [--version vX.Y.Z]"},
		About: `Downloads the release for this computer from GitHub, checks it against the
release's published checksums, and replaces this program. A running local
Lectern keeps running its old version until you restart it
(lectern local stop, then lectern up).

  --check            Only say whether a newer release exists
  --version vX.Y.Z   Install that release instead of the latest

Installed with Homebrew, a .deb/.rpm or Scoop? Update with that tool instead;
lectern update says which.`,
		Examples: []string{"lectern update", "lectern update --check"},
	},
	{
		Name: "help", Aliases: []string{"--help", "-h"}, Group: groupStart, Synopsis: "help [COMMAND]",
		Summary:  "Show help for a command",
		Usage:    []string{"lectern help [COMMAND]", "lectern COMMAND --help"},
		Examples: []string{"lectern help", "lectern help restore"},
	},
	{
		Name: "console", Aliases: []string{"tui"}, Group: groupSessions, Synopsis: "(no command)",
		Summary: "Open the terminal dashboard: every session, live",
		Usage:   []string{"lectern", "lectern console [--plain]"},
		About: `The dashboard lists every session with a live preview. Enter connects to
one; ? shows every key. --plain gives a line-by-line menu instead, for
screen readers and pipes.`,
		Examples: []string{"lectern", "lectern console --plain"},
	},
	{
		Name: "attach", Group: groupSessions, Synopsis: "attach KIND ID",
		Summary:  "Connect this terminal to a session",
		Usage:    []string{"lectern attach session ID", "lectern attach attempt ID"},
		About:    "Leave with Ctrl+] d; the session keeps running. Press Ctrl+] to see the other keys; Ctrl+] m opens Lectern's menu while connected.",
		Examples: []string{"lectern attach session 4"},
	},
	{
		Name: "restore", Group: groupSessions, Synopsis: "restore [QUERY|ID]",
		Summary: "Reopen a closed or interrupted session",
		Usage:   []string{"lectern restore [QUERY|ID] [--last] [--agent NAME] [--model M] [--profile ID] [--all] [--no-attach]"},
		About: `With nothing else, lists what can be restored, newest first. A word
restores the one closed session that matches it; a number restores that
session. When Lectern cannot tell which saved conversation to continue, it
shows them so you can pick one. --agent continues it in another agent,
primed with its last handoff or the end of its conversation.`,
		Examples: []string{"lectern restore", "lectern restore --last", "lectern restore parser", "lectern restore 42 --agent codex"},
	},
	{
		Name: "shell", Group: groupSessions, Synopsis: "shell [MACHINE]",
		Summary:  "Open a plain shell that keeps running, on a machine",
		Usage:    []string{"lectern shell [MACHINE]"},
		Examples: []string{"lectern shell", "lectern shell buildbox"},
	},
	{
		Name: "split", Group: groupSessions, Synopsis: "split",
		Summary:  "Open a shell beside the session you are connected to",
		Usage:    []string{"lectern split [--session current|ID|KIND/ID] [--dir agent|workdir] [--pick]"},
		About:    "Opens on the session's machine, in the agent's current folder (--dir workdir: the session's own folder).",
		Examples: []string{"lectern split", "lectern split --session 4 --dir workdir"},
	},
	{
		Name: "browse", Group: groupSessions, Synopsis: "browse",
		Summary:  "Browse the files of the session you are connected to",
		Usage:    []string{"lectern browse [--session current|ID|KIND/ID] [--pick]"},
		About:    "A file tree with git state, changed files, find and preview, for a terminal split or a window of its own. Inside an attachment, Ctrl+] f opens the same pane beside the agent.",
		Examples: []string{"lectern browse", "lectern browse --session 4"},
	},
	{
		Name: "controls", Group: groupSessions, Synopsis: "controls [KIND ID]",
		Summary:  "Lectern's session menu, without a new terminal",
		Usage:    []string{"lectern controls [KIND ID] [--popup] [--action upload]"},
		Examples: []string{"lectern controls session 4"},
	},
	{
		Name: "clipboard", Group: groupSessions, Synopsis: "clipboard serve",
		Summary: "Share this computer's clipboard with a server's agents",
		Usage: []string{
			"lectern clipboard serve [--session ID] [--text]   Offer this computer's clipboard (for a plain ssh session)",
			"lectern claude / lectern attach                    do this automatically while attached",
		},
		About: `Agents run on the Lectern host, which has no screen: their Ctrl+V finds nothing.
While you are attached, this computer answers their clipboard reads and copies
screenshots to the session's machine as you take them. Text is only copied with
--text (or LECTERN_CLIPBOARD_MIRROR_TEXT=1). See docs/clipboard.md.`,
		Examples: []string{"lectern clipboard serve --session 12"},
	},
	{
		Name: "promote", Group: groupSessions, Synopsis: "promote SESSION-ID",
		Summary:  "Attach a running conversation to a project",
		Usage:    []string{"lectern promote SESSION-ID"},
		Examples: []string{"lectern promote 12"},
	},
	{
		Name: "local", Group: groupProjects, Synopsis: "local status | stop",
		Summary: "See or stop your private Lectern on this computer",
		Usage: []string{
			"lectern local status [--json]   Is it running, where, which version",
			"lectern local stop              Stop it (refused while tasks are running;",
			"                                sessions keep running and are picked up again)",
			"lectern local [COMMAND ...]     Run a command against it even when a",
			"                                Lectern service also runs on this computer",
		},
		About: `Your private Lectern starts by itself the first time a command needs it,
on a free port on 127.0.0.1 that only you can use. Its data lives in
~/.local/state/lectern/local.`,
		Examples: []string{"lectern local status", "lectern local stop && lectern up", "lectern local claude"},
	},
	{Name: "local status", Summary: "Is your private Lectern running, where, which version", Usage: []string{"lectern local status [--json]"}},
	{Name: "local stop", Summary: "Stop your private Lectern", Usage: []string{"lectern local stop"},
		About: "Refused while tasks are running. Sessions keep running and are picked up again at the next start."},
	{
		Name: "remote-control", Aliases: []string{"rc"}, Group: groupStart, Synopsis: "remote-control --all",
		Summary: "Open every claude session in the Claude app and claude.ai/code",
		Usage:   []string{"lectern remote-control --all", "lectern remote-control --default on|off", "lectern remote-control --status"},
		About: `New claude sessions open in the Claude app (Remote Control) unless
--default off. --all turns it on in every running claude session that can use
it: a busy one is turned on as soon as it waits for you, and one that cannot
(another agent, an API key, a sandbox) is listed with the reason. The first
time in a running session Claude Code asks once, per login, before it agrees;
answer it in that session's terminal (/remote-control) and run --all again.`,
		Examples: []string{"lectern remote-control --all"},
	},
	{
		Name: "restart", Group: groupStart, Synopsis: "restart --all",
		Summary: "Restart every session, each resuming its own conversation",
		Usage:   []string{"lectern restart --all [--dry-run] [--no-wait]"},
		About: `Stops each session's agent and starts it again in the same session, resuming
the same conversation with the same name, project, worktree and settings.
claude sessions come back with Remote Control on when they can use it. Idle
sessions restart one at a time; one that is working, asking a question or
has text typed at its prompt waits until it is idle, and is never stopped
mid-turn. Shells, and sessions whose conversation cannot be resumed, are
skipped with the reason. --dry-run only says what would happen.`,
		Examples: []string{"lectern restart --all --dry-run", "lectern restart --all"},
	},
	{
		Name: "backup", Group: groupProjects, Synopsis: "backup [setup|export|list|restore]",
		Summary: "Back up everything to a private GitHub repository, and restore it",
		Usage: []string{
			"lectern backup setup OWNER/REPO [--every HOURS] [--keep N]",
			"lectern backup",
			"lectern backup export FILE",
			"lectern backup list",
			"lectern backup restore [latest|TAG|FILE] [--repo OWNER/REPO] [--force]",
		},
		About: `A backup holds everything this server knows: the database (sessions,
tasks, projects, workflows, approvals, settings), posted media, ~/.lectern
(plugins, hooks, Scribe chats), the Claude and Codex chat transcripts of every
session, local and on SSH machines, and the server's LECTERN_* settings.

It is encrypted with a passphrase (age, scrypt) before it leaves this machine,
then uploaded as a release of a private GitHub repository; old ones beyond
--keep are deleted. Each backup is opened and read through before it is
uploaded. setup creates the repository (private) and prints a new passphrase
once: keep it in your password manager, since nothing can open the backups
without it. The server then backs up on its own every --every hours; Settings
→ Backups shows how the last one went.

On a new machine: install Lectern, run gh auth login, then
lectern backup restore --repo OWNER/REPO with the server stopped. The current
database, if any, is moved aside, and files already present are kept unless
you pass --force. Any backup also opens without Lectern:
age -d FILE | tar -xz.

GitHub sign-in comes from LECTERN_BACKUP_GITHUB_TOKEN, GH_TOKEN, GITHUB_TOKEN
or the GitHub CLI. LECTERN_BACKUP_REPO and LECTERN_BACKUP_PASSPHRASE override
the saved settings.`,
		Examples: []string{
			"lectern backup setup me/lectern-backups",
			"lectern backup",
			"lectern backup restore --repo me/lectern-backups",
		},
	},
	{
		Name: "serve", Group: groupProjects, Synopsis: "serve",
		Summary: "Run Lectern as a server for other devices",
		Usage:   []string{"lectern serve [--insecure-listen]"},
		About: `Runs the control plane on LECTERN_PORT (default 9110). With no sign-in
configured it only listens on 127.0.0.1. To reach it from other devices, set
up a sign-in first: Tailscale identity (automatic when Tailscale is running)
or LECTERN_AUTH_TOKEN. It refuses to listen on the network without one unless
you pass --insecure-listen (LECTERN_INSECURE_LISTEN=1), for when something in
front of it already checks who is asking.

For just this computer, lectern up is simpler.`,
		Examples: []string{"lectern serve", "LECTERN_AUTH_TOKEN=$(openssl rand -hex 32) LECTERN_HOST=0.0.0.0 lectern serve", "LECTERN_MOCK=1 lectern serve"},
	},
	{
		Name: "files", Group: groupProjects, Synopsis: "files | upload | download",
		Summary:  "Browse, add or fetch files on an agent's machine",
		Usage:    []string{"lectern files KIND ID [PATH]", "lectern upload KIND ID FILE", "lectern download KIND ID REMOTE LOCAL"},
		About:    "KIND is session, attempt or project (upload also takes task). upload adds a file to the agent's context.",
		Examples: []string{"lectern files session 4", "lectern upload session 4 ./requirements.pdf", "lectern download session 4 out/report.html ./report.html"},
	},
	{Name: "upload", Summary: "Add a local file to an agent's context", Usage: []string{"lectern upload KIND ID FILE"}, Examples: []string{"lectern upload session 4 ./spec.pdf"}},
	{Name: "download", Summary: "Copy a file from an agent's machine", Usage: []string{"lectern download KIND ID REMOTE LOCAL"}, Examples: []string{"lectern download session 4 out/report.html ./report.html"}},
	{
		Name: "agent", Group: groupProjects, Synopsis: "agent list | save",
		Summary:  "List the agents Lectern can start, or replace your custom ones",
		Usage:    []string{"lectern agent list", "lectern agent save JSON|@FILE|-"},
		Examples: []string{"lectern agent list", "lectern agent save @agents.json"},
	},
	{
		Name: "account", Group: groupProjects, Synopsis: "account",
		Summary:  "Agent logins that Lectern can switch between at a usage limit",
		Usage:    []string{"lectern account list", "lectern account add AGENT LABEL [--machine NAME] [--dir PATH]", "lectern account login ID", "lectern account remove ID"},
		Examples: []string{"lectern account add claude work"},
	},
	{
		Name: "profile", Group: groupProjects, Synopsis: "profile list | add | remove",
		Summary: "Save other Lectern servers by name, then open one with lectern --NAME",
		Usage: []string{
			"lectern profile list",
			"lectern profile add NAME --api URL [--attach-host SSH_ALIAS] [--proxy URL] [--token-file PATH] [--env KEY=VALUE] [--unset KEY]",
			"lectern profile remove NAME",
			"lectern --NAME [COMMAND]   (or lectern --profile NAME [COMMAND], or LECTERN_PROFILE=NAME)",
		},
		About: `A profile is a Lectern server you use often: home, work, a team server.
"lectern --NAME" opens its dashboard, and "lectern --NAME COMMAND" runs any
client command against it (attach, api, restore, doctor, ...). Plain
"lectern" keeps using the server it always did.

A profile sets LECTERN_API, LECTERN_AUTH_TOKEN and LECTERN_ATTACH_HOST for
that one command. A setting it leaves out is cleared, never inherited, so
one server's token or SSH alias does not reach another.

  --api URL            The server's address, for example http://homeserver:9110
  --attach-host ALIAS  The SSH alias attach uses for sessions on that server
  --proxy URL          Reach the server through this proxy (http, https,
                       socks5), for example a second tailnet's SOCKS5 port
  --token-file PATH    Read the server's token from this file
  --env KEY=VALUE      Set another variable for that server's commands
  --unset KEY          Clear one, for example a setting meant for another server

Profiles are saved in profiles.json in Lectern's config folder (LECTERN_PROFILES
names another file). "lectern profile list" shows where.`,
		Examples: []string{
			"lectern profile add home --api http://homeserver:9110 --attach-host homeserver",
			"lectern --home",
			"lectern --home attach session 12",
			"lectern profile add lab --api http://100.64.0.7:9110 --proxy socks5://127.0.0.1:1055",
		},
	},
	{
		Name: "api", Group: groupAdvanced, Synopsis: "api METHOD PATH",
		Summary:  "Call Lectern's HTTP API",
		Usage:    []string{"lectern api METHOD /path [JSON|@FILE|-]"},
		About:    "Paths can leave out /api. JSON goes to stdout, errors to stderr.",
		Examples: []string{"lectern api GET /sessions", `lectern api POST /sessions/4/send '{"text":"Run the tests"}'`, `lectern api PATCH /routines/3 '{"enabled":false}'`},
	},
	{
		Name: "post", Group: groupAdvanced, Synopsis: "post FILE|URL",
		Summary:  "Show a recording, file or link in the Media feed",
		Usage:    []string{"lectern post FILE|URL [--title T] [--note N] [--session ID]"},
		Examples: []string{`lectern post ./demo.mp4 --title "Checkout flow passing"`, "lectern post http://127.0.0.1:5173 --title \"Dev server\""},
	},
	{
		Name: "live", Group: groupAdvanced, Synopsis: "live | expose",
		Summary:  "Watch a desktop, or reach a machine's port from your browser",
		Usage:    []string{"lectern live [URL] [--title T] [--machine NAME] [--session ID]", "lectern live list | lectern live stop ID", "lectern expose PORT [--title T] [--machine NAME] [--session ID]"},
		Examples: []string{`lectern live http://127.0.0.1:18080 --title "Watching the replay"`, `lectern expose 5173 --title "Dev server"`},
	},
	{Name: "expose", Summary: "Reach a machine's localhost:PORT from your own browser", Usage: []string{"lectern expose PORT [--title T] [--machine NAME] [--session ID]"}, Examples: []string{"lectern expose 5173"}},
	{
		Name: "browser", Group: groupAdvanced, Synopsis: "browser ACTION",
		Summary:  "Drive this session's browser (for agents)",
		Usage:    []string{strings.TrimPrefix(browserUsage, "usage: ")},
		Examples: []string{"lectern browser open http://127.0.0.1:5173", "lectern browser snapshot"},
	},
	{
		Name: "computer", Group: groupAdvanced, Synopsis: "computer ACTION",
		Summary: "Operate this session's live desktop, when allowed (for agents)",
		Usage:   []string{strings.TrimPrefix(computerUsage, "usage: ")},
	},
	{
		Name: "skill", Group: groupAdvanced, Synopsis: "skill",
		Summary: "Attach skills to a project's agents",
		Usage:   []string{"lectern skill list PROJECT [--agent AGENT]", "lectern skill attached PROJECT [--agent AGENT]", "lectern skill attach PROJECT SKILL_ID [--agent AGENT]", "lectern skill detach PROJECT ATTACHMENT_ID"},
	},
	{
		Name: "plugin", Group: groupAdvanced, Synopsis: "plugin",
		Summary:  "Find, install and manage plugins",
		Usage:    strings.Split(strings.TrimPrefix(pluginUsage, "usage:\n  "), "\n  "),
		About:    "See docs/plugins.md.",
		Examples: []string{"lectern plugin search", "lectern plugin new my-plugin"},
	},
	{
		Name: "mcp", Group: groupAdvanced, Synopsis: "mcp [--http]",
		Summary:  "Give an AI assistant Lectern's tools (MCP)",
		Usage:    []string{"lectern mcp          MCP on standard input/output", "lectern mcp --http   The same tools for claude.ai or ChatGPT, over OAuth"},
		Examples: []string{"claude mcp add lectern -- lectern mcp"},
	},
	{
		Name: "relay", Group: groupAdvanced, Synopsis: "relay",
		Summary: "Run an end-to-end encrypted relay for phones",
		Usage:   []string{"lectern relay [--listen ADDR] [flags]"},
		About:   "Needs LECTERN_RELAY_HOST_SECRET. `lectern relay --help` lists every flag. See docs/relay.md.",
	},
	{
		Name: "version", Aliases: []string{"--version", "-v"}, Group: groupAdvanced, Synopsis: "version",
		Summary: "Print this lectern's version",
		Usage:   []string{"lectern version"},
	},
}

// findDoc looks a command up by name or alias. words is the command line
// after `lectern`; "local stop" is tried before "local".
func findDoc(words []string) *commandDoc {
	var names []string
	for _, w := range words {
		if strings.HasPrefix(w, "-") && w != "--help" && w != "-h" && w != "--version" && w != "-v" {
			break
		}
		names = append(names, w)
	}
	for n := min(len(names), 2); n > 0; n-- {
		want := strings.Join(names[:n], " ")
		for i := range commandDocs {
			d := &commandDocs[i]
			if d.Name == want {
				return d
			}
			for _, a := range d.Aliases {
				if a == want {
					return d
				}
			}
		}
	}
	return nil
}

func printCommandHelp(w io.Writer, name string) bool {
	d := findDoc(strings.Fields(name))
	if d == nil {
		return false
	}
	writeCommandDoc(w, d)
	return true
}

func writeCommandDoc(w io.Writer, d *commandDoc) {
	fmt.Fprintf(w, "%s\n\nUsage:\n", d.Summary)
	for _, u := range d.Usage {
		fmt.Fprintf(w, "  %s\n", u)
	}
	if d.About != "" {
		fmt.Fprintf(w, "\n%s\n", d.About)
	}
	if len(d.Examples) > 0 {
		fmt.Fprintln(w, "\nExamples:")
		for _, e := range d.Examples {
			fmt.Fprintf(w, "  %s\n", e)
		}
	}
}

func printOverview(w io.Writer) {
	fmt.Fprint(w, `Lectern runs AI coding agents on your own machines, and lets you watch and
steer them from a browser, a terminal or your phone.

Usage: lectern [COMMAND] [ARGS]
`)
	for _, group := range helpGroups {
		fmt.Fprintf(w, "\n%s\n", group)
		for _, d := range commandDocs {
			if d.Group == group {
				fmt.Fprintf(w, "  %-26s %s\n", d.Synopsis, d.Summary)
			}
		}
	}
	fmt.Fprint(w, `
Examples:
  lectern up                     Start, and open the browser
  cd ~/myapp && lectern claude   Talk to Claude Code about this folder
  lectern help restore           Everything restore can do

Run "lectern help COMMAND" or "lectern COMMAND --help" for details.

Commands use your private Lectern on this computer. LECTERN_API=URL (with
LECTERN_AUTH_TOKEN) points them at a Lectern server elsewhere instead, and
"lectern doctor" says which one they use. Save servers you use often as
profiles ("lectern help profile"), then "lectern --NAME" opens one.
`)
}

// wantsHelp reports --help or -h among a command's own arguments (not after
// a bare "--", which passes everything on untouched).
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

// helpCommand answers `lectern help ...`, `lectern --help` and `lectern
// COMMAND --help` before anything else runs, so asking for help never starts
// a runtime or needs a server. handled is false for anything else.
func helpCommand(args []string, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		topic := args[1:]
		if len(topic) == 0 {
			printOverview(stdout)
			return 0, true
		}
		if d := docFor(topic); d != nil {
			writeCommandDoc(stdout, d)
			return 0, true
		}
		fmt.Fprintf(stderr, "lectern: no command called %q.%s Run \"lectern help\" to see them all.\n", strings.Join(topic, " "), didYouMean(topic[0]))
		return 2, true
	}
	if !wantsHelp(args[1:]) {
		return 0, false
	}
	if d := docFor(args); d != nil {
		writeCommandDoc(stdout, d)
		return 0, true
	}
	return 0, false
}

// docFor is findDoc, except that `local CMD` (which runs CMD against the
// private Lectern) is CMD's help unless local has its own entry for it.
func docFor(words []string) *commandDoc {
	d := findDoc(words)
	if d != nil && d.Name == "local" && len(words) > 1 && !strings.HasPrefix(words[1], "-") {
		if inner := findDoc(words[1:]); inner != nil {
			return inner
		}
	}
	return d
}

// commandSynonyms are words people reach for that are not Lectern's name for
// the thing, mapped to the command that does it.
var commandSynonyms = map[string]string{
	"pair": "phone", "mobile": "phone", "qr": "phone",
	"resume": "restore", "reopen": "restore",
	"dashboard": "console", "sessions": "console", "list": "console", "ls": "console",
	"start": "up", "open": "up",
	"upgrade": "update", "check": "doctor",
	"try": "demo", "tutorial": "demo",
}

// didYouMean suggests the known command closest to a mistyped one, as
// " Did you mean \"lectern restore\"?", or "" when nothing is close.
func didYouMean(word string) string {
	if word == "" {
		return ""
	}
	if name, ok := commandSynonyms[strings.ToLower(word)]; ok {
		return fmt.Sprintf(" Did you mean \"lectern %s\"?", name)
	}
	best, bestDist := "", 3
	var names []string
	for _, d := range commandDocs {
		names = append(names, append([]string{d.Name}, d.Aliases...)...)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasPrefix(name, "-") || strings.Contains(name, " ") {
			continue
		}
		dist := editDistance(strings.ToLower(word), name)
		if len(word) >= 3 && strings.HasPrefix(name, strings.ToLower(word)) {
			dist = 1
		}
		if dist < bestDist {
			best, bestDist = name, dist
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" Did you mean \"lectern %s\"?", best)
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
