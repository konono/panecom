package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The pane variable is inherited, so a process can report a pane that is not
// in the session (an agent moved to a background session host keeps the pane
// it started in). These reproduce that: the process says terminal_0, which is
// gone, while its real pane is elsewhere.
func ownPaneProject(t *testing.T) (dir string, f *fakeMux) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	dir = filepath.Join(home, "proj")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f = &fakeMux{dead: map[string]bool{}}
	withFakeMux(t, f)
	return dir, f
}

func TestRegisterRefusesAPaneThatDoesNotExist(t *testing.T) {
	dir, f := ownPaneProject(t)
	f.pane = "terminal_0"
	f.dead["terminal_0"] = true

	msg := captureDie(t, func() { inDir(t, dir, func() { cmdRegister("dev") }) })
	if !strings.Contains(msg, "terminal_0") || !strings.Contains(msg, "no such pane") || !strings.Contains(msg, "Nothing was registered") {
		t.Fatalf("die = %q", msg)
	}
	// Nothing may be written: a role on a dead pane is stale from the start.
	f.dead["terminal_0"] = false
	if got := captureDie(t, func() { inDir(t, dir, func() { cmdWhoami(true) }) }); got != "this pane is not registered" {
		t.Fatalf("whoami after refused register: die = %q", got)
	}
}

func TestRegisterProceedsWhenPanesCannotBeListed(t *testing.T) {
	dir, f := ownPaneProject(t)
	f.pane = "terminal_7"
	f.unchecked = map[string]bool{"terminal_7": true}
	if msg := captureDie(t, func() { inDir(t, dir, func() { cmdRegister("dev") }) }); msg != "" {
		t.Fatalf("an unanswered list must not block register: %q", msg)
	}
}

func TestWhoamiReportsARegisteredPaneThatIsGone(t *testing.T) {
	dir, f := ownPaneProject(t)
	f.pane = "terminal_0"
	inDir(t, dir, func() { cmdRegister("dev") })

	f.dead["terminal_0"] = true
	msg := captureDie(t, func() { inDir(t, dir, func() { cmdWhoami(false) }) })
	if !strings.Contains(msg, "registered as 'dev'") || !strings.Contains(msg, "no such pane") {
		t.Fatalf("die = %q", msg)
	}
}

func TestTellRefusesWhenTheSendersPaneIsGone(t *testing.T) {
	dir, f := ownPaneProject(t)
	f.pane = "terminal_0"
	inDir(t, dir, func() { cmdRegister("dev") })
	f.pane = "terminal_208"
	inDir(t, dir, func() { cmdRegister("rev") })

	f.pane = "terminal_0"
	f.dead["terminal_0"] = true
	msg := captureDie(t, func() { inDir(t, dir, func() { cmdTell("rev", "please review", false, 0) }) })
	if !strings.Contains(msg, "cannot tell as 'dev'") || !strings.Contains(msg, "no such pane") {
		t.Fatalf("die = %q", msg)
	}
	if len(f.sentText) != 0 {
		t.Fatalf("sent %q although the reply could not come back", f.sentText)
	}
}
