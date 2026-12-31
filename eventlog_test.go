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

func hasEvent(es []event, name, role string) bool {
	for _, e := range es {
		if e.Event == name && e.Role == role {
			return true
		}
	}
	return false
}

func eventLogSetup(t *testing.T) (store, home string, f *fakeMux) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PANECOM_NO_EVENT_LOG", "")
	store = filepath.Join(home, "state")
	t.Setenv("PANECOM_STATE_DIR", store)
	f = &fakeMux{pane: "p1", dead: map[string]bool{}}
	withFakeMux(t, f)
	return store, home, f
}

func mkAnchor(t *testing.T, home, name string) string {
	t.Helper()
	dir := filepath.Join(home, name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return resolvedPath(t, dir)
}

// The role file is the registration: once it has changed, a later failure in
// the same register must not leave that change out of the log.
func TestEventLogRecordsRoleChangeWhenPaneMappingFails(t *testing.T) {
	store, home, f := eventLogSetup(t)
	anchor := mkAnchor(t, home, "a")
	sRoot := sessionRootIn(store, f.Kind(), "fake")
	if err := os.MkdirAll(sRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sRoot, "panes"), nil, 0644); err != nil {
		t.Fatal(err)
	}

	if err := registerPane("dev", "p1", anchor, "fake"); err == nil {
		t.Fatal("register succeeded although the pane mapping cannot be written")
	}
	if got, _ := resolveRole(namespaceDir(sRoot, anchor), "dev"); got != "p1" {
		t.Fatalf("role file = %q, want p1 (the case under test is a changed role)", got)
	}
	if !hasEvent(readEvents(t, store), evRegister, "dev") {
		t.Error("the changed role was not logged")
	}
}

// Removals are logged only when they happened, so the log never claims a role
// left the store while its file is still there.
func TestEventLogSkipsRemovalsThatFailed(t *testing.T) {
	store, home, f := eventLogSetup(t)
	a := mkAnchor(t, home, "a")
	b := mkAnchor(t, home, "b")
	sRoot := sessionRootIn(store, f.Kind(), "fake")
	if err := registerPane("old", "p1", a, "fake"); err != nil {
		t.Fatal(err)
	}
	if err := registerPane("gone", "p2", a, "fake"); err != nil {
		t.Fatal(err)
	}
	rolesA := filepath.Join(namespaceDir(sRoot, a), "roles")
	if err := os.Chmod(rolesA, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(rolesA, 0755) })

	// p1 moves to another project; its old role cannot be removed.
	if err := registerPane("new", "p1", b, "fake"); err != nil {
		t.Fatal(err)
	}
	retireRole(namespaceDir(sRoot, a), "gone", "p2", "test")

	es := readEvents(t, store)
	if hasEvent(es, evDropPrevRole, "old") {
		t.Error("drop-prev-role logged although the role file is still there")
	}
	if hasEvent(es, evRetire, "gone") {
		t.Error("retire logged although the role file is still there")
	}
	for _, r := range []string{"old", "gone"} {
		if _, err := os.Stat(filepath.Join(rolesA, r)); err != nil {
			t.Fatalf("role %s was removed, so the test did not exercise a failed removal: %v", r, err)
		}
	}
	if !hasEvent(es, evRegister, "new") {
		t.Error("the successful register was not logged")
	}
}
