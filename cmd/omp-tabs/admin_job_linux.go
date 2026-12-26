package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

// A job holds one command or terminal with everything it starts. Its first
// process is born in a cgroup of its own where the system allows that: always
// for root outside containers, and for a user whose session systemd delegates.
// The kernel then ends all of it at once, whatever forked or detached.
//
// Elsewhere a job is found again by what its processes keep: the session of
// the first process, their parents, and a mark in the environment they
// inherit. Only a process that sheds all three escapes.
type job struct {
	cgroup string // "" without one
	mark   string
	pid    int
	born   string // start time of pid, which tells it from a later process with its number
}

type jobHandle = *job

type managedProcess struct {
	job  *job
	done chan struct{}
	code uint32
	err  error
}

// live lists the jobs to end before this process does.
var live = struct {
	sync.Mutex
	jobs   map[*job]bool
	closed bool
}{jobs: map[*job]bool{}}

// endJobs ends every job still running and lets no other start.
func endJobs() {
	live.Lock()
	live.closed = true
	var jobs []*job
	for j := range live.jobs {
		jobs = append(jobs, j)
	}
	live.Unlock()
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() { _ = stopJob(j) })
	}
	wg.Wait()
}

const markName = "OMP_TABS_JOB="

// startJob starts a process through start, first in a cgroup of its own and
// then, if that isn't allowed, without one.
func startJob(ctx context.Context, env []string, start func(attr *syscall.SysProcAttr, env []string) (*os.Process, error)) (*job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	j := &job{mark: markName + hex.EncodeToString(nonce)}
	env = append(slices.Clone(env), j.mark)
	live.Lock()
	defer live.Unlock()
	if live.closed {
		return nil, errors.New("shutting down")
	}
	var proc *os.Process
	err := errors.New("no cgroup")
	if dir, f := newCgroup(hex.EncodeToString(nonce)); f != nil {
		proc, err = start(&syscall.SysProcAttr{Setsid: true, UseCgroupFD: true, CgroupFD: int(f.Fd())}, env)
		_ = f.Close()
		if err == nil {
			j.cgroup = dir
		} else {
			_ = os.Remove(dir)
		}
	}
	if err != nil {
		if proc, err = start(&syscall.SysProcAttr{Setsid: true}, env); err != nil {
			return nil, err
		}
	}
	j.pid = proc.Pid
	if st, err := readStat(j.pid); err == nil {
		j.born = st.born
	}
	live.jobs[j] = true
	return j, nil
}

func startPiped(ctx context.Context, l launch, dir string, env []string, output *os.File) (*managedProcess, error) {
	var cmd *exec.Cmd
	j, err := startJob(ctx, append(slices.Clone(env), l.env...), func(attr *syscall.SysProcAttr, env []string) (*os.Process, error) {
		// Standard input is /dev/null.
		cmd = &exec.Cmd{Path: l.args[0], Args: l.args, Dir: dir, Env: env, Stdout: output, Stderr: output, SysProcAttr: attr}
		err := cmd.Start()
		return cmd.Process, err
	})
	if err != nil {
		return nil, err
	}
	return j.watch(cmd.Wait, func() *os.ProcessState { return cmd.ProcessState }), nil
}

func startOnPty(ctx context.Context, l launch, dir string, env []string, p pty.Pty) (*managedProcess, error) {
	var cmd *pty.Cmd
	j, err := startJob(ctx, append(slices.Clone(env), l.env...), func(attr *syscall.SysProcAttr, env []string) (*os.Process, error) {
		cmd = p.Command(l.args[0], l.args[1:]...)
		cmd.Dir, cmd.Env, cmd.SysProcAttr = dir, env, attr
		err := cmd.Start()
		return cmd.Process, err
	})
	if err != nil {
		return nil, err
	}
	afterStart(p)
	return j.watch(cmd.Wait, func() *os.ProcessState { return cmd.ProcessState }), nil
}

func (j *job) watch(wait func() error, state func() *os.ProcessState) *managedProcess {
	p := &managedProcess{job: j, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		err := wait()
		st := state()
		if st == nil {
			p.err = err
			return
		}
		// As a shell reports it.
		if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			p.code = 128 + uint32(ws.Signal())
			return
		}
		p.code = uint32(st.ExitCode())
	}()
	return p
}

// endTerminal hangs up first, which also reaches a program running as another
// user, such as sudo, that this process may not kill.
func endTerminal(j *job, p pty.Pty) error {
	return errors.Join(closePty(p), stopJob(j))
}

func closePty(p pty.Pty) error {
	// The launcher's side of the terminal was closed after the start.
	if err := p.(pty.UnixPty).Master().Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return err
	}
	_ = p.(pty.UnixPty).Slave().Close()
	return nil
}

// stopJob ends a job and reports an error unless all of it is gone.
func stopJob(j *job) error {
	if j == nil {
		return errors.New("missing process job")
	}
	defer func() {
		live.Lock()
		delete(live.jobs, j)
		live.Unlock()
	}()
	for deadline := time.Now().Add(stopWait); ; time.Sleep(15 * time.Millisecond) {
		left, err := j.kill()
		if err != nil {
			return fmt.Errorf("end processes: %w", err)
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d processes still active", left)
		}
	}
	if j.cgroup != "" {
		removeCgroup(j.cgroup)
	}
	return nil
}

// kill signals every process of the job and returns how many were left.
func (j *job) kill() (int, error) {
	if j.cgroup == "" {
		pids, err := j.find()
		for _, pid := range pids {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
		return len(pids), err
	}
	err := os.WriteFile(filepath.Join(j.cgroup, "cgroup.kill"), []byte("1"), 0)
	var pids []int
	walk := filepath.WalkDir(j.cgroup, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.ENODEV) {
			return err
		}
		for _, field := range strings.Fields(string(data)) {
			if pid, err := strconv.Atoi(field); err == nil && pid > 0 {
				pids = append(pids, pid)
			}
		}
		return nil
	})
	if err != nil { // before Linux 5.14
		for _, pid := range pids {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}
	return len(pids), walk
}

type procStat struct {
	pid, parent, session int
	born                 string
	gone                 bool
}

// readStat reads /proc/<pid>/stat. The program's name, in parentheses, may
// itself hold spaces and parentheses.
func readStat(pid int) (procStat, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procStat{}, err
	}
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) < 20 {
		return procStat{}, errors.New("short stat")
	}
	st := procStat{pid: pid, born: fields[19], gone: fields[0] == "Z" || fields[0] == "X"}
	st.parent, _ = strconv.Atoi(fields[1])
	st.session, _ = strconv.Atoi(fields[3])
	return st, nil
}

// find lists the job's processes without a cgroup.
func (j *job) find() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var all []procStat
	reused := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st, err := readStat(pid)
		if err != nil {
			continue
		}
		if pid == j.pid && st.born != j.born {
			reused = true // a number is reused only once its whole session is gone
		}
		all = append(all, st)
	}
	member := map[int]bool{}
	for _, st := range all {
		if !reused && (st.pid == j.pid || st.session == j.pid) {
			member[st.pid] = true
			continue
		}
		env, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", st.pid))
		if slices.Contains(strings.Split(string(env), "\x00"), j.mark) {
			member[st.pid] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for _, st := range all {
			if member[st.parent] && !member[st.pid] {
				member[st.pid], grew = true, true
			}
		}
	}
	var pids []int
	for _, st := range all {
		if member[st.pid] && !st.gone && st.pid != os.Getpid() {
			pids = append(pids, st.pid)
		}
	}
	return pids, nil
}

// newCgroup makes a cgroup below this process's own and opens it. It returns
// no file where there is no cgroup v2 or this user may not add to it.
func newCgroup(name string) (string, *os.File) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", nil
	}
	own := ""
	for _, line := range strings.Split(string(data), "\n") {
		if p, ok := strings.CutPrefix(line, "0::"); ok {
			own = p
		}
	}
	if own == "" || strings.Contains(own, "..") {
		return "", nil
	}
	for _, mount := range []string{"/sys/fs/cgroup", "/sys/fs/cgroup/unified"} {
		var st unix.Statfs_t
		if unix.Statfs(mount, &st) != nil || st.Type != unix.CGROUP2_SUPER_MAGIC {
			continue
		}
		dir := filepath.Join(mount, own, "omp-tabs-"+name)
		if os.Mkdir(dir, 0o755) != nil {
			return "", nil
		}
		f, err := os.Open(dir)
		if err != nil {
			_ = os.Remove(dir)
			return "", nil
		}
		return dir, f
	}
	return "", nil
}

// removeCgroup removes an empty cgroup with those made inside it. The kernel
// may still be letting go of the last process.
func removeCgroup(dir string) {
	for range 20 {
		var dirs []string
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, path)
			}
			return nil
		})
		slices.Reverse(dirs)
		for _, d := range dirs {
			_ = unix.Rmdir(d)
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
