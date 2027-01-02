package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
)

type event struct {
	t     *tab
	data  []byte
	ended bool
	err   error
	call  func() // work for the UI goroutine
	stamp int64  // producer timestamp when launcher tracing is enabled
}
type tab struct {
	claim        *os.File
	resume       *reservation
	id           string
	caption      string
	dormant      bool
	warming      bool   // started by the background prewarm queue; stay quiet until settled
	cachedBuddy  bool   // Buddy was started from the checkpoint's cached session directory
	failed       bool   // its process ended on an error in this window; not restarted on its own
	missingModel string // saved session model OMP could not restore on exit
	closing      bool   // OMP acknowledged a close request
	role         string // the role its conversation carries, as the extension reports it
	// A new tab's first start passes its role/model/effort to OMP.
	launchRole, launchModel, launchEffort string
	visited                               uint64
	channel                               string
	ownerDir                              string
	detailFocus                           string
	cardFocus                             string // selected fold card ref, for the local Ctrl+O
	cardHover                             string // mouse-hovered fold card ref, borderless highlight
	cards                                 *cardIndex
	frameCards                            *cardIndex // card index that produced the rows in frames
	flashAt                               time.Time  // arrival time of background unread/message/error flash
	foldView                              *foldAnchor
	foldProgress                          time.Time // last full-ring write that advanced history during a replay
	foldReplay                            time.Time // last ED3 clear seen while a fold anchor is pinned
	dock                                  dockLayout
	subs                                  subsState
	mcpLoaded                             []string
	stateRaw                              string
	stateSeq                              uint64
	attentionSeq                          uint64    // trigger order for Ctrl+Q pending priority
	fill                                  int       // scrollback rows shown above the live screen at the bottom
	evicted                               int       // scrollback rows dropped from a full ring so far
	hist                                  histTrack // scrollback push/eviction counter
	hits                                  scanCache // cached plain rows for card navigation
	scroll                                int
	rebuild                               []markRow // end of the history OMP cleared to replay while the user reads
	rebuildUntil                          time.Time
	rebuildAt                             time.Time
	ctrlOReplay                           time.Time
	reading                               *readingAnchor
	scrollEsc                             time.Time
	watch                                 string
	fresh                                 bool
	girlChatted                           bool
	closeSent, confirm                    time.Time
	draft                                 bool // extension reports unsent composer text
	label
	process        *os.Process
	processStarted time.Time
	tree           processTree
	p              pty.Pty
	vt             *cvt.Emulator
	modes          map[int]bool
	// Keyboard forms the program inside asked for (kitty flags, xterm level).
	keyFlags  []int
	otherKeys int
	// Last values OMP set. The active tab's reach the terminal if configured.
	windowTitle, progress, cursor string

	out     chan []byte
	done    chan struct{}
	started time.Time
	painted bool
	// attached is true while the tab is in app.tabs; the UI goroutine sets it
	// on insertion and clears it on removal so output flushes avoid scanning
	// the whole slice for every batched PTY chunk.
	attached  bool
	ready     bool   // extension reported session_start (state beacon or session id)
	hintShown string // load hint currently painted in the pane
	// Overflow input kept in order when the PTY stops reading. The UI
	// goroutine must never block on a stuck child process.
	pendingMu    sync.Mutex
	pending      [][]byte
	pendingBytes int
	// sendDropped and sendDroppedBytes count chunks discarded because the
	// non-blocking backlog bound was exceeded; the UI reports them.
	sendDropped      int
	sendDroppedBytes int
	wake             chan struct{}
}
type app struct {
	storage                   *workspace
	booting                   bool
	cycle                     []*tab
	cycleUntil                time.Time
	visits                    uint64
	attentionSeq              uint64
	attentionAnchor           *tab
	attentionVisited          map[*tab]uint64
	attentionKeepAnchor       bool
	side                      sidebar
	total                     int
	fullH                     int // complete terminal height, including the top bar
	sel                       *selection
	activity                  activityBar
	clipboard                 func(string) error
	copiedUntil               time.Time
	controlDir                string
	controlPID                int
	controlStarted            time.Time
	controlLock               *os.File
	serialSweepAt             time.Time
	serial                    int
	subSerial                 int
	closeDown                 *tab
	foldDown                  *tab
	foldID                    string
	exe, cwd, folder, config  string
	self, admin               string   // this launcher, and admin.mode for the tabs
	settings                  settings // as in omp-tabs.yml
	page                      *settingsPage
	settingsFile              string
	settingsStamp             string
	settingsCheck             time.Time
	adminSocket               string // where a tab's Administrator channel reaches this launcher; Linux only
	prompts                   []*prompt
	shown                     *prompt
	pasting, pasteThrough     bool // a paste is under way, and it began in the tab
	pastePrompt               *prompt
	imeCRPending              bool // last marked composer text ended in a bare CR
	tabs                      []*tab
	keys                      *keymap
	held                      map[int]*tab // where each key now down was sent
	forward                   forwarding
	outer                     outerTerminal
	find                      *findState
	pendingSub                *pendingSubOpen
	hits                      []hit
	barRowHits                [][]hit
	current, w, h, first      int
	frames                    []string
	barFrames                 []string
	paneLines                 []string
	paneLineW                 []int
	outBuf                    strings.Builder
	cursorRow, cursorCol      int
	cursorVis, cursorValid    bool
	animNow                   time.Time
	lastBarAnim               time.Time
	barGlideFrom, barGlideTo  int
	barGlideStart             time.Time
	barGlideActive            bool
	lastRuleFrom, lastRuleTo  int
	lastRuleValid             bool
	active                    *tab
	events                    chan event
	chimes                    chan string
	dirty, barDirty, clickBar bool
	barHover                  int
	barHoverSet               bool
	dragSource                *tab
	dragMoved                 bool
	dragTarget                int
	notice                    string
	until                     time.Time
	flash                     string
	flashStyle                string
	flashUntil                time.Time
	closed                    []closedTab
	prewarmSince              time.Time               // first tick after the current tab painted
	prewarmAt                 time.Time               // next time the slow loader may start a restored tab
	prewarmTabs               []*tab                  // restored tabs currently warming in the background
	prewarmWide               bool                    // a warming tab reached readiness, allowing two at once
	prewarmRetries            map[string]prewarmRetry // ownership-scan backoff per restored tab
	buddyPending              bool                    // cached Buddy launch deferred past the first frame
	buddyRetryAt              time.Time               // next background Buddy start retry
	buddyStartFailures        int                     // consecutive background Buddy start failures
	checkpointDue             time.Time               // debounced selectTab checkpoint deadline
	consoleGate               *eventGate              // buffers tab output until the terminal answers its keyboard query
	themeLoadStarted          bool                    // background initial OMP config/theme load was scheduled
	themeLoadPending          bool
	themeLoadSeq              uint64
	rename                    *renameState
	switcher                  *switcherState
	modelPick                 *modelPickerState
	menu                      *tabMenuState
	replace                   *tabReplaceConfirm
	replaceApproved           *tab // victim the user explicitly approved replacing
	barClick                  *tab
	barClickX, barClickY      int
	barClickAt                time.Time
	scrollCols                int            // right-hand scrollbar strip reserved columns
	scrollDrag                *scrollBarDrag // active pointer capture while dragging the thumb
	scrollHover               bool           // pointer rests on the visible track

	buddySessionDir   string // OMP session directory that owns buddy.json
	buddyDir          string // <sessionDir>/.omp-tabs-buddy
	buddy             buddyConfig
	buddyLoaded       bool
	buddyBootstrapped bool
	buddyResetPending bool
	buddyPurgePending bool
	buddyReturn       *tab
	retiring          map[*tab]*retireJob
	rosterLast        string
	barLayout         barLayoutCache
	barLayoutGen      uint64
	girl              girlStage
	ompCfg            ompAppearanceConfig
	runtimeTheme      *runtimeThemeReport
	themes            []themeEntry
	themeStamp        string
	appliedThemeKey   string
	trace             *tracer
}

// eventGate holds restored tab events until the outer terminal answers the
// launcher's startup keyboard query (or the short reply window expires). Console
// bytes are still parsed immediately so the reply reaches the outer terminal.
type eventGate struct {
	deadline time.Time
	seen     []byte
	pending  []event
}

// Keep both sides of each PTY serviced even when another tab has focus.
// The single UI goroutine owns all emulators and tab selection.
func (t *tab) pump(cmd *pty.Cmd, events chan<- event) {
	go t.writeLoop(func(b []byte) error {
		_, err := t.p.Write(b)
		return err
	})
	go func() {
		// Responses to terminal queries such as cursor position and device attributes.
		buf := make([]byte, 4096)
		for {
			n, err := t.vt.Read(buf)
			if n > 0 {
				t.send(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 32768)
		for {
			n, err := t.p.Read(buf)
			if n > 0 {
				events <- event{t: t, data: bytes.Clone(buf[:n]), stamp: traceStamp()}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		close(t.done)
		events <- event{t: t, ended: true, err: err, stamp: traceStamp()}
		_ = t.p.Close()
	}()
}

// maxSendBacklog bounds unsent input when a PTY write cannot proceed. A
// single larger paste is still queued once; later chunks wait for the drain.
const maxSendBacklog = 8 << 20

// send queues input for the tab's PTY without blocking the UI. It returns
// false when the chunk was dropped: the session is closed, or the pending
// backlog already holds data and accepting the chunk would exceed
// maxSendBacklog. A single paste larger than the bound is still queued once
// when the backlog is empty. Dropped chunks are counted so the UI can report
// them instead of losing input silently.
func (t *tab) send(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if t.done != nil {
		select {
		case <-t.done:
			return false
		default:
		}
	}
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	// Once the channel is full, keep all following chunks behind the
	// overflow queue so input order is preserved.
	if len(t.pending) == 0 {
		select {
		case t.out <- bytes.Clone(data):
			return true
		default:
		}
	}
	if t.pendingBytes > 0 && t.pendingBytes+len(data) > maxSendBacklog {
		t.sendDropped++
		t.sendDroppedBytes += len(data)
		return false
	}
	t.pending = append(t.pending, bytes.Clone(data))
	t.pendingBytes += len(data)
	if t.wake != nil {
		select {
		case t.wake <- struct{}{}:
		default:
		}
	}
	return true
}

// takeSendDropped returns and clears the overflow counters for this tab.
func (t *tab) takeSendDropped() (chunks, bytes int) {
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	chunks, bytes = t.sendDropped, t.sendDroppedBytes
	t.sendDropped, t.sendDroppedBytes = 0, 0
	return chunks, bytes
}

func (t *tab) takePending() [][]byte {
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	pending := t.pending
	t.pending = nil
	t.pendingBytes = 0
	return pending
}

// drainOut writes everything currently queued without waiting for new input.
// Older channel chunks go first, then the overflow queue in arrival order.
func (t *tab) drainOut(write func([]byte) error) error {
	for {
		select {
		case b := <-t.out:
			if err := write(b); err != nil {
				return err
			}
		default:
			for _, b := range t.takePending() {
				if err := write(b); err != nil {
					return err
				}
			}
			return nil
		}
	}
}

func (t *tab) writeLoop(write func([]byte) error) {
	for {
		if err := t.drainOut(write); err != nil {
			return
		}
		select {
		case <-t.done:
			return
		case b := <-t.out:
			if err := write(b); err != nil {
				return
			}
		case <-t.wake:
		}
	}
}

func (a *app) spawn() error { return a.openTab(newID()) }

func (a *app) openTab(id string) error {
	if !sessionUUID.MatchString(id) {
		return errors.New("invalid session ID")
	}
	for i, t := range a.tabs {
		if t.id == id {
			a.selectTab(i)
			return nil
		}
	}
	if owned, err := a.ownedElsewhere(id); err != nil {
		return fmt.Errorf(local("无法检查会话占用（I/O 错误）：%w", "Could not check session ownership (I/O error): %w"), err)
	} else if owned {
		return errors.New(local("会话已在另一个窗口打开", "Session open in another window"))
	}
	victim, confirmed, pending, err := a.guardTabLimit(func() error { return a.openTab(id) })
	if err != nil || pending {
		return err
	}
	t := &tab{id: id, label: label{number: a.ordinaryTabCount() + 1}}
	if err := a.startTab(t); err != nil {
		return err
	}
	if a.placeNewTab(t, victim, confirmed) < 0 {
		a.discardStartedTab(t)
		return errors.New(local("无法替换标签，请重试", "Could not replace the tab. Try again."))
	}
	return nil
}

// openTabInBackground wakes a dormant tab or opens a saved historical session
// without stealing focus from the active tab. Used by Buddy's message_session
// and create_session; a non-empty model/effort is passed to OMP only for a
// brand-new session's first start.
func (a *app) openTabInBackground(id, model, effort string) error {
	if !sessionUUID.MatchString(id) {
		return errors.New("invalid session ID")
	}
	for _, t := range a.tabs {
		if t.id != id {
			continue
		}
		if !t.dormant {
			return nil
		}
		if owned, err := a.ownedElsewhere(id); err != nil {
			return fmt.Errorf(local("无法检查会话占用（I/O 错误）：%w", "Could not check session ownership (I/O error): %w"), err)
		} else if owned {
			return errors.New(local("会话已在另一个窗口打开", "Session open in another window"))
		}
		if err := a.startTab(t); err != nil {
			return err
		}
		t.dormant = false
		t.failed = false
		a.checkpoint()
		a.barDirty, a.dirty = true, true
		return nil
	}
	if owned, err := a.ownedElsewhere(id); err != nil {
		return fmt.Errorf(local("无法检查会话占用（I/O 错误）：%w", "Could not check session ownership (I/O error): %w"), err)
	} else if owned {
		return errors.New(local("会话已在另一个窗口打开", "Session open in another window"))
	}
	if a.ordinaryTabCount() >= maxOpenTabs {
		return tabLimitError()
	}
	t := &tab{id: id, label: label{number: a.ordinaryTabCount() + 1}, launchModel: model, launchEffort: effort}
	if err := a.startTab(t); err != nil {
		return err
	}
	t.attached = true
	a.tabs = append(a.tabs, t)
	a.renumberTabs()
	a.checkpoint()
	a.clearBarHits()
	a.barDirty, a.dirty = true, true
	return nil
}

func (a *app) tabConfigFile() string {
	mode := a.settings.queueMode()
	if (mode == "all" || mode == "one-at-a-time") && a.controlDir != "" {
		if base, err := os.ReadFile(a.config); err == nil {
			out := string(base)
			if out != "" && !strings.HasSuffix(out, "\n") {
				out += "\n"
			}
			out += "steeringMode: " + mode + "\nfollowUpMode: " + mode + "\n"
			path := filepath.Join(a.controlDir, "omp-overlay-"+mode+".yml")
			tmp := path + ".tmp"
			if err := os.WriteFile(tmp, []byte(out), 0600); err == nil {
				if err := os.Rename(tmp, path); err == nil {
					return path
				}
				_ = os.Remove(tmp)
			}
		}
	}
	return a.config
}

// tabCommandArgs builds the fixed OMP arguments for a tab and the matching
// OMP_TABS_OVERLAY environment entry. External extensions compare the --config
// value with OMP_TABS_OVERLAY to recognize omp-tabs' own overlay, including the
// generated queue-mode one, instead of a temporary config.
func (a *app) tabCommandArgs(t *tab) (args []string, overlayEnv string) {
	overlay := a.tabConfigFile()
	args = []string{"--session-id=" + t.id, "--config", overlay, "--extension", filepath.Join(filepath.Dir(a.config), "omp-tabs-host.ts")}
	return args, "OMP_TABS_OVERLAY=" + overlay
}

func (a *app) startTab(t *tab) error {
	if err := a.awaitRetirement(t.id); err != nil {
		return fmt.Errorf(local("无法终止旧会话进程：%w", "Could not stop previous session process: %w"), err)
	}
	claim, err := a.storage.claim(t.id)
	if err != nil {
		return fmt.Errorf(local("无法独占会话：%w", "Cannot claim session: %w"), err)
	}
	defer func() {
		if claim != nil && t.claim != claim {
			_ = claim.Close()
		}
	}()
	p, err := pty.New()
	if err != nil {
		return err
	}
	if err = p.Resize(a.w, a.h); err != nil {
		p.Close()
		return err
	}
	// OMP treats an existing UUID as --resume, never --restore. An unused
	// UUID opens an empty tab regardless of the autoResume setting.
	a.serial++
	channel := filepath.Join(a.controlDir, fmt.Sprintf("%d.close", a.serial))
	roleArgs, roleEnv := t.launchExtras()
	baseArgs, overlayEnv := a.tabCommandArgs(t)
	cmd := p.Command(a.exe, append(baseArgs, roleArgs...)...)
	cmd.Dir = a.cwd
	env := slices.DeleteFunc(os.Environ(), func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		return strings.EqualFold(name, "OMP_TABS_ADMIN") || strings.EqualFold(name, "OMP_TABS_EXE") || strings.EqualFold(name, "OMP_TABS_ADMIN_SOCKET") || strings.EqualFold(name, "OMP_TABS_ROLE") || strings.EqualFold(name, "OMP_TABS_APPEARANCE") || strings.EqualFold(name, "OMP_TABS_BUDDY") || strings.EqualFold(name, "OMP_TABS_BUDDY_DIR")
	})
	cmd.Env = append(env, "OMP_TABS_ACTIVE=1", "OMP_TABS_WORKSPACE=1", "OMP_TABS_OMP="+a.exe, overlayEnv, "OMP_TABS_CHANNEL="+channel, "OMP_TABS_FOLDS=1", "OMP_TABS_LANG="+uiLanguage)
	if a.chimes != nil {
		cmd.Env = append(cmd.Env, "OMP_TABS_CHIMES=1")
	}
	cmd.Env = append(cmd.Env, "OMP_TABS_APPEARANCE="+string(a.settings.look()))
	cmd.Env = append(cmd.Env, roleEnv...)
	cmd.Env = append(cmd.Env, a.tabExtraEnv(t)...)
	// The extension gives each conversation its own interactive terminals and,
	// with admin.mode set, its own Administrator channel.
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		mode := a.admin
		if mode != "ask" && mode != "bypass" {
			mode = "off"
		}
		cmd.Env = append(cmd.Env, "OMP_TABS_ADMIN="+mode, "OMP_TABS_EXE="+a.self)
	}
	if a.adminSocket != "" {
		cmd.Env = append(cmd.Env, "OMP_TABS_ADMIN_SOCKET="+a.adminSocket)
	}
	if err = cmd.Start(); err != nil {
		p.Close()
		return err
	}
	t.process = cmd.Process
	t.processStarted = time.Now()
	recordProcessIdentity(t)
	if err = attachProcessTree(t); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		p.Close()
		return fmt.Errorf(local("无法跟踪会话进程：%w", "Cannot track session process: %w"), err)
	}
	afterStart(p)
	t.claim = claim
	// The conversation records its role; later starts resume it as is.
	t.launchRole, t.launchModel, t.launchEffort = "", "", ""
	t.p = p
	t.vt = cvt.NewEmulator(a.w, a.h)
	t.evicted = 0
	t.hist = histTrack{}
	t.modes = map[int]bool{}
	t.keyFlags, t.otherKeys = nil, 0
	t.windowTitle, t.progress, t.cursor = "", "", ""
	t.out = make(chan []byte, 128)
	t.pendingMu.Lock()
	t.pending, t.pendingBytes = nil, 0
	t.pendingMu.Unlock()
	t.wake = make(chan struct{}, 1)
	t.done = make(chan struct{})
	t.started = time.Now()
	t.ready = false
	t.hintShown = ""
	t.dormant, t.failed = false, false
	t.channel = channel
	t.ownerDir = a.controlDir
	t.cards, t.frameCards, t.cardFocus, t.cardHover, t.detailFocus, t.foldView = nil, nil, "", "", "", nil
	t.foldProgress, t.foldReplay = time.Time{}, time.Time{}
	t.cancelReadingReplay()
	t.stateRaw, t.stateSeq = "", 0
	t.attentionSeq = 0
	t.working, t.stateWaiting = false, false
	t.draft = false
	t.stateError, t.stateMessage, t.unread = false, false, false
	t.vt.SetScrollbackSize(4096)
	t.trackHistory()
	t.vt.SetCallbacks(cvt.Callbacks{
		Bell: func() {
			if t != a.active {
				t.unread = true
				t.flashAt = time.Now()
				a.touchAttention(t)
				a.barDirty = true
			}
			a.notify(t, "\x07")
		},
		EnableMode:  func(m ansi.Mode) { t.modes[m.Mode()] = true },
		DisableMode: func(m ansi.Mode) { delete(t.modes, m.Mode()) },
	})
	a.listen(t)
	t.pump(cmd, a.events)
	a.writeRoster()
	return nil
}

const (
	loadHintStartLimit   = 2 * time.Second
	loadHintRestoreLimit = 10 * time.Second
)

// loadHint is the one-line status shown while the active tab starts or
// resumes its session. It clears once the extension reports session_start,
// and disappears after a timeout so a broken extension cannot leave it on
// screen forever.
func (t *tab) loadHint(now time.Time) string {
	if t == nil || t.dormant || t.ready || t.started.IsZero() {
		return ""
	}
	age := now.Sub(t.started)
	if !t.painted {
		if age >= loadHintStartLimit {
			return ""
		}
		return local("正在启动 OMP…", "Starting OMP…")
	}
	if age >= loadHintRestoreLimit {
		return ""
	}
	return local("正在恢复会话…", "Restoring session…")
}

// retitle reads the run state and name OMP keeps in its window title.
func (a *app) retitle(t *tab, raw string) {
	name, busy, wait := title(raw, a.folder)
	t.windowTitle = clean(raw)
	if t.name == name && t.busy == busy && t.waiting == wait {
		return
	}
	wasWaiting := t.waiting
	newlyUnread := false
	if a.active != t && t.stateSeq == 0 && !t.warming && ((t.busy && !busy) || wait) {
		// Fallback for hosts without a .state beacon; once the beacon has
		// reported anything, done/error/message come from it exclusively.
		if !t.unread {
			t.unread = true
			t.flashAt = time.Now()
			newlyUnread = true
		}
	}
	prevName := t.name
	t.name, t.busy, t.waiting = name, busy, wait
	if prevName != name {
		a.invalidateBarLayout()
		a.writeRoster()
	}
	if !t.warming && ((wait && !wasWaiting) || newlyUnread) {
		a.touchAttention(t)
	}
	if busy || wait {
		t.scrollEsc = time.Time{}
	}
	a.barDirty = true
	if a.switcher != nil {
		a.dirty = true
	}
}

// closeOverlays dismisses transient overlays that own keyboard input. Tab
// selection, exit and removals call it so a stale panel can never keep
// swallowing keys after the tab it belonged to is gone.
func (a *app) closeOverlays() {
	a.closeSettings()
	a.closeSwitcher()
	a.closeTabMenu()
	a.closeModelPicker()
	a.cancelRename()
}

func (a *app) selectTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.closeOverlays()
	if t := a.tabs[i]; t.dormant {
		if t.missingModel != "" {
			a.openModelPicker(t, t.missingModel)
			return
		}
		if owned, err := a.ownedElsewhere(t.id); err != nil {
			a.alert(local("无法检查会话占用（I/O 错误）：", "Could not check session ownership (I/O error): ") + err.Error())
			return
		} else if owned {
			a.alert(local("会话已在另一个窗口打开", "Session open in another window"))
			return
		}
		if err := a.startTab(t); err != nil {
			t.failed, t.stateError = true, true
			if lockBusyErr(err) || errors.Is(err, lockBusy) {
				a.alert(local("会话被占用（锁忙）：", "Session is busy (lock held): ") + err.Error())
			} else {
				a.alert(local("启动失败：", "Failed to start: ") + err.Error())
			}
			return
		}
	}
	a.finishWarming(a.tabs[i])
	keepAnchor := a.attentionKeepAnchor
	a.attentionKeepAnchor = false
	if !keepAnchor {
		a.clearAttentionTour()
	}
	a.deselect()
	if a.find != nil && a.find.tab != a.tabs[i] {
		a.closeFind()
	}
	if a.active != nil {
		a.active.scrollEsc = time.Time{}
		a.active.subs.closeView()
	}
	if a.pendingSub != nil && a.pendingSub.tab != a.tabs[i] {
		a.pendingSub = nil
	}
	if a.active != nil && a.active != a.tabs[i] {
		a.focus(false)
		if a.tabs[i].buddy && !a.active.buddy {
			a.buddyReturn = a.active
		}
	}
	if a.barRows() > 1 && a.lastRuleValid && subMotionMode(a.settings.appearance.Motion) != "off" && a.active != a.tabs[i] {
		a.barGlideFrom, a.barGlideTo = a.lastRuleFrom, a.lastRuleTo
		a.barGlideStart = time.Now()
		a.barGlideActive = true
	}
	a.active = a.tabs[i]
	a.active.scrollEsc = time.Time{}
	a.activity = activityBar{}
	a.current = i
	a.clearBarHits()
	a.active.unread = false
	a.active.stateError = false
	a.active.stateMessage = false
	a.active.flashAt = time.Time{}
	a.active.cardHover = ""
	// Consecutive switches can share a timestamp on Windows VMs.
	// Count selections for ordering. Time only delimits a burst of Ctrl+Q.
	a.visits++
	a.active.visited = a.visits
	a.cycleUntil = time.Time{}
	a.side.focus = false
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.syncPanelCursor()
	a.frames = nil
	a.barFrames = nil
	a.cursorValid = false
	a.dirty = true
	a.barDirty = true
	a.focus(true)
	a.scheduleCheckpoint()
}

// scheduleCheckpoint debounces layout writes triggered by tab selection. The
// checkpoint is flushed by the UI tick, by saveLayout/cleanup, so a burst of
// switches costs one write and a busy Windows rename cannot stall the switch.
func (a *app) scheduleCheckpoint() {
	if a.storage == nil || a.booting {
		return
	}
	a.checkpointDue = time.Now().Add(200 * time.Millisecond)
}

// flushCheckpoint writes a pending debounced checkpoint once its deadline has
// passed, or immediately when force is set.
func (a *app) flushCheckpoint(now time.Time, force bool) {
	if a.checkpointDue.IsZero() || (!force && now.Before(a.checkpointDue)) {
		return
	}
	a.checkpointDue = time.Time{}
	a.saveLayout(a.active)
}
func (a *app) action(i int) {
	if i <= jumpTabBase && i >= jumpTabBase-8 {
		if idx := a.ordinaryTabIndex(jumpTabBase - i); idx >= 0 {
			a.selectTab(idx)
		}
		return
	}
	switch i {
	case openSettings:
		a.toggleSettings()
		return
	case findAction:
		a.openFind()
		return
	case prevCard:
		a.moveCardFocus(-1)
		return
	case nextCard:
		a.moveCardFocus(1)
		return
	case toggleSidebar:
		a.togglePanel()
		return
	case recentTab:
		a.switchRecent()
		return
	case reopenTabAction:
		a.reopenClosedTab()
		return
	case switcherAction:
		a.toggleSwitcher()
		return
	case pinTabAction:
		if a.active != nil {
			if idx := slices.Index(a.tabs, a.active); idx >= 0 {
				a.togglePinTab(idx)
			}
		}
		return
	case renameTabAction:
		a.startRename(a.active)
		return
	case moveTabLeftAction:
		a.moveActiveTab(-1)
		return
	case moveTabRightAction:
		a.moveActiveTab(1)
		return
	case closeActive:
		a.requestClose(a.current)
		return
	case ignore:
		return
	case addTab:
		if err := a.spawn(); err != nil {
			a.alert("New tab: " + err.Error())
		}
		return
	case overflowPrev:
		start, end := a.visibleSpan()
		if start > 0 {
			target := max(0, start-max(1, end-start))
			a.first = target
			a.selectTab(target)
		}
		return
	case overflowNext:
		end := a.visibleEnd()
		if end > 0 && end < len(a.tabs) {
			a.first = end
			a.selectTab(end)
		}
		return
	case nextTab:
		i = (a.current + 1) % len(a.tabs)
	case prevTab:
		i = (a.current + len(a.tabs) - 1) % len(a.tabs)
	}
	if i >= 0 && i < len(a.tabs) && a.tabs[i].buddy && a.active == a.tabs[i] {
		// A second click on the active Buddy slot returns to the previous
		// working tab instead of being a no-op.
		if prev := a.buddyReturn; prev != nil && prev != a.tabs[i] && !prev.buddy {
			if idx := slices.Index(a.tabs, prev); idx >= 0 {
				a.selectTab(idx)
				return
			}
		}
	}
	if i != a.current || (a.active != nil && a.subviewActive(a.active)) {
		a.selectTab(i)
	}
}

// reportSendOverflow surfaces any input chunks dropped by a tab's non-blocking
// send bound so queued keystrokes or pastes never vanish silently. Call it
// from the UI goroutine on the periodic tick, before the next paint.
func (a *app) reportSendOverflow() {
	var chunks, bytes int
	for _, t := range a.tabs {
		if t == nil {
			continue
		}
		c, b := t.takeSendDropped()
		chunks += c
		bytes += b
	}
	if chunks == 0 {
		return
	}
	msg := fmt.Sprintf(local("输入积压超过 8 MiB，已丢弃 %d 块（%d 字节）", "Input backlog exceeded 8 MiB; dropped %d chunks (%d bytes)"), chunks, bytes)
	a.alert(msg)
}

func (a *app) alert(s string) {
	a.flash = ""
	a.flashStyle = ""
	a.flashUntil = time.Time{}
	a.notice = clean(s)
	a.until = time.Now().Add(4 * time.Second)
	a.barDirty = true
}

// visibleSpan returns the inclusive-exclusive range of tabs drawn in the bar.
func (a *app) visibleSpan() (int, int) {
	start, end := a.first, a.first
	found := false
	for _, h := range a.hits {
		if h.action < 0 || h.action >= len(a.tabs) {
			continue
		}
		if !found || h.action < start {
			start = h.action
		}
		if !found || h.action+1 > end {
			end = h.action + 1
		}
		found = true
	}
	if !found {
		start = min(max(0, start), len(a.tabs))
		if start < len(a.tabs) {
			end = start + 1
		} else {
			end = start
		}
	}
	return start, end
}

// visibleEnd is the first tab index hidden past the right overflow marker.
func (a *app) visibleEnd() int {
	_, end := a.visibleSpan()
	return end
}
func (a *app) shortcuts() *keymap {
	if a.keys != nil {
		return a.keys
	}
	return defaultKeys
}

// scrollKey resolves the shortcuts whose effect depends on the focus.
func (a *app) scrollKey(seq []byte) int {
	if _, action, bound := a.shortcuts().lookup(seq); bound && scrolls(action) {
		return action
	}
	return 0
}

// OMP's full-screen pages use these for their own navigation: the model
// picker switches kinds with Alt+Left/Right, /tree its graph with Alt+B.
// Alt+Up and Alt+Down have no default binding and always stay OMP's (Alt+↑
// restores a queued message in chat and moves turns on /tree).
func (a *app) owns(c chord) bool {
	if a.replace != nil || a.rename != nil || a.switcher != nil || a.modelPick != nil || a.menu != nil {
		return true
	}
	if a.find != nil {
		return true
	}
	if a.page != nil {
		return true
	}
	if c == (chord{'c', ctrlMod}) && a.sel != nil && a.sel.visible() {
		return true
	}
	if a.active == nil || a.active.vt == nil || !a.active.vt.IsAltScreen() || a.side.focus || a.side.open && a.side.width == a.total {
		return false
	}
	return c.mods == altMod && (c.key == keyLeft || c.key == keyRight || c.key == keyUp || c.key == keyDown || c.key == 'b')
}

// typeIn is the launcher's own programmatic input (paste markers and local
// automation). It never carries textStream: programmatic CR/LF keeps its old
// meaning and must not be converted as IME text.
func (a *app) typeIn(b []byte) { a.typeKey(press{seq: b}) }

func (a *app) typeKey(k press) {
	// A bracketed paste can be split at any byte, including a lone Enter.
	// Keep it out of command dispatch even for a single control character.
	if a.pasting && (a.menu != nil || a.rename != nil || a.switcher != nil || a.modelPick != nil) {
		if a.menu != nil {
			return
		}
		if _, ok := findTyped(k.seq); !ok {
			return
		}
	}
	if a.replaceKey(k) {
		return
	}
	if a.renameKey(k) {
		return
	}
	if a.modelPickerKey(k) {
		return
	}
	if a.switcherKey(k) {
		return
	}
	if a.menuKey(k) {
		return
	}
	if a.findKey(k) {
		return
	}
	if a.subKey(k) {
		return
	}
	if a.subKeyParent(k) {
		return
	}
	if a.promptKey(k) {
		return
	}
	if a.settingsKey(k) {
		return
	}
	if a.side.open && a.panelKey(string(k.seq)) {
		return
	}
	scroll := a.scrollKey(k.seq)
	if s := a.sel; s != nil && (s.dragging || s.showing()) {
		step := 0
		switch string(k.seq) {
		case "\x1b[5~", "\x1b[5;1~":
			step = -1
		case "\x1b[6~", "\x1b[6;1~":
			step = 1
		}
		if scroll == pageUp {
			step = -1
		} else if scroll == pageDown {
			step = 1
		}
		if step != 0 {
			s.edge = 0
			a.panSelection(step * a.settings.scrolling.page(a.h))
			return
		}
	}
	if a.sel.visible() {
		if c, _ := readChord(k.seq); c.key == 'c' && c.mods&^shiftMod == ctrlMod {
			a.sel.dragging = false
			if !a.sel.showing() {
				a.deselect()
				return
			}
			a.copySelection()
			return
		}
		a.deselect()
		if isEsc(k.seq) {
			if a.active != nil {
				a.active.scrollEsc = time.Time{}
			}
			return
		}
	}
	t := a.active
	if t.vt.IsAltScreen() {
		t.scrollEsc = time.Time{}
		a.deliver(t, k)
		return
	}
	focused := t.cardFocus != "" && a.cardFocusable(t)
	if focused && isEsc(k.seq) && !a.pasting {
		// Esc drops the card selection first; the next Esc scrolls or reaches OMP.
		a.setCardFocus(t, "")
		return
	}
	if t.scroll > 0 {
		if isEsc(k.seq) {
			arm := !t.busy && !t.waiting && !t.fresh && !t.modes[1000] && !t.modes[1002] && !t.modes[1003]
			a.backToBottom()
			if arm {
				t.scrollEsc = time.Now()
			}
			return
		}
		if scroll == toBottom {
			a.backToBottom()
			return
		}
	}
	switch scroll {
	case pageUp:
		t.scrollEsc = time.Time{}
		if a.pageDetail(":prev") {
			return
		}
		a.scrollBy(a.settings.scrolling.page(a.h))
		return
	case pageDown:
		t.scrollEsc = time.Time{}
		if a.pageDetail(":next") {
			return
		}
		a.scrollBy(-a.settings.scrolling.page(a.h))
		return
	}
	c, action, _ := a.shortcuts().lookup(k.seq)
	forceGlobal := action == globalDetails && a.cardFocusable(t)
	if !a.pasting && (forceGlobal || c == (chord{'o', ctrlMod})) {
		if focused && !forceGlobal && a.toggleSelectedCard(t) {
			return
		}
		a.nativeDetails(t, k, forceGlobal)
		return
	} else if t.scroll != 0 {
		a.backToBottom()
	}
	if isEsc(k.seq) && !t.scrollEsc.IsZero() {
		elapsed := time.Since(t.scrollEsc)
		t.scrollEsc = time.Time{}
		if elapsed <= doubleEscWindow && !t.busy && !t.waiting && !t.modes[1000] && !t.modes[1002] && !t.modes[1003] {
			a.setCardFocus(t, "")
			a.deliver(t, k)
		}
	} else {
		t.scrollEsc = time.Time{}
	}
	// Typing or any other input leaves card focus and goes to OMP as usual.
	a.setCardFocus(t, "")
	a.deliver(t, k)
}

// deliver hands a key to the program in the tab. A Windows console host asks
// for key records at startup and translates them for whatever runs inside,
// so an editor opened from OMP still sees ordinary keys.
func (a *app) deliver(t *tab, k press) {
	if k.textStream && a.imeTextComposer(t) {
		if data, ok := a.imeTextPayload(t, k.seq); ok {
			t.send(data)
			return
		}
	} else {
		a.imeCRPending = false
	}
	if k.record == nil || !t.modes[9001] {
		t.send(t.spell(k.seq))
		return
	}
	if a.held == nil {
		a.held = map[int]*tab{}
	}
	a.held[k.vk] = t
	t.send(k.record)
}

// imeTextComposer reports whether the active surface is the ordinary main
// composer. Local editors, prompts, the full-screen pages and an active outer
// paste keep their original behavior; only this surface converts text-stream
// line breaks.
func (a *app) imeTextComposer(t *tab) bool {
	if t == nil || t.vt == nil || t.vt.IsAltScreen() || a.pasting {
		return false
	}
	if a.replace != nil || a.rename != nil || a.switcher != nil || a.modelPick != nil || a.menu != nil || a.find != nil || a.page != nil || a.shown != nil {
		return false
	}
	if a.frontPrompt() != nil || a.activePrompt() != nil {
		return false
	}
	if a.side.focus || a.side.open && a.side.width == a.total {
		return false
	}
	if a.subviewActive(t) {
		return false
	}
	return true
}

// imeTextPayload converts a marked text-stream segment containing CR/LF.
// Plain segments without a line break return false and follow the normal
// key path. A LF beginning the next marked segment after a bare CR is the
// second half of one CRLF pair and is dropped. With mode 2004 the segment is
// sent as one bracketed paste. Without mode 2004, current OMP still submits on
// a bare LF (0x0A) in the composer, so the newline degrades to an ordinary
// space to keep the text in one unsent line.
func (a *app) imeTextPayload(t *tab, seq []byte) ([]byte, bool) {
	pairedLF := a.imeCRPending && len(seq) > 0 && seq[0] == '\n'
	if pairedLF {
		seq = seq[1:]
	}
	a.imeCRPending = false
	if bytes.IndexAny(seq, "\r\n") < 0 {
		if pairedLF {
			content, _ := normalizeIMEText(seq)
			if len(content) == 0 {
				return nil, true
			}
			return content, true
		}
		return nil, false
	}
	content, trailingCR := normalizeIMEText(seq)
	a.imeCRPending = trailingCR
	if !t.modes[2004] {
		return flattenIMEText(content), true
	}
	content = pasteIMEText(content)
	data := make([]byte, 0, len(pasteStart)+len(content)+len(pasteEnd))
	data = append(data, pasteStart...)
	data = append(data, content...)
	data = append(data, pasteEnd...)
	return data, true
}

// flattenIMEText keeps non-2004 input on one unsent line because OMP submits
// on a bare LF in the composer.
func flattenIMEText(content []byte) []byte {
	for i := range content {
		if content[i] == '\n' {
			content[i] = ' '
		}
	}
	return content
}

// pasteIMEText spells an inline line break the way OMP's bracketed paste
// handler understands it: a single CR. OMP drops LF inside a paste block.
func pasteIMEText(content []byte) []byte {
	for i := range content {
		if content[i] == '\n' {
			content[i] = '\r'
		}
	}
	return content
}

// normalizeIMEText turns CRLF and lone CR into LF (one newline per pair) and
// drops ESC so text can never close the paste block early or inject a
// terminal escape sequence. The bool reports a bare CR at the very end, whose
// LF may arrive in the next text-stream segment.
func normalizeIMEText(seq []byte) ([]byte, bool) {
	out := make([]byte, 0, len(seq))
	trailingCR := false
	for i := 0; i < len(seq); i++ {
		c := seq[i]
		if c == 27 {
			continue
		}
		if c == '\r' {
			if i+1 < len(seq) && seq[i+1] == '\n' {
				i++
				out = append(out, '\n')
				trailingCR = false
				continue
			}
			out = append(out, '\n')
			trailingCR = i == len(seq)-1
			continue
		}
		out = append(out, c)
		trailingCR = false
	}
	return out, trailingCR
}

// A release goes only where its press went. OMP needs it to end
// push-to-talk. Releases never move the view or clear a selection.
func (a *app) keyUp(vk int, record []byte) {
	if t := a.held[vk]; t != nil {
		delete(a.held, vk)
		t.send(record)
	}
}

// spell rewrites a key for a program that did not ask for its extended form.
func (t *tab) spell(seq []byte) []byte {
	c, ok := readChord(seq)
	if t.kitty() != 0 {
		if ok && (extended(seq) || c == chord{keyEsc, 0}) && c.key > 0 {
			if c.mods == 0 {
				return fmt.Appendf(nil, "\x1b[%du", c.key)
			}
			return fmt.Appendf(nil, "\x1b[%d;%du", c.key, c.mods+1)
		}
		return seq
	}
	// A program in application cursor mode (DECCKM), such as an editor OMP
	// opens, reads unmodified arrows, Home and End in their SS3 form.
	if t.modes[1] && len(seq) == 3 && seq[0] == 27 && seq[1] == '[' && strings.IndexByte("ABCDHF", seq[2]) >= 0 {
		return []byte{27, 'O', seq[2]}
	}
	if !ok || !extended(seq) {
		return seq
	}
	if t.otherKeys > 0 && c.mods != 0 && c.key > 0 {
		return fmt.Appendf(nil, "\x1b[27;%d;%d~", c.mods+1, c.key)
	}
	return c.legacy()
}
func (t *tab) kitty() int {
	if len(t.keyFlags) == 0 {
		return 0
	}
	return t.keyFlags[len(t.keyFlags)-1] & 1
}
func (a *app) scrollBy(delta int) {
	a.scrollTo(a.active, a.active.scroll+delta)
}

// scrollTo moves the reading position and keeps the history-watch state in step.
func (a *app) scrollTo(t *tab, target int) {
	if t == nil || t.vt == nil {
		return
	}
	t.cancelReadingReplay()
	t.foldView = nil
	t.detailFocus = ""
	t.scrollEsc = time.Time{}
	// Scrolling moves to rows that exist now. Later replay rows add to them.
	t.rebuild = nil
	t.scroll = max(0, min(max(0, t.vt.ScrollbackLen()-t.fill), target))
	if t.scroll > 0 {
		t.watchHistory()
	} else {
		t.bottom()
	}
	a.dirty = true
}
func (a *app) pasteMode(on bool) {
	if a.replace != nil || a.rename != nil || a.switcher != nil || a.modelPick != nil || a.menu != nil {
		// Local editors consume pasted input themselves; never send paste
		// markers to the program in the active tab while they are open.
		a.pasting = on
		a.pasteThrough = false
		a.pastePrompt = nil
		return
	}
	// A paste goes to one place as a whole, markers included.
	a.pasting = on
	if on {
		p := a.frontPrompt()
		a.pasteThrough = a.page == nil && (p == nil || p.term == nil && !p.ready(time.Now()))
		if pending := a.activePrompt(); pending != nil && pending.term != nil {
			a.pasteThrough = false
		}
		a.pastePrompt = p
		if a.page == nil && a.subviewActive(a.active) && !(a.side.open && a.side.width == a.total) {
			a.pasteThrough = false
			a.pastePrompt = nil
		}
	} else {
		a.pastePrompt = nil
	}
	if !a.pasteThrough {
		return
	}
	if !on {
		defer func() { a.pasteThrough = false }()
	}
	if a.active != nil {
		a.active.scrollEsc = time.Time{}
	}
	if a.active.modes[2004] {
		if on {
			a.typeIn([]byte("\x1b[200~"))
		} else {
			a.typeIn([]byte("\x1b[201~"))
		}
	}
}
func (a *app) setBarHover(act int) {
	if act == ignore {
		if a.barHoverSet {
			a.barHoverSet = false
			a.barHover = ignore
			a.barDirty = true
		}
		return
	}
	if !a.barHoverSet || a.barHover != act {
		a.barHoverSet = true
		a.barHover = act
		a.barDirty = true
	}
}

func (a *app) setDragTarget(dst int) {
	if a.dragTarget != dst {
		a.dragTarget = dst
		a.barDirty = true
	}
}

func (a *app) clearAllHovers() {
	a.setBarHover(ignore)
	a.clearPanelHover()
	a.clearFindHover()
	a.clearActivityHover()
	a.clearGirlHover()
	a.setScrollBarHover(false)
	if a.active != nil {
		a.setCardHover(a.active, "")
	}
}

func (a *app) focus(on bool) {
	if !on {
		a.clearAllHovers()
		a.scrollDrag = nil
		a.setDragTarget(-1)
		if a.sel != nil {
			a.sel.dragging = false
			a.foldDown = nil
			if !a.sel.showing() {
				a.deselect()
			}
		}
	}
	if a.active != nil && a.active.modes[1004] {
		if on {
			a.active.send([]byte("\x1b[I"))
		} else {
			a.active.send([]byte("\x1b[O"))
		}
	}
}
func (a *app) pointer(p pointer) {
	hover := isHoverPointer(p)
	if hover && a.scrollDrag != nil {
		// A plain hover report means no button is held any more.
		a.scrollDrag = nil
		a.dirty = true
	}
	if a.active != nil && !p.release && !hover {
		a.active.scrollEsc = time.Time{}
	}
	if hover {
		a.setScrollBarHover(a.scrollBarTrackAt(p))
		if a.replace != nil {
			a.clearAllHovers()
			return
		}
		if a.modelPick != nil {
			a.setBarHover(ignore)
			a.clearPanelHover()
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.modelPickerHover(p)
			return
		}
		if a.switcher != nil {
			a.setBarHover(ignore)
			a.clearPanelHover()
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.switcherHover(p)
			return
		}
		if a.menu != nil {
			a.setBarHover(ignore)
			a.clearPanelHover()
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.menuHover(p)
			return
		}
		if a.rename != nil {
			a.clearAllHovers()
			return
		}
		if a.onBar(p.y) {
			a.clearPanelHover()
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.ensureBarHits()
			a.setBarHover(a.barActionAt(p))
			return
		}
		a.setBarHover(ignore)
		if a.side.open && p.x <= a.side.width {
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.panelHover(p)
			return
		}
		a.clearPanelHover()
		if a.scrollCols > 0 && p.x > a.panelOffset()+a.w {
			a.clearFindHover()
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			return
		}
		if a.find != nil {
			a.clearActivityHover()
			a.clearGirlHover()
			if a.active != nil {
				a.setCardHover(a.active, "")
			}
			a.findHover(p)
			return
		}
		a.clearFindHover()
		a.updateActivityHover(p)
		a.updateCardHover(p)
		a.updateGirlHover(p)
		if t := a.active; t != nil && t.modes[1003] && a.cardFocusable(t) && !a.onBar(p.y) && p.x > a.panelOffset() {
			if t.dock.active() || t.fill > 0 || t.scroll > 0 {
				row := t.dock.sourceY(a.paneY(p.y) - t.scroll - t.fill)
				if row < 0 || row >= a.h {
					return
				}
				p.y = a.screenY(row)
			}
			t.send(p.sequence(a.barRows()))
		}
		return
	}
	if a.replace != nil {
		a.replaceMouse(p)
		return
	}
	if a.rename != nil {
		return
	}
	if a.modelPick != nil {
		a.modelPickerMouse(p)
		return
	}
	if a.switcher != nil {
		a.switcherMouse(p)
		return
	}
	if a.menu != nil {
		a.menuMouse(p)
		return
	}
	if a.scrollBarMouse(p) {
		return
	}
	// While searching, the pane ignores the pointer except for the find bar
	// toggles, the tab bar, an in-progress tab press or drag, and the wheel,
	// which scrolls the content without disturbing the focused match.
	if a.find != nil && !a.clickBar && !a.onBar(p.y) {
		if a.findMouse(p) {
			return
		}
		if p.release || (p.code != 64 && p.code != 65) {
			return
		}
	}
	if a.onBar(p.y) {
		a.ensureBarHits()
	}
	if a.promptMouse(p) {
		return
	}
	if a.panelMouse(&p) {
		return
	}
	if a.settingsMouse(p) {
		return
	}
	if a.activityMouse(p) {
		return
	}
	if a.subMouse(p) {
		return
	}
	if a.selectionMouse(p) {
		return
	}
	if a.handleFold(p) {
		return
	}
	// Selecting a compressed tab can put its newly visible close button
	// under the pointer. Resolve the stationary double click first.
	if a.onBar(p.y) && p.code == 0 && !p.release && a.barClick != nil &&
		a.barClick == a.active && !a.active.buddy && p.x == a.barClickX && p.y == a.barClickY && time.Since(a.barClickAt) <= doubleClickWindow &&
		a.tabIndexAt(p) == a.current {
		a.barClick = nil
		a.startRename(a.active)
		return
	}
	if a.handleX(p) {
		return
	}
	if a.onBar(p.y) && !p.release && p.code == 1 {
		a.barClick = nil
		if i := a.tabIndexAt(p); i >= 0 {
			a.requestClose(i)
		}
		return
	}
	if a.onBar(p.y) && !p.release && p.code == 2 {
		a.barClick = nil
		a.clickBar = false
		a.dragSource = nil
		a.dragMoved = false
		a.setDragTarget(-1)
		if i := a.tabIndexAt(p); i >= 0 {
			a.openTabMenu(i, p.x)
		}
		return
	}
	if a.onBar(p.y) && p.code == 32 && a.dragSource != nil {
		a.barClick = nil
		a.dragMoved = true
		dst := a.tabIndexAt(p)
		from := slices.Index(a.tabs, a.dragSource)
		if dst >= 0 && dst < len(a.tabs) && from >= 0 && dst != from &&
			!a.tabs[from].buddy && !a.tabs[dst].buddy &&
			a.tabs[dst].pinned == a.tabs[from].pinned {
			a.setDragTarget(dst)
		} else {
			a.setDragTarget(-1)
		}
		return
	}
	if p.release && a.clickBar {
		if a.onBar(p.y) && a.dragSource != nil && a.dragMoved {
			dst := a.barActionAt(p)
			from := slices.Index(a.tabs, a.dragSource)
			if dst >= 0 && dst < len(a.tabs) && from >= 0 && dst != from &&
				!a.tabs[from].buddy && !a.tabs[dst].buddy &&
				a.tabs[dst].pinned == a.tabs[from].pinned && a.moveTabTo(from, dst) {
				a.tabsChanged()
			}
		}
		a.dragSource = nil
		a.clickBar = false
		a.dragMoved = false
		a.setDragTarget(-1)
		return
	}
	if a.onBar(p.y) {
		if !p.release && p.code == 0 {
			a.clickBar = true
			id := a.barActionAt(p)
			a.dragSource = nil
			a.dragMoved = false
			a.setDragTarget(-1)
			if id >= 0 && id < len(a.tabs) {
				a.barClickX, a.barClickY = p.x, p.y
				// A second click on Buddy returns to the previous tab instead of
				// starting an in-place rename; rename lives in its context menu.
				if !a.tabs[id].buddy && a.noteBarClick(a.tabs[id], time.Now()) {
					a.clickBar = false
					a.startRename(a.tabs[id])
					return
				}
				if !a.tabs[id].buddy {
					a.dragSource = a.tabs[id]
				}
			} else {
				a.barClick, a.barClickAt = nil, time.Time{}
			}
			a.action(id)
		} else if !p.release && p.code == 64 {
			a.action(prevTab)
		} else if !p.release && p.code == 65 {
			a.action(nextTab)
		}
		if p.release {
			a.clickBar = false
		}
		return
	}
	if a.clickBar {
		if p.code >= 32 && p.code < 64 {
			if a.dragSource != nil {
				a.setDragTarget(-1)
			}
			return
		}
		a.clickBar = false
		a.dragSource = nil
		a.dragMoved = false
		a.setDragTarget(-1)
	}
	t := a.active
	if t.modes[1003] || (!hover && (t.modes[1000] || t.modes[1002])) {
		// Rows painted from history have no place on OMP's screen.
		if t.dock.active() || t.fill > 0 || t.scroll > 0 {
			row := t.dock.sourceY(a.paneY(p.y) - t.scroll - t.fill)
			if row < 0 || row >= a.h {
				return
			}
			p.y = a.screenY(row)
		}
		t.send(p.sequence(a.barRows()))
	} else if !t.vt.IsAltScreen() && !p.release {
		if p.code == 64 {
			a.setCardHover(t, "")
			a.scrollBy(a.settings.scrolling.lines())
		} else if p.code == 65 {
			a.setCardHover(t, "")
			a.scrollBy(-a.settings.scrolling.lines())
		}
	}
}

// selectAfterExit prefers a live tab, starting at the former neighbour.
// Only a deliberate selection may retry a failed tab. Return the last
// candidate even on a failed start so it can be saved for the next launch.
func (a *app) selectAfterExit(start int) *tab {
	a.active = nil
	var next *tab
	for _, dormant := range []bool{false, true} {
		for offset := range a.tabs {
			i := (start + offset) % len(a.tabs)
			t := a.tabs[i]
			if t.failed || t.dormant != dormant {
				continue
			}
			next = t
			a.selectTab(i)
			if a.active != nil {
				return a.active
			}
		}
	}
	return next
}

// exited handles a tab whose process ended. A close the user asked for (×,
// Alt+W, /exit) removes it from the layout. A crash, a kill or a failed start
// keeps its session there as a dormant tab, so a broken OMP can't empty a
// saved layout one tab at a time. Tabs that failed here are not started again
// on their own: when none is left to run, the launcher ends with the error.
func (a *app) exited(t *tab, err error) {
	idx := slices.Index(a.tabs, t)
	if idx < 0 {
		return
	}
	// A tracked retirement owns process death and releases its claim only
	// after the whole tree is gone; the retirement poll removes the tab.
	if a.isRetiring(t) {
		return
	}
	if err == nil || !t.closeSent.IsZero() || t.closing || !sessionUUID.MatchString(t.id) || idx < 0 {
		a.remove(t, err)
		return
	}
	if a.find != nil && a.find.tab == t {
		a.closeFind()
	}
	wasActive := t == a.active
	quiet := t.warming && !wasActive
	if wasActive {
		a.closeOverlays()
	}
	a.finishWarming(t)
	missingModel := detectMissingModel(t, time.Now())
	t.removeChannel()
	_ = t.vt.Close()
	t.attached = false
	parked := &tab{id: t.id, dormant: true, failed: true, missingModel: missingModel, visited: t.visited, caption: t.caption, role: t.role, label: t.label, attached: true}
	parked.busy, parked.waiting, parked.asking = false, false, false
	parked.working, parked.stateWaiting = false, false
	parked.draft = false
	parked.unread, parked.stateMessage = false, false
	// A crash parks the session as a failed error tab instead of dropping it.
	// A background prewarm failure stays quiet and dormant for a manual retry.
	if !quiet {
		parked.stateError = true
		parked.flashAt = time.Now()
		if a.attentionAnchor == t {
			a.attentionAnchor = parked
		}
		a.touchAttention(parked)
	}
	a.tabs[idx] = parked
	// Publish the dormant placeholder immediately so extensions never route
	// work to the dead PID or keep its old serial.
	a.writeRoster()
	a.removeStaleSerialFiles()
	if a.rename != nil && a.rename.tab == t {
		a.cancelRename()
	}
	if a.modelPick != nil && a.modelPick.tab == t {
		a.closeModelPicker()
	}
	if a.menu != nil && a.menu.tab == t {
		a.menu = nil
		a.dirty, a.barDirty = true, true
	}
	a.cycle = nil
	a.clearBarHits()
	a.barDirty = true
	if a.switcher != nil {
		a.dirty = true
	}
	next := a.active
	if wasActive {
		next = cmp.Or(a.selectAfterExit(idx+1), a.tabs[(idx+1)%len(a.tabs)])
	}
	a.syncPanelCursor()
	// With nothing left to run, the next launch starts with another session,
	// so one session that always fails can't keep the window from opening.
	a.saveLayout(next)
	if a.side.open {
		a.requestHistory()
	}
	if missingModel != "" {
		if wasActive && a.active != nil {
			a.openModelPicker(parked, missingModel)
			return
		}
		if quiet {
			return
		}
		if t.buddy {
			a.alert(fmt.Sprintf(local("Buddy: 模型 %s 不可用，点击标签可重选模型", "Buddy: model %s unavailable, click tab to choose another"), missingModel))
		} else {
			a.alert(fmt.Sprintf(local("标签 %d: 模型 %s 不可用，点击标签可重选模型", "Tab %d: model %s unavailable, click tab to choose another"), t.number, missingModel))
		}
		return
	}
	if quiet {
		return
	}
	if t.buddy {
		a.alert("Buddy: " + err.Error())
	} else {
		a.alert(fmt.Sprintf("Tab %d: %v", t.number, err))
	}
}

func (a *app) remove(t *tab, err error) {
	if t == nil {
		return
	}
	if a.isRetiring(t) {
		return
	}
	// Never release a live process's claim/channel: stop its tree first.
	if t.process != nil && !tabProcessDone(t) && !processTreeStopped(t) {
		// Removing a tab is an explicit close, so OMP may confirm busy work
		// or a draft before the process tree is stopped.
		if err := stopTabProcess(t, stopOptions{ask: true, allowConfirm: true, grace: tabRetireGrace}); err != nil {
			a.alert(local("无法终止会话进程：", "Could not stop session process: ") + err.Error())
			return
		}
	}
	idx := slices.Index(a.tabs, t)
	if idx < 0 {
		return
	}
	wasActive := t == a.active
	wasBuddy := t.buddy
	if a.replace != nil && a.replace.victim == t {
		a.replace = nil
		a.dirty, a.barDirty = true, true
	}
	if wasActive {
		a.closeOverlays()
	}
	a.finishWarming(t)
	if a.attentionAnchor == t {
		a.clearAttentionTour()
	}
	delete(a.attentionVisited, t)
	if a.rename != nil && a.rename.tab == t {
		a.cancelRename()
	}
	if a.modelPick != nil && a.modelPick.tab == t {
		a.closeModelPicker()
	}
	if a.menu != nil && a.menu.tab == t {
		a.menu = nil
		a.dirty, a.barDirty = true, true
	}
	a.rememberClosed(t, idx)
	if a.find != nil && a.find.tab == t {
		a.closeFind()
	}
	if !t.dormant {
		t.removeChannel()
		_ = t.vt.Close()
	}
	a.cycle = nil
	t.attached = false
	a.tabs = slices.Delete(a.tabs, idx, idx+1)
	a.renumberTabs()
	if a.buddyReturn == t {
		a.buddyReturn = nil
	}
	a.clearBarHits()
	a.barDirty = true
	if a.switcher != nil {
		a.dirty = true
	}
	if wasActive {
		next := a.selectAfterExit(min(idx, len(a.tabs)-1))
		// A restored tab may now be in use elsewhere. Keep the remaining
		// tabs reachable without automatically restarting a crashed one.
		if next != nil && a.active == nil {
			if e := a.spawn(); e != nil {
				a.alert(e.Error())
			}
		}
	} else if idx < a.current {
		a.current--
	}
	if wasBuddy && a.buddyResetPending && a.buddyEnabled() {
		a.buddyResetPending = false
		a.openBuddyTab(wasActive)
	}
	if wasBuddy && a.buddyPurgePending {
		a.finishBuddyPurge()
	}
	a.syncPanelCursor()
	a.checkpoint()
	if a.side.open {
		a.requestHistory()
	}
	if err != nil {
		if t.buddy {
			a.alert("Buddy: " + err.Error())
		} else {
			a.alert(fmt.Sprintf("Tab %d: %v", t.number, err))
		}
	}
}

func (a *app) resize() {
	w, full, err := size()
	if err != nil || w < 10 || full < 4 {
		return
	}
	prevFull := a.fullH
	a.fullH = full
	h := full - a.barRows()
	if w == a.total && full == prevFull && h == a.h {
		return
	}
	a.fit(w, h)
}
func (a *app) fit(w, h int) {
	a.deselect()
	a.clearAllHovers()
	a.dragSource = nil
	a.dragMoved = false
	a.dragTarget = -1
	a.scrollDrag = nil
	a.scrollHover = false
	a.activity = activityBar{}
	a.total = w
	a.side.width = panelWidth(a.side.open, w, a.settings.sidebar)
	if a.side.width == w {
		a.closeSettings()
	}
	a.scrollCols = a.scrollBarReserve(w - a.panelOffset())
	a.w = w - a.panelOffset() - a.scrollCols
	a.invalidateBarLayout()
	a.side.frames = nil
	a.side.top = 0
	a.h = h
	a.clearBarHits()
	a.frames = nil
	a.barFrames = nil
	a.cursorValid = false
	a.barGlideActive = false
	a.lastRuleValid = false
	a.dirty = true
	a.barDirty = true
	if a.find != nil {
		a.find.stale = true
	}
	for _, t := range a.tabs {
		t.foldView = nil
		t.frameCards = nil
		t.cardHover = ""
		t.foldProgress, t.foldReplay = time.Time{}, time.Time{}
		t.dock = dockLayout{}
		if !t.dormant && t.vt != nil {
			t.vt.Resize(a.w, h)
			if t.p != nil {
				_ = t.p.Resize(a.w, h)
			}
		}
	}
}

// DEC Mode 2026 (Synchronized Output): bracket each rendered frame so
// terminals apply cursor hiding, row updates and cursor restoration atomically
// without mid-frame tearing. Terminals without mode 2026 ignore the sequence.
const (
	syncBegin       = "\x1b[?2026h"
	syncEnd         = "\x1b[?2026l"
	terminalExitSeq = syncEnd + "\x1b[0m\x1b[?2004l\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?25h\x1b[?1049l"
)

func formatSyncFrame(body string) string {
	var b strings.Builder
	b.Grow(len(syncBegin) + len("\x1b[?25l") + len(body) + len(syncEnd))
	b.WriteString(syncBegin)
	b.WriteString("\x1b[?25l")
	b.WriteString(body)
	b.WriteString(syncEnd)
	return b.String()
}

func writeSyncFrame(w io.Writer, body string) (int, error) {
	return io.WriteString(w, formatSyncFrame(body))
}

func (a *app) writeFrame(body string) {
	if a.trace == nil {
		_, _ = writeSyncFrame(os.Stdout, body)
		return
	}
	start := time.Now()
	n, _ := writeSyncFrame(os.Stdout, body)
	a.trace.noteFrame(start, time.Since(start), len(body), n)
}

func appendCSI2(b *strings.Builder, row, col int) {
	var scratch [32]byte
	buf := append(scratch[:0], '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	buf = append(buf, 'H')
	b.Write(buf)
}

func appendPaintedRow(b *strings.Builder, row, col int, fullClear bool, line string) {
	appendCSI2(b, row, col)
	if fullClear {
		b.WriteString("\x1b[2K")
	} else {
		b.WriteString("\x1b[K")
	}
	b.WriteString(line)
	b.WriteString(reset)
}

func (a *app) barAnimationCadence(now time.Time) time.Duration {
	if subMotionMode(a.settings.appearance.Motion) == "off" {
		a.barGlideActive = false
		return 0
	}
	if a.barGlideActive {
		return 20 * time.Millisecond
	}
	if (!a.copiedUntil.IsZero() && a.copiedUntil.Sub(now) > 0 && a.copiedUntil.Sub(now) < barFadeDuration) ||
		(a.flash != "" && !a.flashUntil.IsZero() && a.flashUntil.Sub(now) > 0 && a.flashUntil.Sub(now) < barFadeDuration) {
		return 45 * time.Millisecond
	}
	hasLive := false
	for _, t := range a.tabs {
		if t == nil || t.dormant {
			continue
		}
		if !t.flashAt.IsZero() {
			if now.Sub(t.flashAt) < barFlashDuration {
				return 45 * time.Millisecond
			}
			t.flashAt = time.Time{}
		}
		if t.buddy && (t.buddyPaused || a.buddy.Paused) {
			continue
		}
		subWorking, subWaiting := tabSubsState(t)
		if t.working || t.busy || t.waiting || t.asking || t.stateWaiting || subWorking || subWaiting {
			hasLive = true
		}
	}
	if hasLive {
		return 80 * time.Millisecond
	}
	return 0
}

func (a *app) paint() {
	now := time.Now()
	if a.trace != nil {
		a.trace.beginPaint(now)
		defer func() { a.trace.endPaint(time.Now()) }()
	}
	a.animNow = now
	t := a.active
	subview := t != nil && a.subviewActive(t)
	hint := ""
	if t != nil && !subview {
		hint = t.loadHint(now)
		if hint != t.hintShown {
			a.dirty = true
		}
	}
	a.trackPrompt(now)
	if !a.copiedUntil.IsZero() && now.After(a.copiedUntil) {
		a.copiedUntil = time.Time{}
		a.barDirty = true
	}
	if a.notice != "" && now.After(a.until) {
		a.notice = ""
		a.barDirty = true
	}
	if a.flash != "" && now.After(a.flashUntil) {
		a.flash, a.flashStyle = "", ""
		a.flashUntil = time.Time{}
		a.barDirty = true
	}
	if cadence := a.barAnimationCadence(now); cadence > 0 && now.Sub(a.lastBarAnim) >= cadence {
		a.barDirty = true
		a.lastBarAnim = now
	}
	if hint == "" {
		a.tickGirl(now, subview)
	}
	if subview {
		interval := 500 * time.Millisecond
		sub := subByID(a.active.subs.data, a.active.subs.view)
		live := sub != nil && (sub.State == "running" || sub.State == "waiting")
		if live && subMotionMode(a.settings.appearance.Motion) != "off" {
			interval = 100 * time.Millisecond
		} else if live {
			interval = 200 * time.Millisecond
		}
		if now.Sub(a.active.subs.lastPaint) >= interval {
			a.dirty = true
		}
	}
	if !a.barDirty && !a.dirty {
		return
	}
	if a.find != nil && (a.find.tab != t || t == nil || t.vt == nil) {
		a.find = nil
	}
	var lines []string
	var dock dockLayout
	// While a replay is rebuilding the rows being read, or a pinned fold has
	// not arrived yet, the pane keeps its previous frame and hit targets. The
	// bar and sidebar still update: copied/flash/notice feedback and the
	// animation must not be delayed until the replay finishes.
	skipPane := false
	if a.dirty && !subview {
		if t.reading != nil && t.rebuilding(now) && a.frames != nil {
			skipPane = true
		} else {
			a.syncCardIndex(t)
			lines = strings.Split(t.vt.Render(), "\n")
			var fill int
			dock, fill = t.layoutDock(lines, a.w), 0
			if !t.vt.IsAltScreen() {
				fill = liveFill(lines, dock.visibleY(t.vt.CursorPosition().Y), t.vt.ScrollbackLen())
			}
			previous := t.fill
			t.fill = fill
			if t.foldView != nil && !t.vt.IsAltScreen() {
				if !t.alignFold(lines, now) {
					// The replay hasn't reached this row yet. Keep the previous
					// frame and its hit targets until the next paint tick.
					t.fill = previous
					skipPane = true
				}
			} else if t.scroll > 0 {
				// Keep the rows being read in place when the live screen grows
				// into its blank rows or a collapse below adds more of them.
				t.scroll = max(0, t.scroll-fill+previous)
			}
			if !skipPane {
				if !t.vt.IsAltScreen() && t.scroll == 0 && hint == "" {
					dock.pinEditorToBottom(lines, a.w, fill)
				}
				t.dock = dock
			}
		}
	}
	// A partial replay may not contain the selected match yet.
	if !skipPane && a.find != nil && a.find.stale {
		a.findUpdate(a.find, false)
	}
	if !subview && !skipPane {
		if t.vt.IsAltScreen() {
			t.bottom()
		} else {
			// Until a replay brings back the rows being read, the shorter
			// history must not pull the reading position down for good.
			if !t.rebuilding(now) {
				t.scroll = min(t.scroll, max(0, t.vt.ScrollbackLen()-t.fill))
			}
			if t.scroll == 0 && t.watch != "" {
				t.bottom()
			}
		}
	}
	a.outBuf.Reset()
	out := &a.outBuf
	fullRedraw := a.frames == nil
	if fullRedraw {
		a.barFrames = nil
		a.cursorValid = false
	}
	drawPanel := a.barDirty || a.side.frames == nil
	if a.barDirty || fullRedraw {
		a.syncBarHeight()
		if a.frames == nil {
			fullRedraw = true
		}
		labels := make([]label, len(a.tabs))
		for i, s := range a.tabs {
			labels[i] = a.tabLabel(s)
		}
		rows, hits, rowHits, first := a.barFrame(labels)
		a.first = first
		a.hits = hits
		a.barRowHits = rowHits
		if len(a.barFrames) != len(rows) {
			a.barFrames = make([]string, len(rows))
			for i := range a.barFrames {
				a.barFrames[i] = "\x00"
			}
		}
		for i, line := range rows {
			if a.barFrames[i] != line {
				appendPaintedRow(out, i+1, 1, true, line)
				a.barFrames[i] = line
			}
		}
		a.barDirty = false
	}
	offset := a.panelOffset()
	if a.side.open && drawPanel {
		a.paintPanel(out)
	}
	if a.side.width == a.total {
		if !skipPane {
			a.dirty = false
		}
		if out.Len() == 0 && a.cursorValid && !a.cursorVis {
			return
		}
		a.cursorVis, a.cursorValid = false, true
		a.writeFrame(out.String())
		return
	}
	visibleHistory := t.scroll + t.fill
	// Until a replay reaches the rows being read, keep the previous frame
	// and its targets. Only a rebuild leaves the view above the history.
	waiting := !subview && a.frames != nil && visibleHistory > t.vt.ScrollbackLen()
	if a.dirty && !skipPane && !waiting {
		if a.frames == nil {
			a.frames = make([]string, a.h)
			for i := range a.frames {
				a.frames[i] = "\x00"
			}
		}
		overlay := a.promptOverlay()
		page := a.settingsRows()
		var mpBox, swBox, menuBox, replaceBox *overlayBox
		if a.modelPick != nil {
			mpBox = a.modelPickerBox()
		} else if a.switcher != nil {
			swBox = a.switcherBox()
		} else if a.menu != nil {
			menuBox = a.tabMenuBox()
		}
		if a.replace != nil {
			replaceBox = a.replaceBox()
		}
		var subRows []string
		if subview && page == nil {
			subRows = a.subsessionRows(t)
		}
		var sbGeom scrollBarGeom
		sbOn := false
		if a.scrollCols > 0 {
			sbGeom, sbOn = a.scrollBarGeometry(t, a.scrollDrag != nil)
		}
		findOn := a.find != nil && a.find.tab == t && page == nil && !subview
		findBase := findBase(t)
		findDelta := 0
		if findOn {
			findDelta = a.find.delta
		}
		// Pane rows belonging to the selected card get a subtle focus band;
		// mouse-hovered cards get a borderless accent-rail + bright foreground highlight.
		var focusRows, hoverRows map[int]bool
		if !subview && !t.vt.IsAltScreen() {
			if t.cardFocus != "" {
				focusRows = a.cardFocusMask(t, lines, visibleHistory)
			}
			if t.cardHover != "" && a.cardFocusable(t) && !a.sel.visible() {
				hoverRows = a.cardHoverMask(t, lines, visibleHistory)
			}
		}
		if cap(a.paneLines) < a.h {
			a.paneLines = make([]string, a.h)
			a.paneLineW = make([]int, a.h)
		}
		paneLines := a.paneLines[:a.h]
		paneLineW := a.paneLineW[:a.h]
		for y := 0; y < a.h; y++ {
			line := ""
			// lineW tracks the row's display width when it is known without
			// measuring the styled string; -1 means withScrollBar must measure.
			lineW := -1
			// While searching, slot 0 is the bar and the pane keeps its
			// height by dropping one edge row from the shortened window.
			pane := y
			if findOn {
				pane = y - 1 + findDelta
			}
			if subRows != nil {
				line = subRows[y]
			} else if findOn && y == 0 {
				// Filled by the search bar below.
			} else if pane < visibleHistory && !subview {
				index := t.vt.ScrollbackLen() - visibleHistory + pane
				if row := t.vt.Scrollback().Line(index); row != nil {
					line, lineW = cutWidthMeasured(row.Render(), a.w, "…", uvLineWidth(row))
					if findOn {
						if hl := a.findHighlight(t, line, index); hl != line {
							line, lineW = hl, -1
						}
					}
				} else {
					lineW = 0
				}
			} else if !subview && pane-visibleHistory < len(lines) && pane >= visibleHistory {
				source := pane - visibleHistory
				line = strings.TrimSuffix(lines[source], "\r")
				// Every rendered live row is exactly the pane width; packStatus
				// and packDock keep untouched rows intact and only rewrite the
				// joined status row and cleared tail, which stay unknown.
				if dock == (dockLayout{}) && t.vt.Width() == a.w {
					lineW = a.w
				}
				if findOn {
					if srcY := t.dock.sourceY(source); srcY >= 0 {
						if hl := a.findHighlight(t, line, findBase+srcY); hl != line {
							line, lineW = hl, -1
						}
					}
				}
			}
			if subRows == nil && !subview && !(findOn && y == 0) {
				if focusRows[pane] {
					if styled := paintCardFocus(line, a.w); styled != line {
						line, lineW = styled, -1
					}
				} else if hoverRows[pane] {
					if styled := paintCardHover(line, a.w); styled != line {
						line, lineW = styled, -1
					}
				}
			}
			if y == 1 && subRows == nil && hint != "" {
				line, lineW = muted+"  "+hint+reset, -1
			}
			if subRows == nil && !subview && a.sel.visible() {
				line, lineW = a.sel.line(a.sel.top+y, a.w, true), -1
			}
			if subRows == nil && !subview && y == a.h-1 {
				if over := a.activityRow(line); over != line {
					line, lineW = over, -1
				}
			}
			if page != nil {
				if v := page[y]; v != line {
					line, lineW = v, -1
				}
			}
			if subRows == nil {
				if i := y - a.h + len(overlay); i >= 0 {
					if v := overlay[i]; v != line {
						line, lineW = v, -1
					}
				}
			}
			if findOn && y == 0 {
				if v := a.findBar(); v != line {
					line, lineW = v, -1
				}
			}
			paneLines[y] = line
			paneLineW[y] = lineW
		}
		var girl *girlLayer
		if subRows == nil && page == nil && len(overlay) == 0 && hint == "" {
			girl = a.buildGirlLayer(t, paneLines, subview)
		}
		girlRewrotePane := girl != nil && a.girl.activeKind == "welcome"
		for y := 0; y < a.h; y++ {
			line := paneLines[y]
			lineW := paneLineW[y]
			if girlRewrotePane {
				lineW = -1
			}
			if girl != nil {
				if v := girl.apply(y, line, a.w); v != line {
					line, lineW = v, -1
				}
			}
			if mpBox != nil {
				if v := mpBox.apply(y, line, a.w); v != line {
					line, lineW = v, -1
				}
			}
			if swBox != nil {
				if v := swBox.apply(y, line, a.w); v != line {
					line, lineW = v, -1
				}
			}
			if menuBox != nil {
				if v := menuBox.apply(y, line, a.w); v != line {
					line, lineW = v, -1
				}
			}
			if replaceBox != nil {
				if v := replaceBox.apply(y, line, a.w); v != line {
					line, lineW = v, -1
				}
			}
			if a.scrollCols > 0 {
				line = a.withScrollBar(line, y, sbGeom, sbOn, lineW)
			}
			if a.frames[y] != line {
				if offset == 0 {
					appendPaintedRow(out, a.screenY(y), 1, true, line)
				} else {
					appendPaintedRow(out, a.screenY(y), offset+1, false, line)
				}
				a.frames[y] = line
			}
		}
		t.frameCards = t.cards
		t.hintShown = hint
		a.dirty = false
	}
	if subview {
		vis := t.subs.cursorValid && !a.side.focus && a.shown == nil && a.page == nil && a.find == nil && a.replace == nil && a.rename == nil && a.modelPick == nil && a.switcher == nil && a.menu == nil
		row, col := 0, 0
		if vis {
			row = max(a.barRows()+1, min(a.barRows()+a.h, a.screenY(t.subs.cursorRow)))
			col = offset + max(1, min(a.w, t.subs.cursorCol+1))
		}
		if out.Len() == 0 && a.cursorValid && a.cursorVis == vis && (!vis || (a.cursorRow == row && a.cursorCol == col)) {
			return
		}
		if vis {
			appendCSI2(out, row, col)
			out.WriteString("\x1b[?25h")
		}
		a.cursorRow, a.cursorCol, a.cursorVis, a.cursorValid = row, col, vis, true
		a.writeFrame(out.String())
		return
	}
	if skipPane {
		// Keep dirty set so the pane retries on the next tick; the bar and
		// sidebar rows collected above still go out now. Row writes leave the
		// terminal cursor on the last updated row, so put a previously visible
		// pane cursor back where the next non-skipped frame expects it.
		if out.Len() > 0 {
			if a.cursorValid && a.cursorVis {
				appendCSI2(out, a.cursorRow, a.cursorCol)
				out.WriteString("\x1b[?25h")
			}
			writeSyncFrame(os.Stdout, out.String())
		}
		return
	}
	pos := t.vt.CursorPosition()
	pos.Y = t.dock.visibleY(pos.Y) + t.fill
	row := max(a.barRows()+1, min(a.barRows()+a.h, a.screenY(pos.Y)))
	col := offset + max(1, min(a.w, pos.X+1))
	vis := !t.vt.CursorHidden() && t.scroll == 0 && !a.sel.visible() && !a.side.focus && a.shown == nil && a.page == nil && a.find == nil && a.replace == nil && a.rename == nil && a.modelPick == nil && a.switcher == nil && a.menu == nil
	if out.Len() == 0 && a.cursorValid && a.cursorRow == row && a.cursorCol == col && a.cursorVis == vis {
		return
	}
	appendCSI2(out, row, col)
	if vis {
		out.WriteString("\x1b[?25h")
	}
	a.cursorRow, a.cursorCol, a.cursorVis, a.cursorValid = row, col, vis, true
	a.writeFrame(out.String())
}

const version = "1.17.0"

const (
	maxEventDrainCount = 32
	maxEventDrainBytes = 64 * 1024
)

func (a *app) flushTabOutput(t *tab, data []byte, now time.Time) error {
	if t == nil || len(data) == 0 || !t.attached {
		return nil
	}
	if err := t.output(data, now); err != nil {
		return err
	}
	t.painted = true
	if t == a.active {
		a.dirty = true
		if a.find != nil && a.find.tab == t {
			a.find.stale = true
		}
	}
	return nil
}

// handleEventBatch processes one received event plus any already-queued events
// up to a bounded budget, coalescing consecutive PTY chunks for the same tab
// into a single vt.Write so bursty build/test logs do not stall the paint tick.
func (a *app) handleEventBatch(first event, keys *parser) (bool, error) {
	now := time.Now()
	var batchTab *tab
	var batchData []byte
	tr := a.trace
	handled := 0
	handledBytes := 0
	if tr != nil {
		kind := "key"
		switch {
		case first.ended:
			kind = "end"
		case first.call != nil:
			kind = "call"
		case first.t != nil:
			kind = "pty"
		}
		defer func() {
			tr.noteEvent(kind, first.stamp, now, time.Since(now), max(handled, 1), handledBytes, a.dirty || a.barDirty)
		}()
	}
	flush := func() error {
		if batchTab == nil {
			return nil
		}
		err := a.flushTabOutput(batchTab, batchData, now)
		batchTab = nil
		batchData = batchData[:0]
		return err
	}
	process := func(e event) (bool, error) {
		if tr != nil {
			handled++
			handledBytes += len(e.data)
		}
		keys.keys = a.keys
		keys.imeEnter = a.settings.imeEnter
		if e.call == nil && e.t != nil && !e.ended {
			if batchTab == e.t {
				batchData = append(batchData, e.data...)
				return false, nil
			}
			if err := flush(); err != nil {
				return true, err
			}
			batchTab = e.t
			batchData = append(batchData[:0], e.data...)
			return false, nil
		}
		if err := flush(); err != nil {
			return true, err
		}
		if e.call != nil {
			e.call()
		} else if e.t == nil {
			if e.ended {
				return true, e.err
			}
			keys.feed(a, e.data)
		} else if e.ended {
			a.exited(e.t, e.err)
			if len(a.tabs) == 0 {
				return true, e.err
			}
			if a.active == nil {
				return true, cmp.Or(e.err, errors.New("could not start another OMP session"))
			}
		}
		return false, nil
	}
	if stop, err := process(first); stop {
		return true, err
	}
	drainedBytes := len(first.data)
	for drained := 1; drained < maxEventDrainCount && drainedBytes < maxEventDrainBytes; drained++ {
		select {
		case next := <-a.events:
			drainedBytes += len(next.data)
			if stop, err := process(next); stop {
				return true, err
			}
		default:
			if err := flush(); err != nil {
				return true, err
			}
			return false, nil
		}
	}
	if err := flush(); err != nil {
		return true, err
	}
	return false, nil
}

// processEvent handles one already-dequeued event (used when replaying the
// startup gate's buffer in order).
func (a *app) processEvent(e event, keys *parser) (bool, error) {
	keys.keys = a.keys
	keys.imeEnter = a.settings.imeEnter
	if e.call != nil {
		e.call()
		return false, nil
	}
	if e.t == nil {
		if e.ended {
			return true, e.err
		}
		keys.feed(a, e.data)
		return false, nil
	}
	if e.ended {
		a.exited(e.t, e.err)
		if len(a.tabs) == 0 {
			return true, e.err
		}
		if a.active == nil {
			return true, cmp.Or(e.err, errors.New("could not start another OMP session"))
		}
		return false, nil
	}
	return false, a.flushTabOutput(e.t, e.data, time.Now())
}

// dispatchStartupEvent feeds outer-terminal replies immediately while holding
// restored-tab output until the keyboard query is answered or the short reply
// window closes. This lets the first frame paint without waiting for the
// terminal while still negotiating the keyboard before OMP's startup query.
func (a *app) dispatchStartupEvent(e event, keys *parser) (bool, error) {
	g := a.consoleGate
	if g == nil {
		return a.handleEventBatch(e, keys)
	}
	if now := time.Now(); now.Before(g.deadline) {
		if e.call == nil && e.t == nil && !e.ended {
			keys.keys = a.keys
			keys.imeEnter = a.settings.imeEnter
			keys.feed(a, e.data)
			if len(g.seen) < 256 {
				g.seen = append(g.seen, e.data...)
			}
			if a.outer.kitty || a.outer.dropKeys != "" || keyReply.Match(g.seen) {
				return a.flushConsoleGate(keys)
			}
			return false, nil
		}
		g.pending = append(g.pending, e)
		return false, nil
	}
	if stop, err := a.flushConsoleGate(keys); stop {
		return true, err
	}
	return a.handleEventBatch(e, keys)
}

// startupTick releases buffered tab output once the keyboard reply window
// expires, so a terminal that never answers cannot hold OMP's output forever.
func (a *app) startupTick(now time.Time, keys *parser) (bool, error) {
	if g := a.consoleGate; g != nil && !now.Before(g.deadline) {
		return a.flushConsoleGate(keys)
	}
	return false, nil
}

// flushConsoleGate replays held tab events in order, coalescing consecutive
// PTY chunks for the same tab into one emulator write.
func (a *app) flushConsoleGate(keys *parser) (bool, error) {
	g := a.consoleGate
	if g == nil {
		return false, nil
	}
	a.consoleGate = nil
	pending := g.pending
	var batchTab *tab
	var batchData []byte
	now := time.Now()
	flush := func() error {
		if batchTab == nil {
			return nil
		}
		err := a.flushTabOutput(batchTab, batchData, now)
		batchTab = nil
		batchData = batchData[:0]
		return err
	}
	for _, e := range pending {
		if e.call == nil && e.t != nil && !e.ended {
			if batchTab == e.t {
				batchData = append(batchData, e.data...)
				continue
			}
			if err := flush(); err != nil {
				return true, err
			}
			batchTab = e.t
			batchData = append(batchData[:0], e.data...)
			continue
		}
		if err := flush(); err != nil {
			return true, err
		}
		if stop, err := a.processEvent(e, keys); stop {
			return true, err
		}
	}
	if err := flush(); err != nil {
		return true, err
	}
	return false, nil
}

// processTimer runs the periodic work on its own cadences. Deferred startup
// work (debounced checkpoint, cached Buddy launch) runs on every tick; the
// heavier directory polls and prewarm stay at ~120ms.
func (a *app) processTimer(now time.Time, last *time.Time) {
	a.flushCheckpoint(now, false)
	a.retryCachedBuddy(now)
	if now.Sub(*last) <= 120*time.Millisecond {
		return
	}
	pollStart := time.Now()
	a.resize()
	a.checkClose(now)
	a.pollStaleSerialFiles(now)
	a.checkSounds()
	a.pollPresence(now)
	panelStart := time.Now()
	a.pollPanel()
	panelDur := time.Since(panelStart)
	a.prewarm(now)
	a.pollSettings(now)
	a.pollTheme()
	a.pollGirlChannel()
	a.reportSendOverflow()
	*last = now
	if a.trace != nil {
		a.trace.poll(time.Since(pollStart), panelDur)
	}
}

// Prefer a pinned OMP installation. Never pick up omp from the project
// being worked on through a relative PATH component.
func resolveOMP(dir string) (string, error) {
	if env := os.Getenv("OMP_TABS_OMP"); env != "" {
		if !filepath.IsAbs(env) {
			return "", errors.New("OMP_TABS_OMP must be an absolute path to an executable")
		}
		if !executable(env) {
			return "", errors.New("OMP_TABS_OMP does not point to an executable file")
		}
		return env, nil
	}
	sibling := filepath.Join(dir, ompName)
	if executable(sibling) {
		return sibling, nil
	}
	if path, e := exec.LookPath(ompName); e == nil && filepath.IsAbs(path) {
		return path, nil
	}
	return "", errors.New(ompName + " not found. Install Oh My Pi, then set OMP_TABS_OMP to its full path or add its directory to PATH")
}

// Share the startup manifest with the PTY fixtures on Unix.
var launcherAssets = []string{
	"omp-tabs.yml", "omp-tabs-host.ts", "omp-tabs-folds.ts", "omp-tabs-writes.ts",
	"omp-tabs-progress.ts", "omp-tabs-admin.ts", "omp-tabs-library.ts", "omp-tabs-look.ts",
	"omp-tabs-views.ts", "omp-tabs-terminals.ts", "omp-tabs-subsessions.ts", "omp-tabs-child.ts",
	"omp-tabs-irc.ts", "omp-tabs-tree.ts", "omp-tabs-mesh.ts",
	"omp-tabs-buddy.ts", "omp-tabs-buddy-observe.ts", "omp-tabs-buddy-search.ts",
	"omp-tabs-buddy-memory.ts", "omp-tabs-buddy-relay.ts", "omp-tabs-buddy-proactive.ts",
	"omp-tabs-buddy-triggers.ts", "omp-tabs-buddy-compact.ts", "omp-tabs-memory.ts", "omp-tabs-mcp.ts", "omp-tabs-workflow.ts", "omp-tabs-ultra.ts", "omp-tabs-waste.ts",
	"omp-tabs-theme.ts", "omp-tabs-thinking.ts", "omp-tabs-statusline.ts",
	"omp-tabs-girl.ts", "omp-tabs-girl-art.ts", "omp-tabs-girl-pet.ts", "omp-tabs-girl-pet-art.ts",
}

func run() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if target, e := filepath.EvalSymlinks(self); e == nil {
		self = target
	}
	dir := filepath.Dir(self)
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if physical, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = physical
	}
	exe, err := resolveOMP(dir)
	if err != nil {
		return err
	}
	config := filepath.Join(dir, "omp-tabs.yml")
	if _, err := os.Stat(exe); err != nil {
		return err
	}
	for _, name := range launcherAssets {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if os.Getenv("OMP_TABS_ACTIVE") == "1" {
		return errors.New("already running in OMP Tabs; use Alt+T")
	}
	w, h, err := size()
	if err != nil || w < 10 || h < 4 {
		return errors.New("start omp-tabs inside a terminal")
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, exitSignals...)
	defer signal.Stop(quit)
	restoreTerminal, err := enterTerminal()
	if err != nil {
		return err
	}
	defer restoreTerminal()
	settingsFile := settingsPath()
	stamp := fileStamp(settingsFile)
	preferences, problems := loadSettings(settingsFile)
	a := &app{keys: preferences.keys, forward: preferences.forward, exe: exe, cwd: cwd, folder: filepath.Base(cwd), config: config, self: self, admin: preferences.admin, w: w, h: h - 1, fullH: h, events: make(chan event, 128), girl: newGirlStage(os.Getenv("OMP_TABS_GIRL"))}
	a.trace = tracerFromEnv()
	if a.trace != nil {
		activeTracer.Store(a.trace)
		defer func() {
			activeTracer.Store(nil)
			a.trace.close()
		}()
	}
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H\x1b[?1003h\x1b[?1006h\x1b[?2004h" + askKeys + askColor)
	defer func() {
		fmt.Print(a.outer.restore() + terminalExitSeq)
	}()
	if len(problems) > 0 {
		a.alert("omp-tabs.yml: " + problems[0].Error())
		a.until = time.Now().Add(12 * time.Second)
	}
	a.settings = preferences
	a.settingsFile, a.settingsStamp = settingsFile, stamp
	// Paint the first frame with the built-in theme; the OMP config read,
	// bundled-theme install and theme discovery run after that in the
	// background (startThemeLoad) and apply when they arrive.
	a.applyActiveTheme()
	a.clipboard = writeSelectedText
	a.controlDir, err = os.MkdirTemp("", "omp-tabs-ctrl-")
	if err != nil {
		return err
	}
	a.initControlDir()
	// Recover leftovers from launcher crashes after claiming this window's
	// own directory. Only directories proven dead with no live tab process
	// are removed; this window's directory is always kept.
	reclaimStaleControlDirs(os.TempDir(), os.Getpid(), a.controlDir)
	stopAdmin, err := a.startAdminGate()
	if err != nil {
		a.admin = "off"
		a.alert(local("管理员工具不可用：", "Administrator tools unavailable: ") + err.Error())
	}
	defer func() { stopAdmin(); a.cleanup(); a.storage.close() }()
	a.startSound(dir)
	if a.chimes != nil {
		defer close(a.chimes)
	}
	var saved checkpoint
	a.storage, saved, err = openWorkspace(cwd)
	if err != nil {
		a.alert(local("无法保存项目布局，本次仅临时使用", "Project storage unavailable. Temporary window."))
	}
	if a.storage != nil {
		a.reconcileStaleWorkspaceLocks()
	}
	if saved.SessionDir != "" {
		cleanupStaleTreeLock(saved.SessionDir)
	}
	a.side.open = saved.Sidebar
	a.fullH = h
	a.fit(w, h-a.barRows())
	go readConsole(a.events)
	if err = a.restore(saved); err != nil {
		return err
	}
	if !keyRecords {
		a.consoleGate = &eventGate{deadline: time.Now().Add(300 * time.Millisecond)}
	}
	if a.side.open || len(a.tabs) > 1 {
		a.requestHistory()
	}
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	keys := parser{keys: a.keys, records: keyRecords, imeEnter: a.settings.imeEnter}
	last := time.Now()
	a.paint()
	a.relay()
	// Slow appearance discovery begins only after the first frame is on screen.
	a.startThemeLoad()
	for len(a.tabs) > 0 {
		select {
		case <-quit:
			return nil
		case e := <-a.events:
			if stop, err := a.dispatchStartupEvent(e, &keys); stop {
				return err
			}
		case now := <-timer.C:
			if a.trace != nil {
				a.trace.tick(now, a)
			}
			if stop, err := a.startupTick(now, &keys); stop {
				return err
			}
			keys.keys = a.keys
			keys.imeEnter = a.settings.imeEnter
			keys.flush(a)
			a.selectionTick(now)
			// The clock only repaints; slow polls, prewarm and writes run on
			// their own cadences so input stays responsive.
			a.processTimer(now, &last)
			a.paint()
			a.tracedRelay()
		}
	}
	return nil
}

func main() {
	if handled, _ := terminalGuardMain(os.Args[1:]); handled {
		return
	}
	if handled, err := adminMain(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, "OMP Tabs:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 {
		fmt.Println("OMP Tabs " + version + " | Ctrl+Q switch, Alt+B sidebar, Alt+T new, Alt+W close, Alt+Shift+S settings, Ctrl+O details")
		if os.Args[1] != "--version" {
			fmt.Println("Run omp-tabs without arguments in a terminal. See README.md for setup.")
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "OMP Tabs:", err)
		os.Exit(1)
	}
}
