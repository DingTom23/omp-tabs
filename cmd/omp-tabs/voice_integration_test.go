package main

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
)

// startVoiceWindow launches the isolated test launcher with OMP_TABS_VOICE_FIXTURE
// injected. The real OMP extension bridge, widget, command files, launcher key
// state machine and Settings overlays all run against a fake local speech
// worker, so no microphone or downloaded model is needed.
func startVoiceWindow(t *testing.T, p *testProject, fixture string, height int) *testWindow {
	t.Helper()
	const width = 112
	pt, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	if err = pt.Resize(width, height); err != nil {
		t.Fatal(err)
	}
	cmd := pt.Command(p.bin)
	cmd.Dir = p.cwd
	for _, k := range strings.Fields("SYSTEMROOT WINDIR SYSTEMDRIVE PROGRAMFILES PROGRAMDATA COMSPEC PATH PATHEXT USERNAME TEMP TMP NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE") {
		cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
	}
	cmd.Env = append(cmd.Env, "LANG=en_US.UTF-8", "XDG_STATE_HOME="+p.localData,
		"OMP_TABS_LANG=zh", "OMP_TABS_RECORD_TEST=1", "OMP_TABS_SOUND=off",
		"USERPROFILE="+p.home, "HOME="+p.home, "LOCALAPPDATA="+p.localData, "APPDATA="+filepath.Join(p.home, "roaming"),
		"PI_CODING_AGENT_DIR="+p.agent, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1",
		"NO_PROXY=127.0.0.1,localhost", "OMP_OFFLINE=1", "TERM=xterm-256color", "COLORTERM=truecolor",
		"OMP_TABS_VOICE_FIXTURE="+fixture)
	if exe := os.Getenv("OMP_TABS_TEST_OMP"); exe != "" {
		cmd.Env = append(cmd.Env, "OMP_TABS_OMP="+exe)
	}
	screen := cvt.NewSafeEmulator(width, height)
	if os.Getenv("OMP_TABS_TEST_PLAIN") == "" {
		screen.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool {
			screen.Emulator.SendText("\x1b[?0u")
			return true
		})
	}
	w := &testWindow{t: t, p: pt, vt: screen, done: make(chan error, 1)}
	t.Cleanup(w.stop)
	w.stopChild = startTestWindow(t, cmd)
	go func() { w.done <- cmd.Wait() }()
	go io.Copy(screen, pt)
	go io.Copy(pt, screen)
	w.has("Local Probe")
	time.Sleep(350 * time.Millisecond)
	return w
}

func writeVoiceConfig(t *testing.T, p *testProject, extra string) {
	t.Helper()
	body := `voice:
  enabled: on
  model: whisper-base
  language: zh
  autoSend: off
  dictionary:
    "Git Hub": GitHub
` + extra
	if err := os.WriteFile(filepath.Join(p.agent, "omp-tabs.yml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func writeVoiceFixture(t *testing.T, p *testProject, spec map[string]any) string {
	t.Helper()
	path := filepath.Join(p.home, "voice-fixture.json")
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func voiceIntegrationMock(t *testing.T) (*subMock, *httptest.Server, *atomic.Int32) {
	t.Helper()
	var sent atomic.Int32
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		sent.Add(1)
		return "unexpected", "", nil
	})
	return mock, server, &sent
}

func TestVoiceFixtureIntegration(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY voice pass")
	}
	_, server, sent := voiceIntegrationMock(t)
	p := newSubProject(t, "语音 项目", server.URL, "")
	writeVoiceConfig(t, p, "")
	cache := filepath.Join(p.home, "cache", "whisper-base")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "weights.bin"), make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := writeVoiceFixture(t, p, map[string]any{
		"cached": true, "cacheDir": cache,
		"partials": []string{"Git Hub 正在"}, "final": "Git Hub 最终",
		"partialMs": 20, "stopMs": 40, "micMs": 10,
	})
	w := startVoiceWindow(t, p, fixture, 30)

	// Alt+X starts local capture, the widget shows the live dictionary-applied preview.
	w.send("\x1bx")
	w.has("正在听")
	w.has("GitHub 正在")
	w.wait("voice tab mark", func(v string) bool { return strings.Contains(strings.Split(v, "\n")[0], "♪") })

	// A second Alt+X stops and inserts without sending. The dictionary rewrites "Git Hub".
	w.send("\x1bx")
	w.wait("inserted text", func(v string) bool {
		return strings.Contains(v, "GitHub 最终") && !strings.Contains(v, "正在听") && !strings.Contains(v, "Press Alt+X")
	})
	w.wait("widget and tab mark cleared", func(v string) bool {
		return !strings.Contains(strings.Split(v, "\n")[0], "♪")
	})
	if sent.Load() != 0 {
		t.Fatalf("auto-send off, but the model received %d requests\n%s", sent.Load(), w.compact())
	}

	// Esc cancels a capture and preserves the draft already in the composer.
	w.send("\x1bx")
	w.has("正在听")
	w.send("\x1b")
	w.wait("capture cancelled", func(v string) bool {
		return !strings.Contains(strings.Split(v, "\n")[0], "♪") &&
			!strings.Contains(v, "正在听") && strings.Count(v, "GitHub 最终") == 1
	})
	if sent.Load() != 0 {
		t.Fatalf("cancelled capture sent a request\n%s", w.compact())
	}

	// A further capture appends to the same draft; still no send.
	w.send("\x1bx")
	w.has("正在听")
	w.send("\x1bx")
	w.wait("appended draft", func(v string) bool {
		return !strings.Contains(strings.Split(v, "\n")[0], "♪") &&
			!strings.Contains(v, "正在听") && strings.Count(v, "GitHub 最终") == 2
	})
	if sent.Load() != 0 {
		t.Fatalf("model called before Enter\n%s", w.compact())
	}
	t.Log("voice fixture window\n" + w.compact())
}

func TestVoiceSettingsFixtureIntegration(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY voice pass")
	}
	_, server, sent := voiceIntegrationMock(t)
	p := newSubProject(t, "语音设置", server.URL, "")
	writeVoiceConfig(t, p, "")
	cache := filepath.Join(p.home, "cache", "whisper-base")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "weights.bin"), make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := writeVoiceFixture(t, p, map[string]any{
		"cached": false, "cacheDir": cache,
		"final": "Git Hub 测试", "stopMs": 30, "micMs": 10, "downloadTickMs": 20,
		"downloadSteps": []map[string]any{
			{"percent": 30, "loaded": 30, "total": 100, "file": "encoder.onnx"},
			{"percent": 75, "loaded": 75, "total": 100, "file": "decoder.onnx"},
			{"percent": 100, "loaded": 100, "total": 100, "file": "decoder.onnx"},
		},
	})
	w := startVoiceWindow(t, p, fixture, 34)

	// Settings → Voice shows the model status checked by the real extension.
	w.send("\x1bS")
	w.has("滚动与布局")
	w.send("\t\t")
	w.has("启用语音输入")
	w.has("未下载")

	// Row 8 is Download model. Fixture progress completes and cache bytes update.
	w.send(strings.Repeat("\x1b[B", 8))
	w.has("把所选模型下载到本机缓存")
	w.send("\r")
	w.wait("downloaded model status", func(v string) bool {
		return strings.Contains(v, "已下载 · 2.0 KB")
	})
	if sent.Load() != 0 {
		t.Fatal("download went through the model provider")
	}

	// Row 9 edits only the selected model's cache. Exercise the same
	// junction / directory link that the standalone worker follows.
	w.send("\x1b[B\r")
	w.has("新的绝对路径")
	destination := filepath.Join(p.home, "new-cache", "whisper-base")
	w.send("\x15\x1b[200~" + destination + "\x1b[201~\r")
	w.has("缓存位置已更新")
	if !os.SameFile(mustVoiceStat(t, cache), mustVoiceStat(t, destination)) {
		t.Fatal("OMP cache did not resolve to the selected directory")
	}
	w.send("\r")
	w.has("新的绝对路径")
	w.send("\x15")
	w.send("\r")
	w.has("缓存位置已更新")
	if os.SameFile(mustVoiceStat(t, cache), mustVoiceStat(t, destination)) {
		t.Fatal("default cache not restored")
	}

	// Row 12 is Microphone test; record, stop early, and verify dictionary result.
	w.send(strings.Repeat("\x1b[B", 3))
	w.has("录制约 5 秒")
	w.send("\r")
	w.has("正在听")
	w.send("\r")
	w.wait("microphone test result", func(v string) bool {
		return strings.Contains(v, "测试完成") && strings.Contains(v, "GitHub 测试") &&
			strings.Contains(v, "原始识别") && strings.Contains(v, "Git Hub 测试")
	})
	w.send("\x1b")
	w.has("启用语音输入")
	w.send("\x1b")
	w.wait("settings closed without insertion", func(v string) bool {
		return strings.Contains(v, "Local Probe") && !strings.Contains(v, "GitHub 测试")
	})
	if sent.Load() != 0 {
		t.Fatal("microphone test or download called the model provider")
	}
}

func mustVoiceStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
