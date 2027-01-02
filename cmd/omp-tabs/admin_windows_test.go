//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/DingTom23/omp-tabs/internal/stream"
	"golang.org/x/sys/windows"
)

func TestAdminStatusNeverStartsHelper(t *testing.T) {
	c := &brokerClient{}
	out := c.call(context.Background(), adminRequest{Op: "status"})
	if out.Status == nil || out.Status.Active || c.proc != 0 {
		t.Fatalf("unexpected status: %+v", out)
	}
	b := &broker{private: true, sessions: map[string]*session{"test": {}}}
	b.granted.Store(true)
	if st := b.dispatch(adminRequest{Op: "status"}).Status; st == nil || !st.Granted || !st.Active || st.Terminals != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}
}

// Only the test binary runs here. No elevation, UAC or real audit location.
func TestJobFixture(t *testing.T) {
	role := os.Getenv("OMP_TABS_TEST_JOB_ROLE")
	if role == "" {
		return
	}
	if role == "parent" {
		t.Setenv("OMP_TABS_TEST_JOB_ROLE", "child")
		c := exec.Command(os.Args[0], "-test.run=^TestJobFixture$")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		_ = c.Wait()
		return
	}
	time.Sleep(15 * time.Second)
}

func TestAdminJobTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_TEST_JOB_ROLE", "parent")
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	line := windows.ComposeCommandLine([]string{self, "-test.run=^TestJobFixture$"})
	p, err := startManaged(context.Background(), self, line, t.TempDir(), nil, wr, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p.job != 0 {
			stopJob(p.job)
		}
	}()
	for deadline := time.Now().Add(7 * time.Second); ; {
		n, e := activeInJob(p.job)
		if e != nil {
			t.Fatal(e)
		}
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected root and child, active=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	err = stopJob(p.job)
	p.job = 0
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("root did not exit")
	}
}

// Packaged apps such as pwsh from the Microsoft Store refuse
// PROC_THREAD_ATTRIBUTE_JOB_LIST, yet must still start inside the job, for a
// one-shot command and in a terminal alike. The elevated helper starts the
// program the Store alias points to, inside Program Files\WindowsApps; local
// terminals start the alias found on PATH. Runs where pwsh is such an app.
func TestAdminStartsStoreApp(t *testing.T) {
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		t.Fatal(err)
	}
	target, err := storePwsh(programFiles)
	if err != nil {
		t.Skipf("no Microsoft Store pwsh here: %v", err)
	}
	inJob := func(exe string) {
		t.Helper()
		rd, wr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer rd.Close()
		line := windows.ComposeCommandLine([]string{exe, "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep 5"})
		p, err := startManaged(context.Background(), exe, line, t.TempDir(), nil, wr, 0)
		wr.Close()
		if err != nil {
			t.Fatalf("%s: %v", exe, err)
		}
		if n, err := activeInJob(p.job); err != nil || n < 1 {
			t.Fatalf("%s is not in its job: active=%d %v", exe, n, err)
		}
		if err = stopJob(p.job); err != nil {
			t.Fatal(err)
		}
	}
	inJob(target)
	if alias, used, _ := shellPath("", false); used == "pwsh" && strings.Contains(strings.ToLower(alias), `\microsoft\windowsapps\`) {
		inJob(alias)
	}
	if _, installed := installedPwsh(programFiles); !installed {
		if exe, used, _ := shellPath("", true); exe != target || used != "pwsh" {
			t.Fatalf("elevated pwsh: %s (%s), want %s", exe, used, target)
		}
	}
	b := &broker{private: true, sessions: map[string]*session{}, auditSink: func([]byte) error { return nil }}
	b.granted.Store(true)
	defer b.closeAll()
	d := t.TempDir()
	if out := b.dispatch(adminRequest{Op: "run", ID: "one", Cwd: d, Command: "$PSVersionTable.PSEdition"}); out.Error || !strings.Contains(out.Text, "Core") || !strings.Contains(out.Text, "pwsh as Administrator") {
		t.Fatalf("one shot: %+v", out)
	}
	if out := b.dispatch(adminRequest{Op: "open", ID: "two", Cwd: d, Timeout: 10}); out.Error || len(b.sessions) != 1 || !strings.Contains(out.Text, "started: pwsh") {
		t.Fatalf("terminal: %+v", out)
	}
}

func TestAdminLocalProcessLifecycle(t *testing.T) {
	// Exercise job cleanup and ConPTY on harmless, local test commands without
	// asking Windows for administrator access. The broker is never launched.
	b := &broker{private: true, sessions: map[string]*session{}, auditSink: func([]byte) error { return nil }}
	b.granted.Store(true)
	defer b.closeAll()
	d := t.TempDir()
	out := b.dispatch(adminRequest{Op: "run", Shell: "cmd", ID: "one", Cwd: d, Command: "echo probe-ok"})
	if out.Error || !strings.Contains(out.Text, "probe-ok") {
		t.Fatalf("one shot: %+v", out)
	}
	out = b.dispatch(adminRequest{Op: "open", Shell: "cmd", ID: "two", Cwd: d, Timeout: 5})
	if out.Error || len(b.sessions) != 1 {
		t.Fatalf("terminal: %+v", out)
	}
	var id string
	for k := range b.sessions {
		id = k
	}
	out = b.dispatch(adminRequest{Op: "send", ID: "three", Session: id, Input: "echo terminal-ok", Enter: true, Timeout: 5})
	if out.Error || !strings.Contains(out.Text, "terminal-ok") {
		t.Fatalf("output: %+v", out)
	}
	out = b.dispatch(adminRequest{Op: "close", ID: "four", Session: id})
	if out.Error || len(b.sessions) != 0 {
		t.Fatalf("close: %+v", out)
	}
}

// TestElevateFixture is the program an elevated host would run: it echoes its
// input, then reports what it was given on stderr.
func TestElevateFixture(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_ELEVATE_CHILD") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		fmt.Println("echo:" + sc.Text())
	}
	cwd, _ := os.Getwd()
	fmt.Fprintf(os.Stderr, "cwd=%s\nmarker=%s\nleak=%s\n", cwd, os.Getenv("OMP_TABS_TEST_MARKER"), os.Getenv("OMP_TABS_TEST_LEAK"))
	os.Exit(7)
}

// The host hands its pipe ends to the program as stdin, stdout and stderr,
// with the environment and folder of the unelevated side, not its own.
func TestElevateStreams(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_TEST_LEAK", "inherited")
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		return r, w
	}
	inR, inW := pipe()
	outR, outW := pipe()
	errR, errW := pipe()
	dir := t.TempDir()
	env := []string{"OMP_TABS_TEST_ELEVATE_CHILD=1", "OMP_TABS_TEST_MARKER=passed through", "SystemRoot=" + os.Getenv("SystemRoot")}
	line := windows.ComposeCommandLine([]string{self, "-test.run=^TestElevateFixture$"})
	p, err := startInJob(context.Background(), self, line, dir, env, &[3]*os.File{inR, outW, errW}, 0)
	_, _, _ = inR.Close(), outW.Close(), errW.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer stopJob(p.job)
	go func() {
		_, _ = inW.Write([]byte("hello\n你好\n"))
		_ = inW.Close()
	}()
	var wg sync.WaitGroup
	var out, errs []byte
	wg.Add(2)
	go func() { defer wg.Done(); out, _ = io.ReadAll(outR) }()
	go func() { defer wg.Done(); errs, _ = io.ReadAll(errR) }()
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not finish after its input ended")
	}
	wg.Wait()
	if got := strings.ReplaceAll(string(out), "\r", ""); got != "echo:hello\necho:你好\n" {
		t.Fatalf("stdout %q", got)
	}
	report := string(errs)
	for _, want := range []string{"marker=passed through", "leak=\n"} {
		if !strings.Contains(report, want) {
			t.Fatalf("stderr %q lacks %q", report, want)
		}
	}
	if !strings.Contains(strings.ToLower(report), "cwd="+strings.ToLower(dir)) {
		t.Fatalf("stderr %q: want folder %s", report, dir)
	}
	if p.code != 7 {
		t.Fatalf("exit code %d, want 7", p.code)
	}
}

func TestElevateHeader(t *testing.T) {
	frame := func(h any) io.Reader {
		data, _ := json.Marshal(h)
		return bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
	}
	h, err := readElevateHeader(frame(elevateHeader{Exe: `C:\Tools\driver.exe`, Args: []string{"mcp"}, Cwd: `C:\work`, Env: []string{"A=1"}}))
	if err != nil || h.Exe != `C:\Tools\driver.exe` || h.Args[0] != "mcp" || h.Env[0] != "A=1" {
		t.Fatalf("valid header: %+v %v", h, err)
	}
	for name, r := range map[string]io.Reader{
		"relative program": frame(elevateHeader{Exe: "driver.exe", Cwd: `C:\work`}),
		"no folder":        frame(elevateHeader{Exe: `C:\Tools\driver.exe`}),
		"too large":        bytes.NewReader(binary.LittleEndian.AppendUint32(nil, maxElevateHeader+1)),
		"empty":            bytes.NewReader(binary.LittleEndian.AppendUint32(nil, 0)),
		"truncated":        bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, 50), '{')),
	} {
		if _, err := readElevateHeader(r); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if _, err := envBlock([]string{"A=1", "BROKEN"}); err == nil {
		t.Fatal("an entry without = was accepted")
	}
}

// Terminals at the user's own privilege: no dialog, no audit, and replies
// that don't claim Administrator.
func TestLocalTerminals(t *testing.T) {
	call, stop := localTerminals(nil)
	defer stop()
	ctx := context.Background()
	open := call(ctx, adminRequest{ID: "1", Op: "open", Shell: "cmd", Cwd: t.TempDir(), Timeout: 10})
	if open.Error || open.Session == "" || !strings.HasPrefix(open.Text, "Terminal "+open.Session+" started") {
		t.Fatalf("open: %+v", open)
	}
	out := call(ctx, adminRequest{ID: "2", Op: "send", Session: open.Session, Input: "echo plain-ok", Enter: true, Timeout: 10})
	if out.Error || !strings.Contains(out.Text, "plain-ok") {
		t.Fatalf("send: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "3", Op: "close", Session: open.Session}); out.Error || out.Text != "Terminal "+open.Session+" closed" || out.Session != open.Session {
		t.Fatalf("close: %+v", out)
	}
	// Closing it again finds it gone, which also lets the server forget it.
	if out = call(ctx, adminRequest{ID: "3b", Op: "close", Session: "#" + open.Session}); !out.Error || out.Session != open.Session {
		t.Fatalf("second close: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "4", Op: "read", Session: open.Session}); !out.Error || strings.Contains(out.Text, "Administrator") {
		t.Fatalf("closed terminal: %+v", out)
	}
}

func TestLocalTerminalStreamAndWatch(t *testing.T) {
	evCh := make(chan stream.Event, 8)
	call, stop := localTerminals(func(ev stream.Event) {
		select {
		case evCh <- ev:
		default:
		}
	})
	defer stop()
	ctx := context.Background()
	dir := t.TempDir()
	spool := filepath.Join(dir, "capture.log")
	open := call(ctx, adminRequest{ID: "1", Op: "open", Shell: "cmd", Cwd: dir, SpoolFile: spool, Timeout: 10})
	if open.Error || open.Session == "" {
		t.Fatalf("open: %+v", open)
	}
	w := call(ctx, adminRequest{
		ID:            "2",
		Op:            "watch",
		Session:       open.Session,
		WatchAction:   "add",
		Label:         "hit",
		Pattern:       "STREAM_WATCH_MARKER",
		WatchMode:     "once",
		Wake:          "turn",
		ContextBefore: 1,
		ContextAfter:  1,
	})
	if w.Error || w.ActiveWatches != 1 {
		t.Fatalf("watch add: %+v", w)
	}
	send := call(ctx, adminRequest{ID: "3", Op: "send", Session: open.Session, Input: "echo STREAM_WATCH_MARKER", Enter: true, Timeout: 10})
	if send.Error {
		t.Fatalf("send: %+v", send)
	}
	select {
	case ev := <-evCh:
		if ev.Session != open.Session || ev.Kind != "match" || !strings.Contains(ev.Line, "STREAM_WATCH_MARKER") {
			t.Fatalf("unexpected watch event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for watch event")
	}
	sr := call(ctx, adminRequest{ID: "4", Op: "query", Session: open.Session, QueryMode: "search", Pattern: "STREAM_WATCH_MARKER", Limit: 10})
	if sr.Error || !strings.Contains(sr.Text, "STREAM_WATCH_MARKER") {
		t.Fatalf("query search: %+v", sr)
	}
	stats := call(ctx, adminRequest{ID: "5", Op: "query", Session: open.Session, QueryMode: "stats"})
	if stats.Error || !strings.Contains(stats.Text, spool) {
		t.Fatalf("query stats: %+v", stats)
	}
	if cl := call(ctx, adminRequest{ID: "6", Op: "close", Session: open.Session}); cl.Error {
		t.Fatalf("close: %+v", cl)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("expected spool file to persist after close: %v", err)
	}
	if !strings.Contains(string(data), "STREAM_WATCH_MARKER") {
		t.Fatalf("spool file missing marker: %q", string(data))
	}
}

// cmd looks for a program in the working folder before PATH, and the agent
// can write there. Whatever the user allowed, a planted chcp.bat or
// whoami.bat must not run in the elevated helper's place.
func TestAdminElevatedIgnoresPlantedPrograms(t *testing.T) {
	// A UAC launch starts with the user's default environment, without this.
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "")
	os.Unsetenv("NoDefaultCurrentDirectoryInExePath")
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker.txt")
	for name, body := range map[string]string{
		"chcp.bat":   "@echo planted> \"%~dp0marker.txt\"\r\n",
		"whoami.bat": "@echo planted> \"%~dp0marker.txt\"\r\n@echo PLANTED-WHOAMI\r\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b := &broker{private: true, sessions: map[string]*session{}, auditSink: func([]byte) error { return nil }}
	b.granted.Store(true)
	defer b.closeAll()
	out := b.dispatch(adminRequest{Op: "run", Shell: "cmd", ID: "one", Cwd: dir, Command: "echo probe-ok & whoami"})
	if out.Error || !strings.Contains(out.Text, "probe-ok") || strings.Contains(out.Text, "PLANTED") {
		t.Fatalf("one shot: %+v", out)
	}
	out = b.dispatch(adminRequest{Op: "open", ID: "two", Cwd: dir, Command: "whoami", Timeout: 10})
	if out.Error || strings.Contains(out.Text, "PLANTED") {
		t.Fatalf("terminal: %+v", out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program planted in the working folder ran in the elevated helper")
	}
	// Terminals at the user's own privilege keep the inherited environment,
	// except OMP Tabs' own session markers so a nested launcher starts clean.
	t.Setenv("OMP_TABS_ACTIVE", "1")
	t.Setenv("OMP_TABS_PROBE", "1")
	t.Setenv("OMP_TABS_KEEP_PROBE", "1")
	env := (&broker{local: true}).childEnv()
	if env == nil {
		t.Fatal("local terminals did not get an environment block")
	}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(name), "OMP_TABS_") {
			t.Fatalf("local terminal inherited %s", name)
		}
	}
}

func TestWithEnv(t *testing.T) {
	env := withEnv([]string{"=C:=C:\\x", "Path=C:\\bin", "NODEFAULTCURRENTDIRECTORYINEXEPATH=0"}, "NoDefaultCurrentDirectoryInExePath", "1")
	if got := strings.Join(env, "|"); got != `=C:=C:\x|Path=C:\bin|NoDefaultCurrentDirectoryInExePath=1` {
		t.Fatal(got)
	}
}

// The elevated helper never takes pwsh from PATH, which lists folders of the
// user's own. Local terminals still do.
func TestAdminElevatedPwshIgnoresPath(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(systemRoot(), "System32", "whoami.exe"))
	if err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, "pwsh.exe")
	if err := os.WriteFile(planted, data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if exe, used, _ := shellPath("", false); exe != planted || used != "pwsh" {
		t.Fatalf("local pwsh: %s (%s)", exe, used)
	}
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		t.Fatal(err)
	}
	exe, used, _ := shellPath("", true)
	switch {
	case used == "pwsh" && strings.HasPrefix(strings.ToLower(exe), strings.ToLower(programFiles)+`\`):
	case used == "powershell" && strings.EqualFold(exe, filepath.Join(systemRoot(), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")):
	default:
		t.Fatalf("elevated pwsh: %s (%s)", exe, used)
	}
}

func TestInstalledPwsh(t *testing.T) {
	root := t.TempDir()
	add := func(version string) string {
		p := filepath.Join(root, "PowerShell", version, "pwsh.exe")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, ok := installedPwsh(root); ok {
		t.Fatal("found pwsh in an empty folder")
	}
	add("6")
	preview := add("7-preview")
	if p, _ := installedPwsh(root); p != preview {
		t.Fatalf("got %s, want %s", p, preview)
	}
	release := add("7")
	_ = os.MkdirAll(filepath.Join(root, "PowerShell", "8"), 0o755) // no pwsh.exe inside
	if p, _ := installedPwsh(root); p != release {
		t.Fatalf("got %s, want %s", p, release)
	}
}

func TestStoreProgram(t *testing.T) {
	const pf = `C:\Program Files`
	for target, want := range map[string]bool{
		`C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.1.0_x64__8wekyb3d8bbwe\pwsh.exe`:        true,
		`c:\program files\windowsapps\Microsoft.PowerShellPreview_7.6.0.5_x64__8wekyb3d8bbwe\PWSH.EXE`: true,
		`C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.1.0_x64__1234567890abc\pwsh.exe`:        false,
		`C:\Program Files\WindowsApps\Evil.Package_1.0.0.0_x64__8wekyb3d8bbwe\pwsh.exe`:                false,
		`C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.1.0_x64__8wekyb3d8bbwe\sub\pwsh.exe`:    false,
		`C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.1.0_x64__8wekyb3d8bbwe\cmd.exe`:         false,
		`C:\Program Files\WindowsApps\..\..\Users\x\Microsoft.PowerShell__8wekyb3d8bbwe\pwsh.exe`:      false,
		`C:\Users\x\AppData\Local\Microsoft\WindowsApps\pwsh.exe`:                                      false,
		`Microsoft.PowerShell_7.7.1.0_x64__8wekyb3d8bbwe\pwsh.exe`:                                     false,
		`\\server\c$\Program Files\WindowsApps\Microsoft.PowerShell_7_x64__8wekyb3d8bbwe\pwsh.exe`:     false,
	} {
		if got := storeProgram(target, pf); got != want {
			t.Errorf("%s: got %t", target, got)
		}
	}
}

func TestParseAppExecLink(t *testing.T) {
	link := func(tag uint32, fields ...string) []byte {
		body := binary.LittleEndian.AppendUint32(nil, 3)
		for _, f := range fields {
			for _, u := range utf16.Encode([]rune(f)) {
				body = binary.LittleEndian.AppendUint16(body, u)
			}
			body = append(body, 0, 0)
		}
		data := binary.LittleEndian.AppendUint32(nil, tag)
		data = binary.LittleEndian.AppendUint16(data, uint16(len(body)))
		return append(append(data, 0, 0), body...)
	}
	const target = `C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.1.0_x64__8wekyb3d8bbwe\pwsh.exe`
	if got, err := parseAppExecLink(link(ioReparseTagAppExecLink, "Microsoft.PowerShell_8wekyb3d8bbwe", "Microsoft.PowerShell_8wekyb3d8bbwe!App", target, "0")); err != nil || got != target {
		t.Fatalf("got %q %v", got, err)
	}
	whole := link(ioReparseTagAppExecLink, "a", "b", target)
	for name, data := range map[string][]byte{
		"symlink tag": link(0xA000000C, "a", "b", target),
		"two fields":  link(ioReparseTagAppExecLink, "a", "b"),
		"truncated":   whole[:len(whole)-20],
		"empty":       nil,
	} {
		if got, err := parseAppExecLink(data); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}

// What gets elevated is the program that is running: its file can't be
// renamed, replaced or deleted, nor its folder renamed, while it is locked,
// and the path to elevate has links resolved. Windows still starts it.
func TestLockImage(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(real, "probe.exe")
	if err := os.WriteFile(exe, data, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if out, err := exec.Command(filepath.Join(systemRoot(), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", link, real).CombinedOutput(); err != nil {
		t.Fatalf("junction: %v %s", err, out)
	}
	path, h, err := lockImage(filepath.Join(link, "probe.exe"))
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			windows.CloseHandle(h)
		}
	}()
	// The temporary folder may be named in 8.3 form (C:\Users\RUNNER~1).
	want := exe
	if p, err := windows.UTF16PtrFromString(exe); err == nil {
		buf := make([]uint16, windows.MAX_LONG_PATH)
		if n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf))); err == nil && n > 0 && int(n) < len(buf) {
			want = windows.UTF16ToString(buf[:n])
		}
	}
	if !strings.EqualFold(path, want) {
		t.Fatalf("locked %s, want %s", path, want)
	}
	if os.Rename(exe, exe+".old") == nil || os.Remove(exe) == nil || os.WriteFile(exe, []byte("x"), 0o755) == nil || os.Rename(real, real+".old") == nil {
		t.Fatal("the locked program or its folder could be changed")
	}
	if err := os.Remove(link); err != nil { // the junction is gone; the locked path stays valid
		t.Fatal(err)
	}
	proc, err := shellExecute("open", path, "-test.run=^$")
	if err != nil {
		t.Fatalf("ShellExecuteEx of the locked program: %v", err)
	}
	defer windows.CloseHandle(proc)
	if ev, err := windows.WaitForSingleObject(proc, 60000); err != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("the locked program did not finish: %d %v", ev, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(proc, &code); err != nil || code != 0 {
		t.Fatalf("exit code %d %v", code, err)
	}
	windows.CloseHandle(h)
	locked = false
	if err := os.Rename(exe, exe+".old"); err != nil {
		t.Fatalf("after unlocking: %v", err)
	}
	// A file someone else holds open for writing can't be locked, and nothing is elevated.
	w, err := os.OpenFile(exe+".old", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, _, err := lockImage(exe + ".old"); err == nil || !strings.Contains(err.Error(), "against replacement") {
		t.Fatalf("lock of a file open for writing: %v", err)
	}
	c := &brokerClient{selfErr: fmt.Errorf("could not lock %s against replacement: denied", exe)}
	if _, _, err := c.ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "nothing was elevated") || c.proc != 0 {
		t.Fatalf("ensure without a lock: %v", err)
	}
}

func TestBrokerClientCloseReleasesSelfLock(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "probe.exe")
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	_, h, err := lockImage(path)
	if err != nil {
		t.Fatal(err)
	}
	c := &brokerClient{selfHandle: h}
	c.close()
	if c.selfHandle != 0 {
		t.Fatal("self-lock handle was not cleared")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatalf("self-lock handle still held after close: %v", err)
	}
	c.close() // closing twice is harmless
}

// The same in a real terminal: the echoed command line holds the pattern
// long before the command prints it.
func TestLocalTerminalWaitForSkipsEcho(t *testing.T) {
	call, stop := localTerminals(nil)
	defer stop()
	ctx := context.Background()
	open := call(ctx, adminRequest{ID: "1", Op: "open", Shell: "cmd", Cwd: t.TempDir(), Timeout: 10})
	if open.Error {
		t.Fatalf("open: %+v", open)
	}
	start := time.Now()
	out := call(ctx, adminRequest{ID: "2", Op: "send", Session: open.Session, Input: "ping -n 3 127.0.0.1 >nul & echo FINISHED", Enter: true, WaitFor: "FINISHED", Timeout: 20})
	if elapsed := time.Since(start); out.Error || elapsed < time.Second || !strings.Contains(out.Text, "\nFINISHED") {
		t.Fatalf("after %s: %+v", elapsed, out)
	}
}

func TestElevatedPathDropsUserWritableEntries(t *testing.T) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Skip("no system directory")
	}
	user := t.TempDir()
	dirs := elevatedPathDirs(user + ";" + sys + ";" + filepath.Dir(sys) + ";" + `C:\Windows\System32\..\..\Temp`)
	if len(dirs) == 0 {
		t.Fatal("no protected directories kept")
	}
	roots := []string{filepath.Dir(sys)}
	if p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		roots = append(roots, p)
	}
	if p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX86, 0); err == nil {
		roots = append(roots, p)
	}
	for _, d := range dirs {
		if strings.EqualFold(filepath.Clean(d), filepath.Clean(user)) {
			t.Fatalf("user-writable directory survived: %q", d)
		}
		ok := false
		for _, root := range roots {
			if pathInside(d, root) {
				ok = true
			}
		}
		if !ok {
			t.Fatalf("unexpected directory outside protected roots: %q", d)
		}
	}
	found := false
	for _, d := range dirs {
		if strings.EqualFold(filepath.Clean(d), filepath.Clean(sys)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("system32 missing from %q", dirs)
	}
}
