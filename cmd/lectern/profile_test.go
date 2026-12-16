package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func strp(s string) *string { return &s }

func writeTestProfiles(t *testing.T, f profileFile) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "profiles.json")
	if err := writeProfiles(path, f); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LECTERN_PROFILES", path)
	return path
}

func TestTakeProfileArg(t *testing.T) {
	saved := profileFile{Profiles: map[string]profile{"home": {API: "http://home:9110"}}}
	loads := 0
	load := func() (profileFile, error) { loads++; return saved, nil }
	cases := []struct {
		args     []string
		wantName string
		wantRest []string
		wantErr  bool
	}{
		{nil, "", nil, false},
		{[]string{"claude"}, "", []string{"claude"}, false},
		{[]string{"--profile", "home"}, "home", []string{}, false},
		{[]string{"--profile", "home", "attach", "session", "4"}, "home", []string{"attach", "session", "4"}, false},
		{[]string{"--profile=home", "api", "GET", "/sessions"}, "home", []string{"api", "GET", "/sessions"}, false},
		{[]string{"--home"}, "home", []string{}, false},
		{[]string{"--home", "doctor"}, "home", []string{"doctor"}, false},
		// Not a saved profile: left for the command to read as its own flag.
		{[]string{"--work"}, "", []string{"--work"}, false},
		// lectern's own flags are never profiles, whatever is saved.
		{[]string{"--help"}, "", []string{"--help"}, false},
		{[]string{"--version"}, "", []string{"--version"}, false},
		{[]string{"--hosted-attach", "attach", "session", "1"}, "", []string{"--hosted-attach", "attach", "session", "1"}, false},
		{[]string{"--profile"}, "", nil, true},
		{[]string{"--profile", "--home"}, "", nil, true},
		{[]string{"--profile="}, "", nil, true},
	}
	for _, c := range cases {
		name, rest, err := takeProfileArg(c.args, load)
		if (err != nil) != c.wantErr {
			t.Errorf("%q: err = %v, want error %v", c.args, err, c.wantErr)
			continue
		}
		if c.wantErr {
			continue
		}
		if name != c.wantName || strings.Join(rest, " ") != strings.Join(c.wantRest, " ") {
			t.Errorf("%q: got (%q, %q), want (%q, %q)", c.args, name, rest, c.wantName, c.wantRest)
		}
	}
	// Ordinary commands never read the profiles file.
	loads = 0
	for _, args := range [][]string{nil, {"claude"}, {"api", "GET", "/x"}, {"--help"}, {"-v"}} {
		takeProfileArg(args, load)
	}
	if loads != 0 {
		t.Errorf("profiles file read %d times for commands without a profile flag", loads)
	}
}

func TestApplyProfileClearsWhatItLeavesOut(t *testing.T) {
	env := map[string]string{
		"LECTERN_AUTH_TOKEN":   "work-token",
		"LECTERN_ATTACH_HOST":  "work-box",
		"LECTERN_GRIMOIRE_URL": "http://127.0.0.1:9111",
		"HTTP_PROXY":           "http://corp-proxy:3128",
	}
	setenv := func(k, v string) error { env[k] = v; return nil }
	unsetenv := func(k string) error { delete(env, k); return nil }
	p := profile{API: "http://home:9110", Env: map[string]*string{"LECTERN_GRIMOIRE_URL": nil, "EXTRA": strp("1")}}
	if err := applyProfile("home", p, setenv, unsetenv); err != nil {
		t.Fatal(err)
	}
	if env["LECTERN_API"] != "http://home:9110" || env["LECTERN_PROFILE"] != "home" || env["EXTRA"] != "1" {
		t.Errorf("profile not applied: %v", env)
	}
	for _, gone := range []string{"LECTERN_AUTH_TOKEN", "LECTERN_ATTACH_HOST", "LECTERN_GRIMOIRE_URL"} {
		if _, ok := env[gone]; ok {
			t.Errorf("%s leaked from the environment into the profile: %v", gone, env)
		}
	}
	// No proxy in the profile: an existing one is the user's own, kept.
	if env["HTTP_PROXY"] != "http://corp-proxy:3128" {
		t.Errorf("proxy changed without one in the profile: %v", env)
	}

	tokenFile := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tokenFile, []byte("home-token\n"), 0o600)
	p = profile{API: "https://home:8443", TokenFile: tokenFile, AttachHost: "homebox", Proxy: "socks5://127.0.0.1:1055"}
	if err := applyProfile("home", p, setenv, unsetenv); err != nil {
		t.Fatal(err)
	}
	if env["LECTERN_AUTH_TOKEN"] != "home-token" || env["LECTERN_ATTACH_HOST"] != "homebox" {
		t.Errorf("token file or attach host not applied: %v", env)
	}
	for _, k := range profileProxyEnv {
		if env[k] != "socks5://127.0.0.1:1055" {
			t.Errorf("%s = %q, want the profile's proxy", k, env[k])
		}
	}
	if err := applyProfile("home", profile{API: "http://home:9110", TokenFile: filepath.Join(t.TempDir(), "missing")}, setenv, unsetenv); err == nil {
		t.Error("a missing token_file was not an error")
	}
}

func TestValidateProfile(t *testing.T) {
	good := profile{API: "http://home:9110", Proxy: "socks5://127.0.0.1:1055", AttachHost: "home"}
	if err := validateProfile("home", good); err != nil {
		t.Fatal(err)
	}
	bad := map[string]struct {
		name string
		p    profile
	}{
		"no api":         {"home", profile{}},
		"api scheme":     {"home", profile{API: "ftp://home"}},
		"api host":       {"home", profile{API: "home:9110"}},
		"token and file": {"home", profile{API: "http://h", Token: "a", TokenFile: "b"}},
		"proxy scheme":   {"home", profile{API: "http://h", Proxy: "ftp://p:1"}},
		"attach flag":    {"home", profile{API: "http://h", AttachHost: "-oProxyCommand=x"}},
		"attach spaces":  {"home", profile{API: "http://h", AttachHost: "a b"}},
		"env name":       {"home", profile{API: "http://h", Env: map[string]*string{"A=B": nil}}},
		"name chars":     {"home/x", good},
		"name reserved":  {"help", good},
		"name local":     {"local-engine", good},
		"name internal":  {"terminal-split", good},
	}
	for why, c := range bad {
		if err := validateProfile(c.name, c.p); err == nil {
			t.Errorf("%s: accepted %q %+v", why, c.name, c.p)
		}
	}
}

func TestUseProfile(t *testing.T) {
	writeTestProfiles(t, profileFile{Profiles: map[string]profile{
		"home": {API: "http://home:9110", AttachHost: "homebox"},
	}})
	t.Setenv("LECTERN_PROFILE", "")
	t.Setenv("LECTERN_API", "http://work:9110")
	t.Setenv("LECTERN_ATTACH_HOST", "workbox")

	// No profile: nothing changes.
	rest, err := useProfile([]string{"api", "GET", "/sessions"})
	if err != nil || strings.Join(rest, " ") != "api GET /sessions" || os.Getenv("LECTERN_API") != "http://work:9110" {
		t.Fatalf("plain command changed: %q %v %s", rest, err, os.Getenv("LECTERN_API"))
	}

	rest, err = useProfile([]string{"--home", "attach", "session", "3"})
	if err != nil || strings.Join(rest, " ") != "attach session 3" {
		t.Fatalf("--home: %q %v", rest, err)
	}
	if os.Getenv("LECTERN_API") != "http://home:9110" || os.Getenv("LECTERN_ATTACH_HOST") != "homebox" || os.Getenv("LECTERN_PROFILE") != "home" {
		t.Fatalf("--home did not apply: api=%s host=%s", os.Getenv("LECTERN_API"), os.Getenv("LECTERN_ATTACH_HOST"))
	}

	// Unknown names say what is saved.
	if _, err := useProfile([]string{"--profile", "nope"}); err == nil || !strings.Contains(err.Error(), "home") {
		t.Fatalf("unknown profile: %v", err)
	}
	// An explicit profile on a command that does not use one is a mistake.
	if _, err := useProfile([]string{"--home", "serve"}); err == nil {
		t.Fatal("lectern --home serve was accepted")
	}

	// LECTERN_PROFILE applies to client commands, and never to a server or
	// the helpers that run on agent machines.
	t.Setenv("LECTERN_API", "")
	t.Setenv("LECTERN_PROFILE", "home")
	if _, err := useProfile([]string{"serve"}); err != nil || os.Getenv("LECTERN_API") != "" {
		t.Fatalf("LECTERN_PROFILE reached serve: %v api=%q", err, os.Getenv("LECTERN_API"))
	}
	if _, err := useProfile([]string{terminalSplitFlag, "session", "1"}); err != nil || os.Getenv("LECTERN_API") != "" {
		t.Fatalf("LECTERN_PROFILE reached an attachment helper: %v", err)
	}
	if _, err := useProfile(nil); err != nil || os.Getenv("LECTERN_API") != "http://home:9110" {
		t.Fatalf("LECTERN_PROFILE not applied to the dashboard: %v", err)
	}
	t.Setenv("LECTERN_PROFILE", "nope")
	if _, err := useProfile(nil); err == nil || !strings.Contains(err.Error(), "LECTERN_PROFILE") {
		t.Fatalf("unknown LECTERN_PROFILE: %v", err)
	}

	// Inside a Lectern session an inherited LECTERN_PROFILE does nothing: the
	// agent's commands belong to the board that launched it. --NAME still works.
	t.Setenv("LECTERN_SESSION_ID", "7")
	t.Setenv("LECTERN_PROFILE", "home")
	t.Setenv("LECTERN_API", "")
	if _, err := useProfile([]string{"post", "x.png"}); err != nil || os.Getenv("LECTERN_API") != "" {
		t.Fatalf("inherited LECTERN_PROFILE redirected a session's agent: %v api=%q", err, os.Getenv("LECTERN_API"))
	}
	if _, err := useProfile([]string{"--home"}); err != nil || os.Getenv("LECTERN_API") != "http://home:9110" {
		t.Fatalf("explicit --home ignored inside a session: %v", err)
	}
}

func TestProfileCommandRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "profiles.json")
	t.Setenv("LECTERN_PROFILES", path)
	t.Setenv("LECTERN_PROFILE", "")
	var out bytes.Buffer
	if err := profileCommand([]string{"list"}, &out); err != nil || !strings.Contains(out.String(), "No profiles yet") {
		t.Fatalf("empty list: %v %s", err, out.String())
	}
	out.Reset()
	err := profileCommand([]string{"add", "home", "--api", "http://home:9110/", "--attach-host=homebox",
		"--proxy", "socks5://127.0.0.1:1055", "--env", "A=b=c", "--unset", "LECTERN_GRIMOIRE_URL"}, &out)
	if err != nil || !strings.Contains(out.String(), "lectern --home") {
		t.Fatalf("add: %v %s", err, out.String())
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("profiles file mode: %v %v", info.Mode(), err)
	}
	f, err := readProfiles(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Profiles["home"]
	if p.API != "http://home:9110" || p.AttachHost != "homebox" || p.Proxy != "socks5://127.0.0.1:1055" ||
		p.Env["A"] == nil || *p.Env["A"] != "b=c" || p.Env["LECTERN_GRIMOIRE_URL"] != nil {
		t.Fatalf("saved %+v", p)
	}
	if v, ok := p.Env["LECTERN_GRIMOIRE_URL"]; !ok || v != nil {
		t.Fatal("--unset was not saved as null")
	}
	out.Reset()
	if err := profileCommand(nil, &out); err != nil || !strings.Contains(out.String(), "home") || !strings.Contains(out.String(), "homebox") {
		t.Fatalf("list: %v %s", err, out.String())
	}
	for _, bad := range [][]string{
		{"add", "home"},
		{"add", "help", "--api", "http://h"},
		{"add", "x", "--api", "http://h", "--bogus", "1"},
		{"add", "x", "--api"},
		{"remove", "nope"},
		{"frobnicate"},
	} {
		if err := profileCommand(bad, &out); err == nil {
			t.Errorf("lectern profile %q succeeded", bad)
		}
	}
	out.Reset()
	if err := profileCommand([]string{"remove", "home"}, &out); err != nil {
		t.Fatal(err)
	}
	if f, _ := readProfiles(path); len(f.Profiles) != 0 {
		t.Fatalf("remove left %v", f.Profiles)
	}
}

func TestReadProfilesRejectsABadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	os.WriteFile(path, []byte(`{"profiles":{"home":{"api":"not a url"}}}`), 0o600)
	if _, err := readProfiles(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("bad profile accepted: %v", err)
	}
	os.WriteFile(path, []byte(`{`), 0o600)
	if _, err := readProfiles(path); err == nil {
		t.Fatal("broken JSON accepted")
	}
}
