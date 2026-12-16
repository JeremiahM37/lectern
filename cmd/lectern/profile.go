package main

// Profiles: named Lectern servers for the client commands (docs/profiles.md).
//
//	lectern --profile home          the dashboard of the server saved as "home"
//	lectern --home claude           the same, shorter: --NAME for any saved profile
//	LECTERN_PROFILE=home lectern    the same, from the environment
//
// A profile is the handful of settings that already say which server a client
// command talks to (LECTERN_API, LECTERN_AUTH_TOKEN, LECTERN_ATTACH_HOST),
// plus an optional proxy and extra environment. Choosing one sets them for
// this process, and so for everything it starts, before any command reads
// them. A setting the profile leaves out is cleared rather than inherited, so
// one server's token or SSH alias never reaches another.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/JeremiahM37/lectern/v2/internal/sessions"
)

// profile is one saved server. Env values of null unset the variable.
type profile struct {
	API        string             `json:"api"`
	Token      string             `json:"token,omitempty"`
	TokenFile  string             `json:"token_file,omitempty"`
	AttachHost string             `json:"attach_host,omitempty"`
	Proxy      string             `json:"proxy,omitempty"`
	Env        map[string]*string `json:"env,omitempty"`
}

type profileFile struct {
	Profiles map[string]profile `json:"profiles"`
}

var profileNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

// profileProxyEnv are the variables Go's HTTP client reads its proxy from.
var profileProxyEnv = []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}

// profileNameReserved reports names that --NAME cannot mean, because lectern
// already reads that flag itself.
func profileNameReserved(name string) bool {
	switch strings.ToLower(name) {
	case "help", "h", "version", "v", "profile", "insecure-listen", "hosted-attach":
		return true
	}
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "local") || strings.HasPrefix(lower, "terminal-") || strings.HasPrefix(lower, "attach-")
}

// profilesPath is where profiles are saved: LECTERN_PROFILES, else
// profiles.json beside the dashboard's saved views.
func profilesPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("LECTERN_PROFILES")); p != "" {
		return expandHome(p), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the profiles file: %w (set LECTERN_PROFILES)", err)
	}
	return filepath.Join(dir, "lectern", "profiles.json"), nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// readProfiles loads the profiles file. A missing file is no profiles.
func readProfiles(path string) (profileFile, error) {
	f := profileFile{Profiles: map[string]profile{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	if f.Profiles == nil {
		f.Profiles = map[string]profile{}
	}
	for name, p := range f.Profiles {
		if err := validateProfile(name, p); err != nil {
			return f, fmt.Errorf("%s: %w", path, err)
		}
	}
	return f, nil
}

func writeProfiles(path string, f profileFile) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// 0600: a profile can hold a token.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".profiles-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func validateProfile(name string, p profile) error {
	if !profileNameRE.MatchString(name) {
		return fmt.Errorf("profile name %q: use letters, digits, - and _ (at most 40)", name)
	}
	if profileNameReserved(name) {
		return fmt.Errorf("profile name %q is taken by one of lectern's own flags", name)
	}
	u, err := url.Parse(p.API)
	if p.API == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("profile %s: api must be the server's http:// or https:// address, got %q", name, p.API)
	}
	if p.Token != "" && p.TokenFile != "" {
		return fmt.Errorf("profile %s: give token or token_file, not both", name)
	}
	if p.Proxy != "" {
		u, err := url.Parse(p.Proxy)
		if err != nil || u.Host == "" {
			return fmt.Errorf("profile %s: proxy %q is not a URL such as socks5://127.0.0.1:1080", name, p.Proxy)
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return fmt.Errorf("profile %s: proxy scheme %q: use http, https, socks5 or socks5h", name, u.Scheme)
		}
	}
	if strings.ContainsAny(p.AttachHost, " \t\n") || strings.HasPrefix(p.AttachHost, "-") {
		return fmt.Errorf("profile %s: attach_host %q must be one SSH alias or host", name, p.AttachHost)
	}
	for k := range p.Env {
		if k == "" || strings.ContainsAny(k, "= \t\n") {
			return fmt.Errorf("profile %s: env name %q is not a variable name", name, k)
		}
	}
	return nil
}

// profileApplies reports whether args name a command a profile is for: one
// that talks to a Lectern as a client. Servers, the private runtime and the
// helpers a server starts on agent machines keep their own settings.
func profileApplies(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "serve", "relay", "local", "update", "backup", "recovery-checkpoint", "profile",
		"version", "--version", "-v", "pty", "ptyhost", "term-server", "helper",
		"autonomy-overlay", "autonomy-overlay-inspect", "--local-engine", "--hosted-attach",
		attachStatusFlag, terminalLinkFlag, terminalScrollbackFlag, terminalFilesFlag, terminalSplitFlag:
		return false
	}
	return true
}

// takeProfileArg removes a leading --profile NAME, --profile=NAME or --NAME
// (a saved profile's name) from args. load is called only when a leading
// flag could be a profile, so ordinary commands never read the file.
func takeProfileArg(args []string, load func() (profileFile, error)) (name string, rest []string, err error) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "--") {
		return "", args, nil
	}
	switch {
	case args[0] == "--profile":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return "", args, errors.New("--profile needs a name: lectern --profile NAME [COMMAND]")
		}
		return args[1], args[2:], nil
	case strings.HasPrefix(args[0], "--profile="):
		name = strings.TrimPrefix(args[0], "--profile=")
		if name == "" {
			return "", args, errors.New("--profile needs a name: lectern --profile NAME [COMMAND]")
		}
		return name, args[1:], nil
	}
	short := strings.TrimPrefix(args[0], "--")
	if !profileNameRE.MatchString(short) || profileNameReserved(short) {
		return "", args, nil
	}
	f, err := load()
	if err != nil {
		return "", args, err
	}
	if _, ok := f.Profiles[short]; ok {
		return short, args[1:], nil
	}
	return "", args, nil
}

// applyProfile sets the environment a profile describes.
func applyProfile(name string, p profile, setenv func(string, string) error, unsetenv func(string) error) error {
	token := p.Token
	if p.TokenFile != "" {
		data, err := os.ReadFile(expandHome(p.TokenFile))
		if err != nil {
			return fmt.Errorf("profile %s: read token_file: %w", name, err)
		}
		token = strings.TrimSpace(string(data))
	}
	var errs []error
	set := func(k, v string) { errs = append(errs, setenv(k, v)) }
	unset := func(k string) { errs = append(errs, unsetenv(k)) }
	set("LECTERN_PROFILE", name)
	set("LECTERN_API", p.API)
	if token != "" {
		set("LECTERN_AUTH_TOKEN", token)
	} else {
		unset("LECTERN_AUTH_TOKEN")
	}
	if p.AttachHost != "" {
		set("LECTERN_ATTACH_HOST", p.AttachHost)
	} else {
		unset("LECTERN_ATTACH_HOST")
	}
	if p.Proxy != "" {
		for _, k := range profileProxyEnv {
			set(k, p.Proxy)
		}
	}
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := p.Env[k]; v == nil {
			unset(k)
		} else {
			set(k, *v)
		}
	}
	return errors.Join(errs...)
}

// useProfile is main's first step for client commands: it picks the profile
// the command line or LECTERN_PROFILE asks for, applies it, and returns the
// arguments without the profile flag.
func useProfile(args []string) ([]string, error) {
	path, pathErr := profilesPath()
	var cached *profileFile
	load := func() (profileFile, error) {
		if cached != nil {
			return *cached, nil
		}
		if pathErr != nil {
			return profileFile{}, pathErr
		}
		f, err := readProfiles(path)
		if err == nil {
			cached = &f
		}
		return f, err
	}
	name, rest, err := takeProfileArg(args, load)
	if err != nil {
		return args, err
	}
	explicit := name != ""
	// An agent inside a Lectern session talks to the board that launched it:
	// a LECTERN_PROFILE it inherited must not send its posts and MCP calls
	// somewhere else. An explicit --NAME typed there still works.
	if !explicit && os.Getenv(sessions.EnvSessionID) == "" {
		name = strings.TrimSpace(os.Getenv("LECTERN_PROFILE"))
	}
	if name == "" {
		return rest, nil
	}
	if !profileApplies(rest) {
		if explicit {
			return args, fmt.Errorf("lectern %s does not use a profile: a profile picks the server for client commands", rest[0])
		}
		return rest, nil
	}
	f, err := load()
	if err != nil {
		return args, err
	}
	p, ok := f.Profiles[name]
	if !ok {
		return args, fmt.Errorf("no profile called %q%s. Saved: %s (in %s). Add one with: lectern profile add %s --api URL",
			name, profileSource(explicit), profileNames(f), path, name)
	}
	if err := applyProfile(name, p, os.Setenv, os.Unsetenv); err != nil {
		return args, err
	}
	return rest, nil
}

func profileSource(explicit bool) string {
	if explicit {
		return ""
	}
	return " (from LECTERN_PROFILE)"
}

func profileNames(f profileFile) string {
	if len(f.Profiles) == 0 {
		return "none"
	}
	names := make([]string, 0, len(f.Profiles))
	for n := range f.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// profileCommand is `lectern profile list|add|remove`.
func profileCommand(args []string, stdout io.Writer) error {
	path, err := profilesPath()
	if err != nil {
		return err
	}
	f, err := readProfiles(path)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		if len(f.Profiles) == 0 {
			fmt.Fprintf(stdout, "No profiles yet. Add one with:\n  lectern profile add NAME --api URL [--attach-host SSH_ALIAS]\nThey are saved in %s\n", path)
			return nil
		}
		names := make([]string, 0, len(f.Profiles))
		for n := range f.Profiles {
			names = append(names, n)
		}
		sort.Strings(names)
		active := os.Getenv("LECTERN_PROFILE")
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  NAME\tSERVER\tATTACH HOST\tPROXY\tUSE")
		for _, n := range names {
			p := f.Profiles[n]
			mark := " "
			if n == active {
				mark = "*"
			}
			fmt.Fprintf(tw, "%s %s\t%s\t%s\t%s\tlectern --%s\n", mark, n, p.API, dash(p.AttachHost), dash(p.Proxy), n)
		}
		tw.Flush()
		fmt.Fprintf(stdout, "\nSaved in %s\n", path)
		return nil
	}
	switch args[0] {
	case "add", "set":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return errors.New("usage: lectern profile add NAME --api URL [--attach-host SSH_ALIAS] [--proxy URL] [--token-file PATH] [--env KEY=VALUE] [--unset KEY]")
		}
		name := args[1]
		p, err := parseProfileFlags(args[2:])
		if err != nil {
			return err
		}
		if err := validateProfile(name, p); err != nil {
			return err
		}
		_, existed := f.Profiles[name]
		f.Profiles[name] = p
		if err := writeProfiles(path, f); err != nil {
			return err
		}
		verb := "Saved"
		if existed {
			verb = "Replaced"
		}
		fmt.Fprintf(stdout, "%s profile %s in %s\nUse it with: lectern --%s   (or lectern --profile %s, or LECTERN_PROFILE=%s)\n", verb, name, path, name, name, name)
		if p.AttachHost == "" {
			fmt.Fprintf(stdout, "Without --attach-host, attaching to a session on a remote server needs an SSH alias; add one with: lectern profile add %s ... --attach-host ALIAS\n", name)
		}
		return nil
	case "remove", "rm", "delete":
		if len(args) != 2 {
			return errors.New("usage: lectern profile remove NAME")
		}
		if _, ok := f.Profiles[args[1]]; !ok {
			return fmt.Errorf("no profile called %q. Saved: %s", args[1], profileNames(f))
		}
		delete(f.Profiles, args[1])
		if err := writeProfiles(path, f); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Removed profile %s\n", args[1])
		return nil
	}
	return fmt.Errorf("lectern profile: unknown command %q (list, add, remove)", args[0])
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func parseProfileFlags(args []string) (profile, error) {
	var p profile
	value := func(i *int, flag string) (string, error) {
		a := args[*i]
		if v, ok := strings.CutPrefix(a, flag+"="); ok {
			return v, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("%s needs a value", flag)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		flag, _, _ := strings.Cut(args[i], "=")
		var v string
		var err error
		switch flag {
		case "--api", "--attach-host", "--proxy", "--token-file", "--env", "--unset":
			if v, err = value(&i, flag); err != nil {
				return p, err
			}
		default:
			return p, fmt.Errorf("unknown flag %q (--api, --attach-host, --proxy, --token-file, --env, --unset)", args[i])
		}
		switch flag {
		case "--api":
			p.API = strings.TrimRight(v, "/")
		case "--attach-host":
			p.AttachHost = v
		case "--proxy":
			p.Proxy = v
		case "--token-file":
			p.TokenFile = v
		case "--env", "--unset":
			if p.Env == nil {
				p.Env = map[string]*string{}
			}
			if flag == "--unset" {
				p.Env[v] = nil
				continue
			}
			k, val, ok := strings.Cut(v, "=")
			if !ok {
				return p, fmt.Errorf("--env %q: use KEY=VALUE", v)
			}
			p.Env[k] = &val
		}
	}
	if p.API == "" {
		return p, errors.New("--api URL is required: the Lectern server's address, for example http://homeserver:9110")
	}
	return p, nil
}
