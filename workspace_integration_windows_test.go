package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

type testWindow struct {
	t    *testing.T
	p    pty.Pty
	vt   *cvt.SafeEmulator
	job  windows.Handle
	done chan error
}

func (w *testWindow) view() string { return ansi.Strip(w.vt.Render()) }
func (w *testWindow) send(s string) {
	w.t.Helper()
	if _, e := w.p.Write([]byte(s)); e != nil {
		w.t.Fatal(e)
	}
}
func (w *testWindow) wait(label string, check func(string) bool) {
	w.t.Helper()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
		if check(w.view()) {
			return
		}
		select {
		case e := <-w.done:
			time.Sleep(200 * time.Millisecond)
			w.t.Fatalf("unexpected exit %s %v\n%s", label, e, w.compact())
		case <-time.After(60 * time.Millisecond):
		}
	}
	w.t.Fatalf("waiting for %s\n%s", label, w.compact())
}
func (w *testWindow) has(s string) {
	w.t.Helper()
	w.wait(s, func(v string) bool { return strings.Contains(v, s) })
}
func (w *testWindow) compact() string {
	var lines []string
	for _, line := range strings.Split(w.view(), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " "))
		}
	}
	return strings.Join(lines, "\n")
}
func (w *testWindow) click(x, y int) { w.send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y)) }
func (w *testWindow) stop() {
	if w.job == 0 {
		return
	}
	// Model a window being torn down with no last chance to save the tab set.
	windows.CloseHandle(w.job)
	w.job = 0
	w.p.Close()
	w.vt.Close()
	time.Sleep(650 * time.Millisecond)
}

func TestReopenProject(t *testing.T) {
	bin := os.Getenv("OMP_TABS_TEST_EXE")
	if bin == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the ConPTY workspace pass")
	}
	home := t.TempDir()
	cwd := filepath.Join(home, "演示 project")
	agent := filepath.Join(home, ".omp", "agent")
	localDir := filepath.Join(home, "local")
	for _, d := range []string{agent, cwd, localDir, filepath.Join(home, "roaming")} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		var reply string
		for _, m := range req.Messages {
			if m["role"] != "user" {
				continue
			}
			for _, k := range []string{"alpha", "beta", "gamma"} {
				if strings.Contains(fmt.Sprint(m["content"]), k+"-request") {
					reply = k + "-completed"
				}
			}
		}
		if reply == "" {
			http.Error(w, "unknown", 400)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", reply)
	}))
	defer server.Close()
	settings := "setupVersion: 3\ncomposer:\n  predictions: false\nupdate:\n  auto: false\nmodels:\n  offline: true\n  noJudge: true\n  noSpotlight: true\nmodelRoles:\n  default: local-fixture/probe\npersonality: none\nretry:\n  enabled: false\n"
	models := fmt.Sprintf("{\"providers\":{\"local-fixture\":{\"api\":\"openai-completions\",\"baseUrl\":%q,\"apiKey\":\"dummy\",\"models\":[{\"id\":\"probe\",\"name\":\"Local Probe\",\"contextWindow\":200000,\"maxTokens\":4096,\"input\":[\"text\"]}]}}}", server.URL+"/v1")
	for file, data := range map[string]string{"config.yml": settings, "models.yml": models, "last-changelog-version": "19.8.6"} {
		if e := os.WriteFile(filepath.Join(agent, file), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("LOCALAPPDATA", localDir)
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	t.Setenv("PI_PROFILE", "")
	t.Setenv("OMP_PROFILE", "")
	dir, _ := workspaceDir(cwd)
	stateFile := filepath.Join(dir, "window-1.json")
	start := func() *testWindow {
		t.Helper()
		const width, height = 121, 29
		pt, err := pty.New()
		if err != nil {
			t.Fatal(err)
		}
		if err = pt.Resize(width, height); err != nil {
			t.Fatal(err)
		}
		cmd := pt.Command(bin)
		cmd.Dir = cwd
		for _, k := range strings.Fields("SYSTEMROOT WINDIR SYSTEMDRIVE PROGRAMFILES PROGRAMDATA COMSPEC PATH PATHEXT USERNAME TEMP TMP NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE") {
			cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
		}
		cmd.Env = append(cmd.Env, "OMP_TABS_LANG=zh", "OMP_TABS_RECORD_TEST=1", "OMP_TABS_SOUND=off", "USERPROFILE="+home, "HOME="+home, "LOCALAPPDATA="+localDir, "APPDATA="+filepath.Join(home, "roaming"), "PI_CODING_AGENT_DIR="+agent, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost", "OMP_OFFLINE=1", "TERM=xterm-256color")
		if exe := os.Getenv("OMP_TABS_TEST_OMP"); exe != "" {
			cmd.Env = append(cmd.Env, "OMP_TABS_OMP="+exe)
		}
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var lim windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		lim.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&lim)), uint32(unsafe.Sizeof(lim))); err != nil {
			t.Fatal(err)
		}
		screen := cvt.NewSafeEmulator(width, height)
		w := &testWindow{t: t, p: pt, vt: screen, job: job, done: make(chan error, 1)}
		t.Cleanup(w.stop)
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
		if err != nil {
			cmd.Process.Kill()
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		if err = windows.AssignProcessToJobObject(job, h); err != nil {
			cmd.Process.Kill()
			t.Fatal(err)
		}
		go func() { w.done <- cmd.Wait() }()
		go io.Copy(screen, pt)
		go io.Copy(pt, screen)
		w.has("Local Probe")
		time.Sleep(300 * time.Millisecond)
		return w
	}
	w := start()
	w.send("alpha-request\r")
	w.has("alpha-completed")
	w.has("▎ alpha-request")
	w.send("\x1bt")
	w.wait("second tab", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 2 && strings.Contains(v, "Local Probe") && !strings.Contains(v, "alpha-completed")
	})
	w.send("beta-request\r")
	w.has("beta-completed")
	w.send("\x11")
	w.has("alpha-completed")
	w.send("\x1bb")
	w.wait("docked sidebar", func(v string) bool {
		return strings.Contains(v, "演示 project") && strings.Contains(v, "选择") && strings.Contains(v, "Alt+B")
	})
	time.Sleep(550 * time.Millisecond)
	before := loadCheckpoint(stateFile)
	if len(before.Tabs) != 2 || before.Active != before.Tabs[0] || !before.Sidebar {
		t.Fatal("before", before, w.compact())
	}
	t.Log("before stop", requests.Load(), w.compact())
	if !strings.Contains(w.view(), "beta-request") {
		t.Fatal("untitled tabs must be distinguishable", w.compact())
	}
	initialRequests := requests.Load()
	if initialRequests != 2 {
		t.Logf("Observed %d requests BEFORE closing, including model-side auxiliaries", initialRequests)
	}
	w.stop()
	w = start()
	w.has("alpha-completed")
	w.has("▎ alpha-request")
	w.has("演示 project")
	if !strings.Contains(strings.Split(w.view(), "\n")[0], "×") {
		t.Fatal(w.compact())
	}
	w.has("全部 2")
	w.has("已打开 2")
	w.click(5, 5)
	w.has("beta-completed")
	w.has("▎ beta-request")
	time.Sleep(400 * time.Millisecond)
	if requests.Load() != initialRequests {
		t.Fatal("restore sent an unexpected model prompt", requests.Load())
	}
	t.Log("reopened", w.compact())
	w.send("\x1bw")
	w.has("alpha-completed")
	w.has("历史会话")
	w.has("已打开 1")
	w.has("全部 2")
	w.click(22, 3)
	w.wait("open tabs only", func(v string) bool {
		return strings.Contains(v, "已打开 1") && !strings.Contains(v, "历史会话") && !strings.Contains(v, "beta-request")
	})
	w.click(4, 3)
	w.has("历史会话")
	w.click(5, 6)
	w.has("beta-completed")
	w.has("已打开 2")
	w.has("全部 2")
	w.send("/tabs\r")
	w.wait("command toggles sidebar", func(v string) bool { return !strings.Contains(v, "Ctrl+Q") && !loadCheckpoint(stateFile).Sidebar })
	if requests.Load() != initialRequests {
		t.Fatal("opening history replayed a turn")
	}
	w.stop()
}
