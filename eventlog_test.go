package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readEvents(t *testing.T, store string) []event {
	t.Helper()
	f, err := os.Open(filepath.Join(store, eventLogName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("bad log line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func eventNames(es []event) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Event+":"+e.Role+":"+e.Pane)
	}
	return out
}

// Every way a role can leave the store is logged with enough context to tell
// who removed it: the sequence below is how a role "disappears" when two
// processes claim the same pane and the pane is later found gone.
func TestEventLogTracesRoleLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PANECOM_NO_EVENT_LOG", "")
	store := filepath.Join(home, "state")
	t.Setenv("PANECOM_STATE_DIR", store)
	a := filepath.Join(home, "a")
	if err := os.MkdirAll(a, 0755); err != nil {
		t.Fatal(err)
	}
	anchor := resolvedPath(t, a)
	f := &fakeMux{pane: "p9", dead: map[string]bool{}}
	withFakeMux(t, f)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(registerPane("dev2", "p8", anchor, "fake"))
	must(registerPane("dev3", "p9", anchor, "fake"))
	// A process with an inherited pane ID registers dev3 on p8 ...
	must(registerPane("dev3", "p8", anchor, "fake"))
	// ... and p8 is later found closed.
	f.dead["p8"] = true
	nsDir := namespaceDir(sessionRootIn(store, f.Kind(), "fake"), anchor)
	cleanupNamespace("fake", nsDir, false)

	got := eventNames(readEvents(t, store))
	want := []string{
		"store-created::",
		"register:dev2:p8",
		"register:dev3:p9",
		"drop-prev-role:dev2:p8",
		"reassign:dev3:p8",
		"register:dev3:p8",
		"retire:dev3:p8",
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
	es := readEvents(t, store)
	if es[4].OldPane != "p9" {
		t.Errorf("reassign old_pane = %q, want p9", es[4].OldPane)
	}
	last := es[len(es)-1]
	if last.Reason == "" || last.Anchor != anchor || last.Session != "fake" || last.CallerID != "p9" || last.PID == 0 || len(last.Args) == 0 {
		t.Errorf("retire event lacks context: %+v", last)
	}
}

// A store that is created where none existed is logged, because that is the
// moment every role in a store further up stops being visible.
func TestEventLogRecordsStoreCreationOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PANECOM_NO_EVENT_LOG", "")
	store := filepath.Join(home, "state")
	t.Setenv("PANECOM_STATE_DIR", store)
	withFakeMux(t, &fakeMux{pane: "p1"})
	anchor := resolvedPath(t, home)
	for i := 0; i < 2; i++ {
		if err := registerPane("r", "p1", anchor, "fake"); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, e := range readEvents(t, store) {
		if e.Event == evStoreCreated {
			n++
		}
	}
	if n != 1 {
		t.Errorf("store-created logged %d times, want 1", n)
	}
}

func TestEventLogRotates(t *testing.T) {
	store := t.TempDir()
	t.Setenv("PANECOM_NO_EVENT_LOG", "")
	path := filepath.Join(store, eventLogName)
	if err := os.WriteFile(path, make([]byte, eventLogLimit+1), 0644); err != nil {
		t.Fatal(err)
	}
	logEvent(store, event{Event: evRegister, Role: "r"})
	if info, err := os.Stat(path + ".1"); err != nil || info.Size() != eventLogLimit+1 {
		t.Fatalf("old log not kept as .1: %v", err)
	}
	if es := readEvents(t, store); len(es) != 1 {
		t.Errorf("new log has %d events, want 1", len(es))
	}
}

func TestEventLogCanBeDisabled(t *testing.T) {
	store := t.TempDir()
	t.Setenv("PANECOM_NO_EVENT_LOG", "1")
	logEvent(store, event{Event: evRegister})
	if _, err := os.Stat(filepath.Join(store, eventLogName)); !os.IsNotExist(err) {
		t.Errorf("log written although disabled: %v", err)
	}
}
