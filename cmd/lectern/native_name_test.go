package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/JeremiahM37/lectern/v2/internal/testutil"
	"github.com/charmbracelet/x/ansi"
)

func TestAttachmentNameUsesAuthenticatedMetadata(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/term/session/4/info" || r.Header.Get("Authorization") != "Bearer private-token" {
			t.Errorf("metadata request: %s, authorization present: %v", r.URL.Path, r.Header.Get("Authorization") != "")
		}
		w.Write([]byte(`{"name":"Fix the dashboard","tmux_session":"lec-s4"}`))
	}))
	defer api.Close()
	if name := attachmentName(nativeControls{Kind: "session", ID: "4", Base: api.URL, Token: "private-token"}); name != "Fix the dashboard" {
		t.Fatalf("name = %q", name)
	}
	if name := attachmentName(nativeControls{Kind: "session", ID: "4"}); name != "session #4" {
		t.Fatalf("fallback = %q", name)
	}
}

func TestNamedBareAttachmentKeepsNameAboveAgentAndShortcuts(t *testing.T) {
	c, _, out := testBareClient(40, 10)
	c.controls.Name = "Dashboard \x1b[31mfix\x1b[0m\n\x07日本語"
	c.layout()
	p := c.focused()
	if p.y != 1 || p.h != 8 {
		t.Fatalf("agent rectangle: y=%d height=%d", p.y, p.h)
	}
	p.emu.Write([]byte("Agent output"))
	c.render()
	got := out.String()
	if !strings.Contains(ansi.Strip(got), "Dashboard fix 日本語") || !strings.Contains(got, "\x1b[2;1H") || !strings.Contains(plainBar(c), "Ctrl+] d leave") {
		t.Fatalf("name, terminal or leave key missing: %q", got)
	}
	if strings.Contains(got, "\x07") || strings.Contains(got, "\x1b[31m") {
		t.Fatal("name injected a terminal escape")
	}
	c.cols = 12
	c.layout()
	c.render()
	if c.headerRows() != 1 || p.w != 12 || p.y != 1 {
		t.Fatal("narrow layout lost the name row")
	}
}

func TestNamedTmuxAttachmentHasLiteralNameAboveHints(t *testing.T) {
	if os.Getenv("ADK_TEST_ISOLATED") != "1" {
		t.Skip("real tmux checks run in the reviewed isolated runner")
	}
	testutil.RequireIsolated(t)
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux required")
	}
	plan := testWrapPlan(t, []string{"sh", "-c", "sleep 30"}, "")
	plan.controls.Name = "Owner's dashboard #(touch SHOULD_NOT_RUN) #[fg=red]"
	plan.conf = plan.tmuxConfig()
	if err := plan.write(); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		out, err := exec.Command(tmux, append([]string{"-S", plan.socket}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("-f", plan.confPath, "new-session", "-d", "-x", "80", "-y", "20", "-s", "named", "sleep 30")
	t.Cleanup(func() { exec.Command(tmux, "-S", plan.socket, "kill-server").Run() })
	if run("show-options", "-gv", "status") != "2" {
		t.Fatal("name needs its own top row")
	}
	header := run("display-message", "-p", "-t", "named", "#{E:status-format[0]}")
	if !strings.Contains(strings.ReplaceAll(header, "##", "#"), plan.controls.Name) {
		t.Fatalf("literal name lost: %q", header)
	}
	if !strings.Contains(plan.conf, "##(touch SHOULD_NOT_RUN) ##[fg=red]") {
		t.Fatal("untrusted tmux formats were not escaped")
	}
	if run("show-options", "-gv", "status-format[1]") != "#{E:status-left}" {
		t.Fatal("shortcut row replaced")
	}
	if _, err := os.Stat("SHOULD_NOT_RUN"); !os.IsNotExist(err) {
		t.Fatal("name executed a tmux job")
	}
}
