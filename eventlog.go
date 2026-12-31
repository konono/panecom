package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The event log records every change panecom makes to role registrations so
// that a role which "disappeared" can be traced to the command, pane and
// working directory that removed or shadowed it. Registrations are spread over
// several files and stores, and the state on disk alone cannot say who changed
// it or why; one appended line per change can.
//
// The log lives at the top of a store rather than under sessions/ because
// cleanup removes whole session directories, and that removal is one of the
// events worth keeping.

const (
	eventLogName = "events.log"
	// eventLogLimit bounds the log. When it is exceeded the file is moved to
	// events.log.1 (replacing the previous one), so at most about twice this
	// much is kept.
	eventLogLimit = 1 << 20
)

type event struct {
	Time    string `json:"time"`
	Event   string `json:"event"`
	Role    string `json:"role,omitempty"`
	Pane    string `json:"pane,omitempty"`
	OldPane string `json:"old_pane,omitempty"`
	Session string `json:"session,omitempty"`
	Anchor  string `json:"anchor,omitempty"`
	Reason  string `json:"reason,omitempty"`

	// Who made the change. These are what tell a change made from the
	// expected pane apart from one made by a sandboxed or background process
	// that inherited a different pane ID or cannot see the usual store.
	PID      int      `json:"pid"`
	PPID     int      `json:"ppid"`
	Cwd      string   `json:"cwd,omitempty"`
	CallerID string   `json:"caller_pane,omitempty"`
	Args     []string `json:"args"`
}

// Event names.
const (
	evStoreCreated  = "store-created"  // a new store was created; any other store stops being used here
	evRegister      = "register"       // role -> pane written
	evReassign      = "reassign"       // role moved from OldPane to Pane
	evDropPrevRole  = "drop-prev-role" // pane re-registered under another role; its previous role was removed
	evRetire        = "retire"         // role removed because its pane is gone
	evRemoveSession = "remove-session" // a dead session's whole state directory was removed
)

// logEvent appends e to store's event log. Logging never fails a command: the
// log is a diagnostic aid, and refusing to register because it could not be
// written would make panecom less usable rather than more traceable.
func logEvent(store string, e event) {
	if store == "" || os.Getenv("PANECOM_NO_EVENT_LOG") != "" {
		return
	}
	e.Time = time.Now().Format(time.RFC3339Nano)
	e.PID = os.Getpid()
	e.PPID = os.Getppid()
	if cwd, err := os.Getwd(); err == nil {
		e.Cwd = cwd
	}
	if mux != nil {
		if id, err := mux.CurrentPaneID(); err == nil {
			e.CallerID = id
		}
	}
	e.Args = os.Args
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	if err := os.MkdirAll(store, 0755); err != nil {
		return
	}
	path := filepath.Join(store, eventLogName)
	if info, err := os.Stat(path); err == nil && info.Size() > eventLogLimit {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(line, '\n'))
}

// storeOfNamespace returns the store holding a namespace directory, which is
// laid out as <store>/sessions/<session>/namespaces/<hash>.
func storeOfNamespace(nsDir string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(nsDir))))
}
