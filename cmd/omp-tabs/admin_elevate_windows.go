//go:build windows

package main

// "omp-tabs elevate -- program args" runs a stdio program, typically an MCP
// server such as a desktop automation driver, as Administrator. Programs at
// medium integrity can't send input to elevated windows; an elevated one can.
//
// The unelevated side starts "omp-tabs elevate-host" through UAC and relays
// its own stdin, stdout and stderr over three one-way named pipes. The host
// accepts only the process that started it, asks the user in ask mode,
// records the decision, then hands the pipe handles to the program as its
// standard streams, inside a job that ends with the host.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	elevatePipePrefix = `\\.\pipe\omp-tabs-elevate-`
	maxElevateHeader  = 4 << 20
)

// elevateHeader is the first thing on the input pipe. A UAC launch starts
// with the user's default environment and folder, so both travel here.
type elevateHeader struct {
	ID   string   `json:"id"`
	Exe  string   `json:"exe"`
	Args []string `json:"args"`
	Cwd  string   `json:"cwd"`
	Env  []string `json:"env"`
}

// ---- Unelevated side.

func adminElevate(mode string, command []string) error {
	// Hold this program's file from the start, so that what gets elevated is
	// the program that is running now.
	self, selfHandle, err := lockSelf()
	if err != nil {
		return fmt.Errorf("%v, so nothing was elevated", err)
	}
	// The lock covers finding and launching the program. Release it on every
	// return path; os.Exit below skips defers, so close manually.
	closeSelf := func() {
		if selfHandle != 0 {
			_ = windows.CloseHandle(selfHandle)
			selfHandle = 0
		}
	}
	defer closeSelf()
	exe, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	base := fmt.Sprintf("%s%d-%s", elevatePipePrefix, os.Getpid(), hex.EncodeToString(nonce))
	hostArgs := []string{"elevate-host", "--pipe=" + base, "--parent=" + strconv.Itoa(os.Getpid()), "--lang=" + uiLanguage}
	if mode == "ask" {
		hostArgs = append(hostArgs, "--ask")
	}
	proc, err := elevate(self, windows.ComposeCommandLine(hostArgs))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	pid, err := windows.GetProcessId(proc)
	if err != nil {
		return err
	}
	in, err := dialElevated(base+"-in", windows.GENERIC_WRITE, proc, pid)
	if err != nil {
		return err
	}
	out, err := dialElevated(base+"-out", windows.GENERIC_READ, proc, pid)
	if err != nil {
		return err
	}
	errs, err := dialElevated(base+"-err", windows.GENERIC_READ, proc, pid)
	if err != nil {
		return err
	}
	header, err := json.Marshal(elevateHeader{
		ID:   fmt.Sprintf("%d-elevate", os.Getpid()),
		Exe:  exe,
		Args: command[1:],
		Cwd:  cwd,
		Env:  os.Environ(),
	})
	if err != nil {
		return err
	}
	size := binary.LittleEndian.AppendUint32(nil, uint32(len(header)))
	if _, err = in.Write(append(size, header...)); err != nil {
		return fmt.Errorf("the elevated helper stopped: %w", err)
	}
	go func() {
		_, _ = io.Copy(in, os.Stdin)
		_ = in.Close() // the program sees end of input
	}()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = io.Copy(os.Stdout, out) }()
	go func() { defer wg.Done(); _, _ = io.Copy(os.Stderr, errs) }()
	if _, err = windows.WaitForSingleObject(proc, windows.INFINITE); err != nil {
		return err
	}
	wg.Wait() // the host's pipe ends closed with it
	var code uint32
	if err = windows.GetExitCodeProcess(proc, &code); err != nil {
		return err
	}
	closeSelf()
	os.Exit(int(code))
	return nil
}

// dialElevated opens one of the host's pipes once it exists, and refuses a
// pipe served by any process other than that host.
func dialElevated(pipe string, access uint32, proc windows.Handle, pid uint32) (*os.File, error) {
	name, _ := windows.UTF16PtrFromString(pipe)
	for deadline := time.Now().Add(20 * time.Second); ; {
		h, err := windows.CreateFile(name, access, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			var server uint32
			if windows.GetNamedPipeServerProcessId(h, &server) != nil || server != pid {
				_ = windows.CloseHandle(h)
				return nil, errors.New("the elevate pipe belongs to another process")
			}
			return os.NewFile(uintptr(h), pipe), nil
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, err
		}
		if ev, _ := windows.WaitForSingleObject(proc, 50); ev == windows.WAIT_OBJECT_0 {
			var code uint32
			_ = windows.GetExitCodeProcess(proc, &code)
			return nil, fmt.Errorf("the elevated helper exited with code %d before it was ready", code)
		}
		if time.Now().After(deadline) {
			_ = windows.TerminateProcess(proc, 1)
			return nil, errors.New("the elevated helper did not start within 20 seconds")
		}
	}
}

// ---- Elevated side.

func adminElevateHost(args []string) error {
	fs := flag.NewFlagSet("elevate-host", flag.ContinueOnError)
	pipe := fs.String("pipe", "", "")
	parent := fs.Int("parent", 0, "")
	ask := fs.Bool("ask", false, "")
	lang := fs.String("lang", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *lang == "zh" || *lang == "en" {
		uiLanguage = *lang
	}
	// Elevated code loads system DLLs only, never one planted beside the exe.
	_ = windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if !strings.HasPrefix(*pipe, elevatePipePrefix) || *parent <= 0 {
		return errors.New("elevate-host is started by omp-tabs elevate")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("elevate-host must run elevated")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	watch, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(*parent))
	if err != nil {
		return fmt.Errorf("omp-tabs elevate is gone: %w", err)
	}
	var mu sync.Mutex
	var running *managedProcess
	go func() {
		// Without its client the program must not keep running elevated.
		_, _ = windows.WaitForSingleObject(watch, windows.INFINITE)
		mu.Lock()
		if running != nil {
			_ = stopJob(running.job)
		}
		os.Exit(1)
	}()
	// Only this user, at medium integrity or above, may connect.
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;%s)S:(ML;;NW;;;ME)", user.User.Sid.String()))
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	var ends [3]windows.Handle
	for i, p := range []struct {
		suffix string
		access uint32
	}{{"-in", windows.PIPE_ACCESS_INBOUND}, {"-out", windows.PIPE_ACCESS_OUTBOUND}, {"-err", windows.PIPE_ACCESS_OUTBOUND}} {
		name, _ := windows.UTF16PtrFromString(*pipe + p.suffix)
		if ends[i], err = windows.CreateNamedPipe(name, p.access|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			1, 64<<10, 64<<10, 0, sa); err != nil {
			return fmt.Errorf("create pipe: %w", err)
		}
	}
	for _, h := range ends {
		if err = windows.ConnectNamedPipe(h, nil); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			return fmt.Errorf("connect pipe: %w", err)
		}
		var pid uint32
		if windows.GetNamedPipeClientProcessId(h, &pid) != nil || pid != uint32(*parent) {
			return errors.New("a process other than omp-tabs elevate connected")
		}
	}
	in, out, errs := os.NewFile(uintptr(ends[0]), "in"), os.NewFile(uintptr(ends[1]), "out"), os.NewFile(uintptr(ends[2]), "err")
	h, err := readElevateHeader(in)
	if err != nil {
		return err
	}
	refuse := func(format string, args ...any) error {
		fmt.Fprintf(errs, "OMP Tabs: "+format+"\n", args...)
		_ = errs.Close()
		os.Exit(1)
		return nil
	}
	line := windows.ComposeCommandLine(append([]string{h.Exe}, h.Args...))
	decision, err := "bypass", error(nil)
	if *ask {
		decision, err = askElevate(h, line)
	}
	if e := (&broker{}).record(adminRequest{ID: h.ID, Op: "elevate"}, decision); e != nil {
		return refuse("audit log unavailable, nothing ran as Administrator: %v", e)
	}
	if err != nil {
		return refuse("%v", err)
	}
	mu.Lock()
	running, err = startInJob(context.Background(), h.Exe, line, h.Cwd, h.Env, &[3]*os.File{in, out, errs}, 0)
	mu.Unlock()
	if err != nil {
		return refuse("%v", err)
	}
	// The program holds its own copies; ours would keep its output open.
	_, _, _ = in.Close(), out.Close(), errs.Close()
	<-running.done
	code := running.code
	_ = stopJob(running.job)
	os.Exit(int(code))
	return nil
}

func readElevateHeader(in io.Reader) (elevateHeader, error) {
	var h elevateHeader
	var size [4]byte
	if _, err := io.ReadFull(in, size[:]); err != nil {
		return h, err
	}
	n := binary.LittleEndian.Uint32(size[:])
	if n == 0 || n > maxElevateHeader {
		return h, errors.New("invalid elevate header")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(in, data); err != nil {
		return h, err
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return h, err
	}
	if !filepath.IsAbs(h.Exe) || h.Cwd == "" {
		return h, errors.New("invalid elevate header")
	}
	return h, nil
}

// askElevate shows the one dialog of an elevated program. After it, nothing
// the program does is asked about again, so the dialog says so.
func askElevate(h elevateHeader, line string) (string, error) {
	if utf8.RuneCountInString(line) > 30000 || utf8.RuneCountInString(h.Cwd) > 4096 || strings.ContainsRune(line+h.Cwd, 0) {
		return "unreviewable", errors.New("the command cannot be displayed in full, refused")
	}
	detail := line + "\n\n" + local(
		"它会一直以管理员身份运行，直到 MCP 客户端关闭它，期间做的事都不会再询问。能操作界面的程序还能点击其他管理员窗口，包括 OMP Tabs 的审批框。",
		"It keeps running as Administrator until its MCP client closes it, and nothing it does is asked about again. A program that drives the screen can also click other Administrator windows, including OMP Tabs approval dialogs.")
	footer := fmt.Sprintf(local("目录：%s\n来源：omp-tabs elevate", "Folder: %s\nFrom: omp-tabs elevate"), h.Cwd)
	ctx, stop := context.WithTimeout(context.Background(), approvalWait)
	defer stop()
	if askUser(ctx, local("允许以管理员身份运行这个程序吗？", "Allow this program to run as Administrator?"), detail, footer, false) == choiceAllow {
		return "allowed", nil
	}
	if ctx.Err() != nil {
		return "cancelled", errors.New("nobody answered the Administrator dialog")
	}
	return "denied", errors.New("the user denied running this program as Administrator")
}
