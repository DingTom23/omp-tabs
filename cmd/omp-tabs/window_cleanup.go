package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	controlDirPrefix = "omp-tabs-ctrl-"
	ownerFile        = "owner.json"
	controlLockFile  = ".lock"
)

// controlOwner records which launcher window created a temporary control
// directory. The name prefix alone is not proof of ownership: crash leftovers
// from a dead window, manually copied directories and active directories must
// never make one window delete files another live launcher still uses.
type controlOwner struct {
	Version int   `json:"v"`
	PID     int   `json:"pid"`
	Started int64 `json:"started"`
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (a *app) controlDirOwned(dir string) bool {
	if a.controlDir == "" || !samePath(dir, a.controlDir) {
		return false
	}
	if a.controlPID > 0 {
		// A real window only owns directories stamped for this process.
		return a.controlPID == os.Getpid()
	}
	// Tests and legacy callers that never initialised ownership only own the
	// exact path they set on this app.
	return a.controlPID == 0
}

func selfProcessStart() time.Time {
	if started, ok := processStartTime(os.Getpid()); ok {
		return started
	}
	return time.Now()
}

// initControlDir claims the freshly created directory for this window. The
// lock is held until cleanup/exit; owner.json is the fallback identity record
// used by the next launch when this process crashes before cleanup.
func (a *app) initControlDir() {
	if a.controlDir == "" {
		return
	}
	a.controlPID = os.Getpid()
	a.controlStarted = selfProcessStart()
	if f, err := openControlLock(a.controlDir); err == nil {
		a.controlLock = f
	}
	a.writeControlOwner()
}

func (a *app) releaseControlLock() {
	if a.controlLock != nil {
		_ = a.controlLock.Close()
		a.controlLock = nil
	}
}

// writeControlOwner stamps a control directory so a later startup can prove
// which window owned it. Failure to write is non-fatal: the current window
// never needs the stamp to remove its own files.
func (a *app) writeControlOwner() {
	if a.controlDir == "" || a.controlPID <= 0 {
		return
	}
	doc := controlOwner{Version: 1, PID: a.controlPID, Started: a.controlStarted.UnixNano()}
	data, err := json.Marshal(doc)
	if err != nil {
		return
	}
	tmp := filepath.Join(a.controlDir, ownerFile+".tmp")
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return
	}
	if err := os.Rename(tmp, filepath.Join(a.controlDir, ownerFile)); err != nil {
		_ = os.Remove(tmp)
	}
}

func readControlOwner(dir string) (controlOwner, bool) {
	data, err := os.ReadFile(filepath.Join(dir, ownerFile))
	if err != nil || len(data) > 4096 {
		return controlOwner{}, false
	}
	var doc controlOwner
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 || doc.PID <= 0 {
		return controlOwner{}, false
	}
	return doc, true
}

func openControlLock(dir string) (*os.File, error) {
	if dir == "" {
		return nil, os.ErrInvalid
	}
	f, err := os.OpenFile(filepath.Join(dir, controlLockFile), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (a *app) removeOwnedChannel(file string) {
	if file == "" || !a.controlDirOwned(filepath.Dir(file)) {
		return
	}
	removeControlChannel(file)
}

// removeControlChannel removes one tab's entire control surface. Every file
// the launcher or its extensions write for a tab starts with the channel name
// followed by a dot (or is the channel itself), including atomic .tmp-* files.
func removeControlChannel(file string) {
	if file == "" {
		return
	}
	dir := filepath.Dir(file)
	if dir == "" || dir == "." {
		_ = os.Remove(file)
		return
	}
	base := filepath.Base(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		_ = os.Remove(file)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != base && !strings.HasPrefix(name, base+".") {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// cleanupControlDir removes a stale launcher control directory. It requires
// the launcher prefix and refuses symlinks or non-directories. Only names this
// launcher family generates are removed, so an unexpected file or directory is
// left untouched and reported instead of recursively deleting user data. It is
// idempotent and continues after individual failures.
func cleanupControlDir(dir string) bool {
	return cleanupControlDirMode(dir, true)
}

// cleanupOwnedControlDir cleans the directory already verified as this app's
// controlDir. In tests that directory may be a plain t.TempDir name, so the
// prefix check is skipped while the allowed-name safety check stays in force.
func cleanupOwnedControlDir(dir string) bool {
	return cleanupControlDirMode(dir, false)
}

func cleanupControlDirMode(dir string, requirePrefix bool) bool {
	if dir == "" {
		return false
	}
	clean := filepath.Clean(dir)
	if requirePrefix && !strings.HasPrefix(filepath.Base(clean), controlDirPrefix) {
		return false
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return os.IsNotExist(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(clean)
	if err != nil {
		return os.IsNotExist(err)
	}
	// A roster entry with a surviving managed process still owns its serial
	// files even when the launcher that created them died. Keep them (and the
	// directory) so the live tab's control surface is never pulled out from
	// under it; stale entries are already reconciled before this runs.
	liveSerials := liveRosterSerials(clean)
	ok := true
	for _, entry := range entries {
		if entry.IsDir() {
			// Control files are never directories. Leave unexpected
			// directories in place instead of using RemoveAll on user data.
			ok = false
			continue
		}
		if !safeControlEntry(entry.Name()) {
			ok = false
			continue
		}
		if serial := controlEntrySerial(entry.Name()); serial > 0 && liveSerials[serial] {
			ok = false
			continue
		}
		if err := os.Remove(filepath.Join(clean, entry.Name())); err != nil && !os.IsNotExist(err) {
			ok = false
		}
	}
	if ok {
		if err := os.Remove(clean); err != nil && !os.IsNotExist(err) {
			ok = false
		}
	}
	return ok
}

// safeControlEntry identifies names this launcher family creates inside its
// own control directory: roster/owner/lock/socket, queue overlays, and files
// next to <serial>.close (including extension atomic temp names).
func safeControlEntry(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	switch name {
	case rosterFile, rosterFile + ".tmp", ownerFile, ownerFile + ".tmp", controlLockFile, "admin.sock", "admin.sock.tmp":
		return true
	}
	if strings.HasPrefix(name, "omp-overlay-") && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yml.tmp")) {
		return true
	}
	idx := strings.Index(name, ".close")
	if idx <= 0 || !allDigits(name[:idx]) {
		return false
	}
	rest := name[idx+len(".close"):]
	if rest == "" {
		return true
	}
	if !strings.HasPrefix(rest, ".") {
		return false
	}
	return safeControlSuffix(rest[1:])
}

// safeControlSuffix accepts only the tab control names this launcher family
// actually writes, including atomic temp variants. Unknown suffixes fail
// closed so a user file that happens to start with a serial is never removed.
func safeControlSuffix(s string) bool {
	if s == "" || strings.Contains(s, "..") {
		return false
	}
	if slices.Contains(knownTabControlSuffixes, s) || isAtomicTempOf(s, knownTabControlSuffixes) {
		return true
	}
	if s == "buddy" || s == "buddy.tmp" || s == "buddy-mcp" || s == "buddy-mcp.read" || s == "buddy-mcp.tmp" {
		return true
	}
	if rest, ok := strings.CutPrefix(s, "buddy."); ok {
		// <channel>.buddy.<sessionId>, optionally an atomic temp variant.
		base := rest
		if trimmed, ok := strings.CutSuffix(rest, ".tmp"); ok {
			base = trimmed
		}
		if i := strings.LastIndex(base, ".tmp-"); i > 0 {
			base = base[:i]
		}
		return sessionUUID.MatchString(base)
	}
	if rest, ok := strings.CutPrefix(s, "subcmd."); ok {
		// <channel>.subcmd.<n> (launcher writes, extension consumes).
		base := rest
		if trimmed, ok := strings.CutSuffix(rest, ".tmp"); ok {
			base = trimmed
		}
		return allDigits(base)
	}
	return false
}

var knownTabControlSuffixes = []string{
	"open", "theme", "model", "mcp", "mcp.read", "mcp-state", "mcp-sync", "cards", "state",
	"subs", "look", "look.read", "fold", "fold.read", "cue", "list", "catalog", "insert",
	"insert.read", "role", "id", "history", "toggle", "watch", "activity", "peek", "query",
	"answer", "tree", "library",
}

func isAtomicTempOf(name string, known []string) bool {
	for _, suffix := range known {
		if strings.HasPrefix(name, suffix+".tmp") {
			rest := strings.TrimPrefix(name, suffix+".tmp")
			if rest == "" {
				return true
			}
			if strings.HasPrefix(rest, "-") && len(rest) > 1 {
				for _, r := range rest[1:] {
					if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-' || r == '_' || r == '.' {
						continue
					}
					return false
				}
				return true
			}
		}
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// reclaimStaleControlDirs recovers control directories from dead launcher
// windows in this user's temp directory. A directory is removed only when its
// owner.json proves the owning launcher dead and its roster has no surviving
// managed tab process. A live launcher, a held lock, an ownerless directory
// (legacy or unproven) or a directory with a live child keeps every file.
// Errors for one directory never stop cleanup of the rest.
func reclaimStaleControlDirs(root string, self int, keep string) {
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), controlDirPrefix) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		info, err := entry.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		if keep != "" && samePath(path, keep) {
			continue
		}
		if controlDirOwnerLive(path, self) {
			continue
		}
		if _, hasOwner := readControlOwner(path); !hasOwner {
			// Directories created before owner.json existed cannot prove
			// their launcher is gone; fail closed instead of deleting a
			// directory a live legacy window may still be using.
			continue
		}
		lock, err := openControlLock(path)
		if err != nil {
			// Busy or inaccessible: another live process may still use it.
			continue
		}
		if _, err := os.Stat(filepath.Join(path, rosterFile)); err == nil {
			if _, ok := readRosterFile(path); !ok {
				// A corrupt roster may still describe live tabs. Fail
				// closed rather than removing a directory in use.
				_ = lock.Close()
				continue
			}
		} else if !os.IsNotExist(err) {
			_ = lock.Close()
			continue
		}
		_, _, live := reconcileRosterInDir(path)
		if live {
			// Keep the directory for the surviving managed process, but
			// reclaim dead serial files left behind by crashed siblings.
			cleanupStaleSerialFiles(path, liveRosterSerials(path))
			_ = lock.Close()
			continue
		}
		_ = lock.Close()
		cleanupControlDir(path)
	}
}

// controlDirOwnerLive checks owner.json plus process start identity so a
// reused PID of an unrelated live process cannot keep a stale directory alive
// forever (and the unrelated process is never touched).
func controlDirOwnerLive(dir string, self int) bool {
	owner, ok := readControlOwner(dir)
	if !ok {
		return false
	}
	if owner.PID == self {
		return true
	}
	alive, known := pidAliveExact(owner.PID)
	if !alive {
		return false
	}
	if !known || owner.Started == 0 {
		return true
	}
	started, have := processStartTime(owner.PID)
	if !have {
		return true
	}
	return absDuration(started.Sub(time.Unix(0, owner.Started))) < 2*time.Second
}

// processStartTime exposes the platform process creation time for identity
// comparisons. Reused PIDs have a different start time.
func processStartTime(pid int) (time.Time, bool) {
	return processStart(pid)
}

// recordProcessIdentity captures the tab process creation time when the OS
// exposes it, for roster ownership checks on a later launch.
func recordProcessIdentity(t *tab) {
	if t == nil || t.process == nil || t.process.Pid <= 0 {
		return
	}
	if started, ok := processStartTime(t.process.Pid); ok {
		t.processStarted = started
	}
}

func pidAliveExact(pid int) (alive, known bool) {
	if pid <= 0 {
		return false, true
	}
	return processAliveResult(pid)
}

// processMatchesTab reports whether the PID recorded for a roster entry still
// belongs to the process that started the tab. When no start time is recorded
// (older roster or synthetic tests), a live PID is treated as the managed
// process: never misclassify an unrelated live process and never kill it.
func processMatchesTab(pid int, started time.Time) (alive, same bool) {
	alive, known := pidAliveExact(pid)
	if !known {
		return true, true
	}
	if !alive {
		return false, false
	}
	if started.IsZero() {
		return true, true
	}
	now, ok := processStartTime(pid)
	if !ok {
		return true, true
	}
	return true, absDuration(now.Sub(started)) < 2*time.Second
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// readRosterFile loads roster.json without creating it. Missing or corrupt
// files yield no document so reconciliation leaves them alone.
func readRosterFile(dir string) (rosterDoc, bool) {
	data, err := os.ReadFile(filepath.Join(dir, rosterFile))
	if err != nil || len(data) > 4*1024*1024 || !json.Valid(data) {
		return rosterDoc{}, false
	}
	var doc rosterDoc
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 || doc.Tabs == nil {
		return rosterDoc{}, false
	}
	return doc, true
}

func writeRosterFile(dir string, doc rosterDoc) (string, bool) {
	data, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	path := filepath.Join(dir, rosterFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return "", false
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		if err := os.WriteFile(path, data, 0600); err != nil {
			return "", false
		}
	}
	return string(data), true
}

func clearRosterEntry(entry *rosterEntry) {
	entry.PID = 0
	entry.Serial = 0
	entry.Started = 0
	entry.Dormant = true
}

// rosterEntryStale detects stale entries left by a crash: dead PID, a PID now
// belonging to another process, a dormant entry still carrying runtime state,
// or a non-dormant entry with no process.
func rosterEntryStale(entry rosterEntry) bool {
	if entry.Dormant {
		return entry.PID != 0 || entry.Serial != 0 || entry.Started != 0
	}
	if entry.PID <= 0 {
		return true
	}
	alive, same := processMatchesTab(entry.PID, timeFromUnixNano(entry.Started))
	return !alive || !same
}

func timeFromUnixNano(ns int64) time.Time {
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// reconcileRosterInDir repairs one roster.json in place and reports whether
// stale entries were repaired, whether any managed process remains live, and
// the new encoded document for app-level dedupe.
func reconcileRosterInDir(dir string) (encoded string, changed, live bool) {
	doc, ok := readRosterFile(dir)
	if !ok {
		return "", false, false
	}
	for i := range doc.Tabs {
		entry := &doc.Tabs[i]
		if rosterEntryStale(*entry) {
			clearRosterEntry(entry)
			changed = true
			continue
		}
		if !entry.Dormant && entry.PID > 0 {
			live = true
		}
	}
	if !changed {
		return "", false, live
	}
	encoded, ok = writeRosterFile(dir, doc)
	if !ok {
		return "", true, live
	}
	return encoded, true, live
}

// publishLivePendingRoster records processes that survived shutdown so the
// next launch preserves this window's control directory instead of reclaiming
// it as a crash leftover.
func (a *app) publishLivePendingRoster(pending []*tab) {
	if a.controlDir == "" {
		return
	}
	doc := rosterDoc{Version: 1, Folder: a.folder, Tabs: []rosterEntry{}}
	for _, t := range pending {
		if t == nil || t.process == nil || t.process.Pid <= 0 {
			continue
		}
		if tabProcessDone(t) || processTreeStopped(t) {
			continue
		}
		if !samePath(filepath.Dir(t.channel), a.controlDir) {
			continue
		}
		var started int64
		if !t.processStarted.IsZero() {
			started = t.processStarted.UnixNano()
		}
		entry := rosterEntry{
			Number:  t.number,
			ID:      t.id,
			PID:     t.process.Pid,
			Name:    t.customName,
			Title:   t.name,
			Buddy:   t.buddy,
			Serial:  tabChannelSerial(t.channel),
			Started: started,
		}
		doc.Tabs = append(doc.Tabs, entry)
	}
	if encoded, ok := writeRosterFile(a.controlDir, doc); ok {
		a.rosterLast = encoded
	}
}

// reconcileStaleRoster repairs roster.json for this window at startup/recovery.
// It is idempotent; a second call changes nothing.
func (a *app) reconcileStaleRoster() {
	if a.controlDir == "" {
		return
	}
	if encoded, changed, _ := reconcileRosterInDir(a.controlDir); changed && encoded != "" {
		a.rosterLast = encoded
	}
}

// cleanupStaleWindowLocks removes stale window lock files and their ephemeral
// presence/jump/tmp sidecars after the owning window is gone. It only removes
// files for slots whose OS lock can be acquired; a live window's lock fails
// busy and is never touched.
func cleanupStaleWindowLocks(dir, keepFile string) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".lock") {
			continue
		}
		base := strings.TrimSuffix(name, ".lock")
		if !isWindowSlot(base) {
			continue
		}
		slot := filepath.Join(dir, base)
		if keepFile != "" && samePath(slot, keepFile) {
			continue
		}
		f, err := lockSlot(slot)
		if err != nil {
			continue
		}
		_ = os.Remove(slot + ".presence")
		_ = os.Remove(slot + ".jump")
		_ = os.Remove(slot + ".tmp")
		removeLockedFile(filepath.Join(dir, name), f)
	}
}

// cleanupStaleSessionLocks removes session-<uuid>.lock files that no live
// launcher holds. An active tab keeps its claim lock open, so lockSlot fails
// busy. Unlocked leftovers from crashed windows or closed tabs are removed so
// the next claim cannot be confused by stale lock files.
func cleanupStaleSessionLocks(dir string) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "session-") || !strings.HasSuffix(name, ".lock") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, "session-"), ".lock")
		if !sessionUUID.MatchString(id) {
			continue
		}
		slot := filepath.Join(dir, "session-"+id)
		f, err := lockSlot(slot)
		if err != nil {
			continue
		}
		removeLockedFile(filepath.Join(dir, name), f)
	}
}

// removeLockedFile unlinks a lock file while its flock is still held on Unix.
// Windows cannot remove an open file, so it closes first and then removes.
// The lock is always closed exactly once.
func removeLockedFile(path string, f *os.File) {
	if err := os.Remove(path); err == nil || runtime.GOOS != "windows" {
		_ = f.Close()
		return
	}
	_ = f.Close()
	_ = os.Remove(path)
}

// cleanupStaleTreeLock removes an abandoned tree.json lock/temp left by a
// crashed editor. Active editors hold a fresh lock and clean it within one
// operation; the existing protocol already treats locks older than 30s as
// abandoned, so startup applies the same cutoff.
func cleanupStaleTreeLock(sessionDir string) {
	if sessionDir == "" {
		return
	}
	file := treeFileFor(sessionDir)
	if info, err := os.Stat(file + ".lock"); err == nil && time.Since(info.ModTime()) > 30*time.Second {
		_ = os.Remove(file + ".lock")
	}
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		return
	}
	prefix := filepath.Base(file) + ".tmp-"
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, err := entry.Info()
		if err == nil && time.Since(info.ModTime()) > 30*time.Second {
			_ = os.Remove(filepath.Join(filepath.Dir(file), entry.Name()))
		}
	}
}

// reconcileStaleWorkspaceLocks inspects the state directory after this window
// has opened its own slot. It removes lock leftovers for window slots and
// session claims that no live process holds. Active locks fail busy and stay.
func (a *app) reconcileStaleWorkspaceLocks() {
	if a.storage == nil {
		return
	}
	dir := filepath.Dir(a.storage.file)
	cleanupStaleWindowLocks(dir, a.storage.file)
	cleanupStaleSessionLocks(dir)
}

// cleanupStaleSerialFiles removes control files for serials that a dead
// launcher left behind and that no current roster entry references. The live
// window's own serials are always protected, and only names matching the
// control file naming convention are removed.
func cleanupStaleSerialFiles(dir string, liveSerials map[int]bool) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		serial := controlEntrySerial(name)
		if serial <= 0 || liveSerials[serial] {
			continue
		}
		if !safeControlEntry(name) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}

func controlEntrySerial(name string) int {
	idx := strings.Index(name, ".close")
	if idx <= 0 {
		return 0
	}
	head := name[:idx]
	n := 0
	for _, r := range head {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
		if n <= 0 {
			return 0
		}
	}
	return n
}

// liveRosterSerials returns the serials owned by non-dormant roster entries.
func liveRosterSerials(dir string) map[int]bool {
	out := map[int]bool{}
	doc, ok := readRosterFile(dir)
	if !ok {
		return out
	}
	for _, entry := range doc.Tabs {
		if !entry.Dormant && entry.Serial > 0 {
			out[entry.Serial] = true
		}
	}
	return out
}

// pollStaleSerialFiles throttles the background sweep: late extension writes
// for a closed serial are still reclaimed, without scanning controlDir on
// every 120 ms tick.
func (a *app) pollStaleSerialFiles(now time.Time) {
	if a.controlDir == "" {
		return
	}
	if !a.serialSweepAt.IsZero() && now.Sub(a.serialSweepAt) < 2*time.Second {
		return
	}
	a.removeStaleSerialFiles()
}

// removeStaleSerialFiles removes leftovers written for earlier serials after a
// tab closed. It never touches serials of active tabs.
func (a *app) removeStaleSerialFiles() {
	if a.controlDir == "" {
		return
	}
	a.serialSweepAt = time.Now()
	live := map[int]bool{}
	for _, t := range a.tabs {
		if t == nil || t.channel == "" || t.dormant {
			continue
		}
		if !a.controlDirOwned(filepath.Dir(t.channel)) {
			continue
		}
		if serial := tabChannelSerial(t.channel); serial > 0 {
			live[serial] = true
		}
	}
	// Do not delete files for a serial that has a live roster process still
	// winding down but is no longer in a.tabs.
	for serial := range liveRosterSerials(a.controlDir) {
		live[serial] = true
	}
	cleanupStaleSerialFiles(a.controlDir, live)
}
