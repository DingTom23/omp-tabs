//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

var (
	procShellExecuteExW  = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	procWaitNamedPipeW   = kernel32.NewProc("WaitNamedPipeW")
	procCreateActCtxW    = kernel32.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32.NewProc("ActivateActCtx")
	procDeactivateActCtx = kernel32.NewProc("DeactivateActCtx")
	procSendMessageW     = user32.NewProc("SendMessageW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procMessageBeep      = user32.NewProc("MessageBeep")
)

// ---- MCP side: start the broker once, then one pipe connection per request.

type brokerClient struct {
	mu         sync.Mutex
	bypass     bool
	private    bool
	self       string // this program, locked against replacement
	selfHandle windows.Handle
	selfErr    error
	pipe       string
	proc       windows.Handle
	pid        uint32
}

func adminClient(bypass, private bool) (adminCaller, func()) {
	c := &brokerClient{bypass: bypass, private: private}
	c.self, c.selfHandle, c.selfErr = lockSelf()
	return c.call, c.close
}

// close releases the helper process handle and the self-lock handle. Closing
// the self lock is safe here because an admin-mcp server has stopped serving
// requests before its deferred stop runs.
func (c *brokerClient) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc != 0 {
		_ = windows.CloseHandle(c.proc)
		c.proc = 0
	}
	if c.selfHandle != 0 {
		_ = windows.CloseHandle(c.selfHandle)
		c.selfHandle = 0
	}
}

func (c *brokerClient) call(ctx context.Context, r adminRequest) adminReply {
	if ctx.Err() != nil {
		return failed("cancelled")
	}
	if r.Op == "revoke" {
		return c.revoke(r.ID)
	}
	if r.Op == "status" {
		// Never start or restart the helper just to answer /admin.
		if !c.mu.TryLock() {
			return adminReply{Status: &adminStatus{Starting: true}}
		}
		pipe, pid := c.pipe, c.pid
		var alive bool
		if c.proc != 0 {
			ev, err := windows.WaitForSingleObject(c.proc, 0)
			alive = err == nil && ev == uint32(windows.WAIT_TIMEOUT)
		}
		c.mu.Unlock()
		if !alive {
			return adminReply{Status: &adminStatus{}}
		}
		out, err := exchange(pipe, pid, r)
		if err != nil {
			return failed("helper status unavailable")
		}
		return out
	}
	if r.Op == "watch_poll" {
		// Never start or restart the helper just to poll watch events.
		// Contention with another request does not mean all watches ended.
		c.mu.Lock()
		pipe, pid := c.pipe, c.pid
		var alive bool
		if c.proc != 0 {
			ev, err := windows.WaitForSingleObject(c.proc, 0)
			alive = err == nil && ev == uint32(windows.WAIT_TIMEOUT)
		}
		c.mu.Unlock()
		if !alive {
			return adminReply{}
		}
		done := make(chan adminReply, 1)
		go func() {
			if ctx.Err() != nil {
				done <- adminReply{}
				return
			}
			out, err := exchange(pipe, pid, r)
			if err != nil {
				out = failed("the elevated helper stopped answering: %v", err)
			}
			done <- out
		}()
		select {
		case out := <-done:
			return out
		case <-ctx.Done():
			_, _ = exchange(pipe, pid, adminRequest{ID: r.ID, Op: "cancel"})
			return adminReply{}
		}
	}
	pipe, pid, err := c.ensure(ctx)
	if err != nil {
		return failed("%v", err)
	}
	if ctx.Err() != nil {
		return failed("cancelled")
	}
	done := make(chan adminReply, 1)
	go func() {
		if ctx.Err() != nil {
			done <- failed("cancelled")
			return
		}
		out, err := exchange(pipe, pid, r)
		if err != nil {
			out = failed("the elevated helper stopped answering: %v", err)
		}
		done <- out
	}()
	select {
	case out := <-done:
		return out
	case <-ctx.Done():
		_, _ = exchange(pipe, pid, adminRequest{ID: r.ID, Op: "cancel"})
		return failed("cancelled")
	}
}

// revoke ends the elevated helper with its terminals and grant. Later
// requests start a new helper that asks, whatever the configured mode.
func (c *brokerClient) revoke(id string) adminReply {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bypass = false
	if c.proc == 0 {
		return adminReply{Text: "revoked"}
	}
	if ev, err := windows.WaitForSingleObject(c.proc, 0); err == nil && ev == uint32(windows.WAIT_TIMEOUT) {
		_, _ = exchange(c.pipe, c.pid, adminRequest{ID: id, Op: "quit"})
		if ev, _ = windows.WaitForSingleObject(c.proc, 5000); ev != windows.WAIT_OBJECT_0 {
			_ = windows.TerminateProcess(c.proc, 1)
		}
	}
	_ = windows.CloseHandle(c.proc)
	c.proc = 0
	return adminReply{Text: "revoked"}
}

// ensure starts the broker through UAC unless it is still running.
func (c *brokerClient) ensure(ctx context.Context) (string, uint32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if c.proc != 0 {
		if ev, _ := windows.WaitForSingleObject(c.proc, 0); ev == uint32(windows.WAIT_TIMEOUT) {
			return c.pipe, c.pid, nil
		}
		_ = windows.CloseHandle(c.proc)
		c.proc = 0
	}
	if c.selfErr != nil {
		return "", 0, fmt.Errorf("%v, so nothing was elevated", c.selfErr)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", 0, err
	}
	pipe := fmt.Sprintf(`\\.\pipe\omp-tabs-admin-%d-%s`, os.Getpid(), hex.EncodeToString(nonce))
	args := []string{"admin-broker", "--pipe=" + pipe, "--parent=" + strconv.Itoa(os.Getpid()), "--lang=" + uiLanguage}
	if c.bypass {
		args = append(args, "--bypass")
	}
	if c.private {
		args = append(args, "--private")
	}
	proc, err := elevate(c.self, windows.ComposeCommandLine(args))
	if err != nil {
		return "", 0, err
	}
	pid, err := windows.GetProcessId(proc)
	if err != nil {
		_ = windows.CloseHandle(proc)
		return "", 0, err
	}
	name, _ := windows.UTF16PtrFromString(pipe)
	for deadline := time.Now().Add(20 * time.Second); ; {
		if ok, _, _ := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(name)), 100); ok != 0 {
			break
		}
		if ev, _ := windows.WaitForSingleObject(proc, 100); ev == windows.WAIT_OBJECT_0 {
			var code uint32
			_ = windows.GetExitCodeProcess(proc, &code)
			_ = windows.CloseHandle(proc)
			return "", 0, fmt.Errorf("the elevated helper exited with code %d before it was ready", code)
		}
		if time.Now().After(deadline) {
			_ = windows.TerminateProcess(proc, 1)
			_ = windows.CloseHandle(proc)
			return "", 0, errors.New("the elevated helper did not start within 20 seconds")
		}
	}
	c.pipe, c.pid, c.proc = pipe, pid, proc
	return pipe, pid, nil
}

type shellExecuteInfo struct {
	size      uint32
	mask      uint32
	hwnd      uintptr
	verb      *uint16
	file      *uint16
	params    *uint16
	dir       *uint16
	show      int32
	instApp   uintptr
	idList    uintptr
	class     *uint16
	hkeyClass uintptr
	hotKey    uint32
	icon      uintptr
	process   windows.Handle
}

// elevate runs file through the "runas" verb, which shows the real UAC
// prompt when Windows is set to ask. The new console stays hidden.
func elevate(file, params string) (windows.Handle, error) {
	proc, err := shellExecute("runas", file, params)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return 0, errors.New("the user declined the Windows UAC prompt, so nothing ran as Administrator")
	}
	if err != nil {
		return 0, fmt.Errorf("could not start the elevated helper: %w", err)
	}
	return proc, nil
}

func shellExecute(verb, file, params string) (windows.Handle, error) {
	const (
		maskNoCloseProcess = 0x40
		maskNoAsync        = 0x100
		maskFlagNoUI       = 0x400
	)
	v, _ := windows.UTF16PtrFromString(verb)
	f, _ := windows.UTF16PtrFromString(file)
	p, _ := windows.UTF16PtrFromString(params)
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(file))
	info := shellExecuteInfo{mask: maskNoCloseProcess | maskNoAsync | maskFlagNoUI, verb: v, file: f, params: p, dir: dir, show: windows.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0, err
	}
	if info.process == 0 {
		return 0, errors.New("no process was started")
	}
	return info.process, nil
}

// lockSelf keeps this program's own file open for the life of the process,
// without FILE_SHARE_WRITE or FILE_SHARE_DELETE. Windows lets anyone who may
// write the folder rename a running executable and put another file under
// its name, and the folder OMP Tabs is extracted to belongs to the user, so
// an agent could otherwise have its own program elevated in place of the
// helper. It returns the locked file's path, with links resolved, to elevate.
func lockSelf() (string, windows.Handle, error) {
	self, err := os.Executable()
	if err != nil {
		return "", 0, fmt.Errorf("could not find this program to lock it against replacement: %w", err)
	}
	path, h, err := lockImage(self)
	if err != nil {
		return "", 0, err
	}
	return path, h, nil
}

// lockImage opens path so that it can't be written, renamed or deleted, nor
// its folders renamed, while the handle stays open. Windows can still run it.
func lockImage(path string) (string, windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", 0, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return "", 0, fmt.Errorf("could not lock %s against replacement: %w", path, err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err == nil && (n == 0 || int(n) >= len(buf)) {
		err = errors.New("path too long")
	}
	if err != nil {
		_ = windows.CloseHandle(h)
		return "", 0, fmt.Errorf("could not lock %s against replacement: %w", path, err)
	}
	final := windows.UTF16ToString(buf[:n])
	switch {
	case strings.HasPrefix(final, `\\?\UNC\`):
		final = `\\` + final[len(`\\?\UNC\`):]
	case strings.HasPrefix(final, `\\?\`):
		final = final[len(`\\?\`):]
	}
	return final, h, nil
}

// exchange sends one request and reads one reply. It refuses a pipe served
// by any process other than the broker it started.
func exchange(pipe string, pid uint32, r adminRequest) (adminReply, error) {
	name, _ := windows.UTF16PtrFromString(pipe)
	var h windows.Handle
	var err error
	for range 50 {
		h, err = windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		// Between two pipe instances the name may briefly be busy or absent.
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(name)), 200)
		} else if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			time.Sleep(20 * time.Millisecond)
		} else {
			break
		}
	}
	if err != nil {
		return adminReply{}, err
	}
	f := os.NewFile(uintptr(h), pipe)
	defer f.Close()
	var server uint32
	if err = windows.GetNamedPipeServerProcessId(h, &server); err != nil || server != pid {
		return adminReply{}, errors.New("the admin pipe belongs to another process")
	}
	b, _ := json.Marshal(r)
	if _, err = f.Write(append(b, '\n')); err != nil {
		return adminReply{}, err
	}
	var out adminReply
	err = json.NewDecoder(f).Decode(&out)
	return out, err
}

// ---- Broker side. It runs elevated and trusts only the MCP server that started it.

// childEnv is the environment of the programs the broker starts. Elevated,
// cmd must not look for programs in the working folder before PATH: an agent
// can write there, and a chcp.bat or python.bat of its own would run in place
// of the command the user allowed. Terminals at the user's own privilege
// inherit the environment, minus OMP Tabs' own session markers.
func (b *broker) childEnv() []string {
	env := withoutSessionEnv(os.Environ())
	if b.local {
		return env
	}
	env = withEnv(env, "NoDefaultCurrentDirectoryInExePath", "1")
	return withEnv(env, "PATH", strings.Join(elevatedPathDirs(envValue(env, "PATH")), string(os.PathListSeparator)))
}

func envValue(env []string, name string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// pathInside reports whether dir is root or lies below it. Both paths are
// already cleaned absolute paths.
func pathInside(dir, root string) bool {
	d, r := strings.ToLower(filepath.Clean(dir)), strings.ToLower(filepath.Clean(root))
	if d == r {
		return true
	}
	if !strings.HasSuffix(r, `\`) {
		r += `\`
	}
	return strings.HasPrefix(d, r)
}

// elevatedPathDirs rebuilds PATH for programs started elevated. Only standard
// Windows/Program Files directories, plus entries already in PATH that resolve
// (lexically and after symlinks/junctions) inside those protected roots, are
// kept. A non-admin agent can write to the user profile and often to the
// working folder, and both are commonly on PATH; a fake git.exe or python.exe
// there must not run in place of the command the dialog showed.
func elevatedPathDirs(current string) []string {
	var roots []string
	addRoot := func(p string) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		p = filepath.Clean(p)
		for _, r := range roots {
			if strings.EqualFold(r, p) {
				return
			}
		}
		roots = append(roots, p)
	}
	if sys, err := windows.GetSystemDirectory(); err == nil && sys != "" {
		addRoot(sys)
		addRoot(filepath.Dir(sys))
		addRoot(filepath.Join(sys, "Wbem"))
		addRoot(filepath.Join(sys, "WindowsPowerShell", "v1.0"))
		addRoot(filepath.Join(sys, "OpenSSH"))
	} else if root := envValue(os.Environ(), "SystemRoot"); root != "" {
		addRoot(root)
		addRoot(filepath.Join(root, "System32"))
		addRoot(filepath.Join(root, "System32", "Wbem"))
		addRoot(filepath.Join(root, "System32", "WindowsPowerShell", "v1.0"))
		addRoot(filepath.Join(root, "System32", "OpenSSH"))
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		if p, err := windows.KnownFolderPath(id, 0); err == nil && p != "" {
			addRoot(p)
		}
	}
	seen := map[string]bool{}
	var out []string
	addDir := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		key := strings.ToLower(dir)
		if seen[key] {
			return
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		real := dir
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			real = r
		}
		protected := false
		for _, root := range roots {
			if pathInside(dir, root) && pathInside(real, root) {
				protected = true
				break
			}
		}
		if !protected {
			return
		}
		seen[key] = true
		out = append(out, dir)
	}
	for _, root := range roots {
		addDir(root)
	}
	for _, p := range filepath.SplitList(current) {
		addDir(p)
	}
	return out
}

func adminBroker(args []string) error {
	fs := flag.NewFlagSet("admin-broker", flag.ContinueOnError)
	pipe := fs.String("pipe", "", "")
	parent := fs.Int("parent", 0, "")
	bypass := fs.Bool("bypass", false, "")
	private := fs.Bool("private", false, "")
	lang := fs.String("lang", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *lang == "zh" || *lang == "en" {
		uiLanguage = *lang
	}
	// Elevated code loads system DLLs only, never one planted beside the exe.
	_ = windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if !strings.HasPrefix(*pipe, `\\.\pipe\omp-tabs-admin-`) || *parent <= 0 {
		return errors.New("admin-broker is started by admin-mcp")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("admin-broker must run elevated")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	watch, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(*parent))
	if err != nil {
		return fmt.Errorf("admin-mcp is gone: %w", err)
	}
	b := &broker{bypass: *bypass, private: *private, prompt: askUser, sessions: map[string]*session{}}
	go func() {
		_, _ = windows.WaitForSingleObject(watch, windows.INFINITE)
		b.closeAll()
		os.Exit(0)
	}()
	// Only this user, at medium integrity or above, may connect.
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;%s)S:(ML;;NW;;;ME)", user.User.Sid.String()))
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	name, _ := windows.UTF16PtrFromString(*pipe)
	first := uint32(windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	for {
		h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|first,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			windows.PIPE_UNLIMITED_INSTANCES, 64<<10, 64<<10, 0, sa)
		if err != nil {
			return fmt.Errorf("create pipe: %w", err)
		}
		first = 0
		if err = windows.ConnectNamedPipe(h, nil); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			_ = windows.CloseHandle(h)
			continue
		}
		var pid uint32
		if windows.GetNamedPipeClientProcessId(h, &pid) != nil || pid != uint32(*parent) {
			_ = windows.DisconnectNamedPipe(h)
			_ = windows.CloseHandle(h)
			continue
		}
		go b.serve(h)
	}
}

func (b *broker) serve(h windows.Handle) {
	f := os.NewFile(uintptr(h), "admin pipe")
	defer f.Close()
	var r adminRequest
	if err := json.NewDecoder(f).Decode(&r); err != nil {
		return
	}
	out := b.dispatch(r)
	data, _ := json.Marshal(out)
	if _, err := f.Write(append(data, '\n')); err == nil {
		_ = windows.FlushFileBuffers(h)
	}
	if r.Op == "quit" {
		// /admin revoke: the terminals and the grant end with this process.
		_ = b.record(adminRequest{ID: r.ID, Op: "revoke"}, "revoked")
		b.closeAll()
		os.Exit(0)
	}
}

// auditDir returns %ProgramData%\omp-tabs, creating it with its
// permissions in place: owned by Administrators, readable by the user who
// runs the broker, writable only elevated. A standard user may create a
// folder under ProgramData first, perhaps as a junction that would carry
// elevated writes elsewhere, so an existing one is kept only when it is a
// real folder owned by Administrators or SYSTEM. It runs before every write:
// once checked, the folder can't be replaced without elevation, but an
// elevated command may delete it while the broker runs.
func auditDir() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FR;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "omp-tabs")
	name, _ := windows.UTF16PtrFromString(dir)
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	for range 2 {
		err = windows.CreateDirectory(name, sa)
		if err == nil || !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return dir, err
		}
		if adoptDir(name, sd) {
			return dir, nil
		}
		// Renaming a junction renames the link itself, never its target.
		nonce := make([]byte, 6)
		_, _ = rand.Read(nonce)
		if err = os.Rename(dir, dir+".untrusted-"+hex.EncodeToString(nonce)); err != nil {
			return "", err
		}
	}
	return "", errors.New("could not create a protected audit folder")
}

// adoptDir resets the permissions of an existing audit folder if it can be trusted.
func adoptDir(name *uint16, sd *windows.SECURITY_DESCRIPTOR) bool {
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	current, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := current.Owner()
	if err != nil || !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !owner.IsWellKnown(windows.WinLocalSystemSid) {
		return false
	}
	dacl, _, err := sd.DACL()
	return err == nil && windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil) == nil
}

// ---- One-shot commands.

// systemRoot is the Windows folder, as the system reports it rather than as
// an environment variable says.
func systemRoot() string {
	if root, err := windows.GetSystemWindowsDirectory(); err == nil && root != "" {
		return root
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		return root
	}
	return `C:\Windows`
}

// shellPath finds a shell. The elevated helper takes pwsh only from where
// changing it needs Administrator rights: PATH also lists folders of the
// user's own, where an agent could put a pwsh.exe of its choosing. Terminals
// at the user's own privilege find it on PATH, like the agent's shell does.
func shellPath(shell string, elevated bool) (string, string, error) {
	root := systemRoot()
	switch shell {
	case "cmd":
		return filepath.Join(root, "System32", "cmd.exe"), "cmd", nil
	case "powershell":
		return filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "powershell", nil
	}
	if elevated {
		if p, ok := protectedPwsh(); ok {
			return p, "pwsh", nil
		}
	} else if p, err := exec.LookPath("pwsh.exe"); err == nil {
		return p, "pwsh", nil
	}
	return filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "powershell", nil
}

// protectedPwsh finds PowerShell 7 installed under Program Files, or from the
// Microsoft Store. The Store's pwsh.exe on PATH is an App Execution Alias in a
// folder the user can write; only the program it points to, inside the
// Administrator-owned Program Files\WindowsApps, is used, and it runs directly.
func protectedPwsh() (string, bool) {
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", false
	}
	if p, ok := installedPwsh(programFiles); ok {
		return p, true
	}
	if p, err := storePwsh(programFiles); err == nil {
		return p, true
	}
	return "", false
}

// installedPwsh picks Program Files\PowerShell\<version>\pwsh.exe, the
// highest major version first and a release before a preview.
func installedPwsh(programFiles string) (string, bool) {
	entries, err := os.ReadDir(filepath.Join(programFiles, "PowerShell"))
	if err != nil {
		return "", false
	}
	best, bestMajor, bestRelease := "", -1, false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(programFiles, "PowerShell", e.Name(), "pwsh.exe")
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			continue
		}
		digits := len(e.Name()) - len(strings.TrimLeft(e.Name(), "0123456789"))
		major, err := strconv.Atoi(e.Name()[:digits])
		if err != nil {
			major = 0
		}
		release := digits == len(e.Name())
		if major > bestMajor || major == bestMajor && release && !bestRelease {
			best, bestMajor, bestRelease = p, major, release
		}
	}
	return best, best != ""
}

// storePwsh resolves the Microsoft Store's pwsh alias to its program.
func storePwsh(programFiles string) (string, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	err = errors.New("no Microsoft Store pwsh")
	for _, alias := range []string{
		filepath.Join(local, "Microsoft", "WindowsApps", "pwsh.exe"),
		filepath.Join(local, "Microsoft", "WindowsApps", "Microsoft.PowerShell_8wekyb3d8bbwe", "pwsh.exe"),
	} {
		var target string
		if target, err = appExecLinkTarget(alias); err != nil {
			continue
		}
		if !storeProgram(target, programFiles) {
			err = fmt.Errorf("alias %s points outside the Microsoft PowerShell package: %s", alias, target)
			continue
		}
		if st, e := os.Stat(target); e != nil || !st.Mode().IsRegular() {
			err = fmt.Errorf("alias %s points to a missing program: %s", alias, target)
			continue
		}
		return target, nil
	}
	return "", err
}

// storeProgram accepts only pwsh.exe at the top of a Microsoft PowerShell
// package in Program Files\WindowsApps. Microsoft's publisher ID ends the
// folder name, which Windows sets from the package signature.
func storeProgram(target, programFiles string) bool {
	if !filepath.IsAbs(target) || strings.HasPrefix(target, `\\`) {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(programFiles, "WindowsApps"), filepath.Clean(target))
	if err != nil {
		return false
	}
	parts := strings.Split(rel, `\`)
	if len(parts) != 2 || !strings.EqualFold(parts[1], "pwsh.exe") {
		return false
	}
	pkg := strings.ToLower(parts[0])
	return strings.HasPrefix(pkg, "microsoft.powershell") && strings.HasSuffix(pkg, "__8wekyb3d8bbwe")
}

const ioReparseTagAppExecLink = 0x8000001B

// appExecLinkTarget reads the program an App Execution Alias starts.
func appExecLinkTarget(alias string) (string, error) {
	name, err := windows.UTF16PtrFromString(alias)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return "", err
	}
	return parseAppExecLink(buf[:n])
}

// parseAppExecLink reads a REPARSE_DATA_BUFFER of an App Execution Alias:
// tag, size, reserved, a version, then NUL-terminated UTF-16 strings for the
// package, the application ID and the program.
func parseAppExecLink(data []byte) (string, error) {
	if len(data) < 12 || binary.LittleEndian.Uint32(data) != ioReparseTagAppExecLink {
		return "", errors.New("not an App Execution Alias")
	}
	size := int(binary.LittleEndian.Uint16(data[4:]))
	if size < 4 || 8+size > len(data) {
		return "", errors.New("truncated App Execution Alias")
	}
	body := data[12 : 8+size]
	var fields []string
	for len(body) >= 2 && len(fields) < 3 {
		var u []uint16
		for len(body) >= 2 {
			c := binary.LittleEndian.Uint16(body)
			body = body[2:]
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		fields = append(fields, string(utf16.Decode(u)))
	}
	if len(fields) < 3 || fields[2] == "" {
		return "", errors.New("App Execution Alias without a program")
	}
	return fields[2], nil
}

// psScript wraps a command so every stream reaches stdout as UTF-8 text and
// the exit code reflects failure. Without the redirect, Windows PowerShell
// prints errors and progress as CLIXML once its streams are redirected.
func psScript(command string) string {
	return "$ProgressPreference = 'SilentlyContinue'\n" +
		"try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false; $OutputEncoding = [Console]::OutputEncoding } catch {}\n" +
		"$global:LASTEXITCODE = 0\n" +
		"$omptabsErrors = $Error.Count\n" +
		"try { & {\n" + command + "\n} *>&1 | Out-String -Stream -Width 4096 }\n" +
		"catch { $_ | Out-String -Stream -Width 4096; exit 1 }\n" +
		"if ($global:LASTEXITCODE) { exit $global:LASTEXITCODE }\n" +
		"if ($Error.Count -gt $omptabsErrors) { exit 1 }\n"
}

func encodePS(script string) string {
	u := windows.StringToUTF16(script)
	u = u[:len(u)-1]
	b := unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
	return base64.StdEncoding.EncodeToString(b)
}

// auditMode is ignored on Windows, where the folder's permissions apply.
const auditMode = 0600

// launch is a resolved program with its command line. used names the shell.
type launch struct{ exe, line, used string }

type jobHandle = windows.Handle

func commandLaunch(shell, command string, elevated bool) (l launch, err error) {
	l.exe, l.line, l.used, err = commandLine(shell, command, elevated)
	return l, err
}

// terminalLaunch is a shell to type into, or the program command names.
func terminalLaunch(shell, command string, elevated bool) (l launch, err error) {
	if l.exe, l.used, err = shellPath(shell, elevated); err != nil {
		return l, err
	}
	switch {
	case strings.TrimSpace(command) != "":
		l.exe, _, _ = shellPath("cmd", elevated)
		l.line = windows.EscapeArg(l.exe) + ` /d /s /c "` + command + `"`
	case l.used == "cmd":
		l.line = windows.EscapeArg(l.exe) + " /d"
	default:
		// Without PSReadLine the prompt has no predictions or redraws.
		l.line = windows.ComposeCommandLine([]string{l.exe, "-NoLogo", "-NoProfile", "-NoExit", "-ExecutionPolicy", "Bypass", "-Command", "Remove-Module PSReadLine -ErrorAction SilentlyContinue"})
	}
	return l, nil
}

func startPiped(ctx context.Context, l launch, dir string, env []string, output *os.File) (*managedProcess, error) {
	return startManaged(ctx, l.exe, l.line, dir, env, output, 0)
}

func startOnPty(ctx context.Context, l launch, dir string, env []string, p pty.Pty) (*managedProcess, error) {
	return startManaged(ctx, l.exe, l.line, dir, env, nil, p.Fd())
}

func endTerminal(job windows.Handle, p pty.Pty) error {
	return errors.Join(stopJob(job), p.Close())
}

// stopOnSignal has nothing to do on Windows: closing a job ends its processes.
func stopOnSignal(func()) {}

func commandLine(shell, command string, elevated bool) (exe, line, used string, err error) {
	exe, used, err = shellPath(shell, elevated)
	if err != nil {
		return
	}
	if used == "cmd" {
		// /s strips the outer quotes and keeps the command as written. chcp
		// goes by its full path: cmd looks in the working folder first.
		chcp := windows.EscapeArg(filepath.Join(systemRoot(), "System32", "chcp.com"))
		line = windows.EscapeArg(exe) + ` /d /s /c "` + chcp + ` 65001 >nul & ` + command + `"`
		return
	}
	line = windows.ComposeCommandLine([]string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodePS(psScript(command))})
	return
}

// cleanOutput decodes UTF-8, or the OEM code page some console tools still
// write, and drops terminal escapes.
func cleanOutput(b []byte) string {
	s := string(b)
	if !utf8.Valid(b) && len(b) > 0 {
		const cpOEM = 1
		if n, err := windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), nil, 0); err == nil && n > 0 {
			u := make([]uint16, n)
			if _, err = windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), &u[0], n); err == nil {
				s = windows.UTF16ToString(u)
			}
		}
	}
	s = strings.ReplaceAll(ansi.Strip(s), "\r\n", "\n")
	return strings.TrimRight(s, "\n")
}

// ---- The UAC-style dialog.

const (
	buttonAllow        = 100
	buttonConversation = 101
	buttonDeny         = 102
)

var (
	dialogOnce     sync.Once
	taskDialogProc uintptr
	dialogContext  uintptr
	dialogCallback uintptr
	dialogNow      struct {
		sync.Mutex
		ctx      context.Context
		deadline time.Time
	}
)

type actCtx struct {
	size     uint32
	flags    uint32
	source   *uint16
	arch     uint16
	lang     uint16
	asmDir   *uint16
	resource uintptr
	appName  *uint16
	module   windows.Handle
}

// loadTaskDialog binds comctl32 version 6 through the manifest that
// shell32.dll carries as resource 124. Version 5 has no task dialogs.
func loadTaskDialog() {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return
	}
	src, _ := windows.UTF16PtrFromString(filepath.Join(sys, "shell32.dll"))
	const resourceNameValid = 0x8
	ac := actCtx{flags: resourceNameValid, source: src, resource: 124}
	ac.size = uint32(unsafe.Sizeof(ac))
	h, _, _ := procCreateActCtxW.Call(uintptr(unsafe.Pointer(&ac)))
	if h == 0 || h == ^uintptr(0) {
		return
	}
	var cookie uintptr
	if ok, _, _ := procActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie))); ok == 0 {
		return
	}
	defer procDeactivateActCtx.Call(0, cookie)
	mod, err := windows.LoadLibraryEx("comctl32.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return
	}
	if p, err := windows.GetProcAddress(mod, "TaskDialogIndirect"); err == nil {
		taskDialogProc, dialogContext = p, h
		dialogCallback = windows.NewCallback(dialogEvent)
	}
}

func dialogEvent(hwnd, msg, wParam, lParam, data uintptr) uintptr {
	const (
		created       = 0
		timer         = 4
		clickButton   = 0x0400 + 102
		swShow        = 5
		swpNoSize     = 0x1
		swpNoMove     = 0x2
		swpShowWindow = 0x40
		beepWarning   = 0x30
	)
	switch msg {
	case created:
		procShowWindow.Call(hwnd, swShow)
		procSetWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow) // HWND_TOPMOST
		procSetForeground.Call(hwnd)
		procMessageBeep.Call(beepWarning)
	case timer:
		dialogNow.Lock()
		stop := dialogNow.ctx != nil && dialogNow.ctx.Err() != nil || time.Now().After(dialogNow.deadline)
		dialogNow.Unlock()
		if stop {
			procSendMessageW.Call(hwnd, clickButton, buttonDeny, 0)
		}
	}
	return 0
}

// askUser shows one approval dialog. Deny has the focus, so an Enter typed
// into another window that loses focus to the dialog never approves.
func askUser(ctx context.Context, instruction, detail, footer string, conversation bool) int {
	dialogOnce.Do(func() {
		done := make(chan struct{})
		go func() { runtime.LockOSThread(); loadTaskDialog(); close(done) }()
		<-done
	})
	result := make(chan int, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if taskDialogProc == 0 {
			result <- choiceDeny
			return
		}
		var cookie uintptr
		procActivateActCtx.Call(dialogContext, uintptr(unsafe.Pointer(&cookie)))
		defer procDeactivateActCtx.Call(0, cookie)
		dialogNow.Lock()
		dialogNow.ctx, dialogNow.deadline = ctx, time.Now().Add(approvalWait)
		dialogNow.Unlock()
		result <- taskDialogAsk(instruction, detail, footer, conversation)
	}()
	return <-result
}

func taskDialogAsk(instruction, detail, footer string, conversation bool) int {
	const (
		allowCancel     = 0x8
		commandLinks    = 0x10
		callbackTimer   = 0x800
		sizeToContent   = 0x1000000
		shieldWarnTitle = 0xFFFA // the yellow shield banner of UAC
		ptr             = unsafe.Sizeof(uintptr(0))
	)
	// comctl32 keeps the addresses of everything passed here until the dialog
	// closes, and calls back into Go meanwhile. A callback may grow and move
	// this goroutine's stack, so each buffer is pinned on the heap; on the
	// stack the pressed button would be written into the abandoned copy.
	var pin runtime.Pinner
	defer pin.Unpin()
	str := func(s string) uintptr {
		u, _ := windows.UTF16FromString(s)
		pin.Pin(&u[0])
		return uintptr(unsafe.Pointer(&u[0]))
	}
	// Control characters and bidi overrides would let a request rewrite what
	// the dialog appears to say.
	instruction = strings.Join(strings.Fields(visible(instruction)), " ")
	detail = visible(detail)
	footer = visible(footer)
	content, expanded := detail, ""
	if utf8.RuneCountInString(detail) > 1200 {
		content = shorten(detail, 1200)
		expanded = detail
	}
	type button struct {
		id   int
		text string
	}
	labels := []button{{buttonAllow, local("允许\n只放行这一次", "Allow\nRun this one request")}}
	if conversation {
		labels = append(labels, button{buttonConversation, local(
			"本次对话全部允许\n这个对话之后的请求不再询问。/new、/resume、/fork、/clear 或关闭标签页后重新询问",
			"Allow for this conversation\nStop asking for the rest of it. /new, /resume, /fork, /clear or closing the tab asks again")})
	}
	labels = append(labels, button{buttonDeny, local("拒绝\n不运行，并告诉 agent 你拒绝了", "Deny\nDo not run it, and tell the agent")})
	// TASKDIALOG_BUTTON and TASKDIALOGCONFIG are packed to one byte.
	buttons := make([]byte, len(labels)*int(4+ptr))
	for i, l := range labels {
		off := i * int(4+ptr)
		*(*int32)(unsafe.Pointer(&buttons[off])) = int32(l.id)
		*(*uintptr)(unsafe.Pointer(&buttons[off+4])) = str(l.text)
	}
	cfg := make([]byte, 0, 200)
	u32 := func(v uint32) { cfg = append(cfg, byte(v), byte(v>>8), byte(v>>16), byte(v>>24)) }
	up := func(v uintptr) {
		for i := range int(ptr) {
			cfg = append(cfg, byte(v>>(8*i)))
		}
	}
	u32(0) // cbSize, set below
	up(0)  // hwndParent
	up(0)  // hInstance
	flags := uint32(allowCancel | commandLinks | callbackTimer | sizeToContent)
	u32(flags) // dwFlags
	u32(0)     // dwCommonButtons
	up(str(local("OMP Tabs · 管理员权限", "OMP Tabs · Administrator")))
	up(shieldWarnTitle)      // pszMainIcon
	up(str(instruction))     // pszMainInstruction
	up(str(content))         // pszContent
	u32(uint32(len(labels))) // cButtons
	up(uintptr(unsafe.Pointer(&buttons[0])))
	u32(buttonDeny) // nDefaultButton
	u32(0)          // cRadioButtons
	up(0)           // pRadioButtons
	u32(0)          // nDefaultRadioButton
	up(0)           // pszVerificationText
	if expanded != "" {
		up(str(expanded))
		up(str(local("隐藏完整内容", "Hide full text")))
		up(str(local("显示完整内容", "Show full text")))
	} else {
		up(0)
		up(0)
		up(0)
	}
	up(0)              // pszFooterIcon
	up(str(footer))    // pszFooter
	up(dialogCallback) // pfCallback
	up(0)              // lpCallbackData
	u32(0)             // cxWidth
	*(*uint32)(unsafe.Pointer(&cfg[0])) = uint32(len(cfg))
	pressed := new(int32)
	pin.Pin(&cfg[0])
	pin.Pin(&buttons[0])
	pin.Pin(pressed)
	hr, _, _ := syscall.SyscallN(taskDialogProc, uintptr(unsafe.Pointer(&cfg[0])), uintptr(unsafe.Pointer(pressed)), 0, 0)
	if int32(hr) < 0 {
		return choiceDeny
	}
	switch *pressed {
	case buttonAllow:
		return choiceAllow
	case buttonConversation:
		if conversation {
			return choiceConversation
		}
	}
	return choiceDeny
}
