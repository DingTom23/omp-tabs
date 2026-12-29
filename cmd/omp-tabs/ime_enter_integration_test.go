package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func win32Relayed(s string) string {
	var b strings.Builder
	for _, unit := range encodeUnits(s) {
		b.WriteString(keyRecord{0, 1, unit, 1, 0, 1}.String())
		b.WriteString(keyRecord{0, 1, unit, 0, 0, 1}.String())
	}
	return b.String()
}

func win32Enter() string {
	return keyRecord{13, 1, 13, 1, 0, 1}.String() + keyRecord{13, 1, 13, 0, 0, 1}.String()
}

func TestIMEEnterFixtureIntegration(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" {
		t.Skip("set OMP_TABS_TEST_EXE to run the PTY IME integration pass")
	}
	var mu sync.Mutex
	var reqs []subMockRequest
	_, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		switch {
		case strings.Contains(req.Last, "LF-PROBE"):
			return "LF-REPLY", "", nil
		case strings.Contains(req.Last, "第一段中文"):
			return "IME-REPLY", "", nil
		}
		return "unexpected", "", nil
	})
	defer server.Close()
	snapshot := func() []subMockRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]subMockRequest(nil), reqs...)
	}
	withLast := func(needle string) []subMockRequest {
		var out []subMockRequest
		for _, req := range snapshot() {
			if strings.Contains(req.Last, needle) {
				out = append(out, req)
			}
		}
		return out
	}
	p := newSubProject(t, "ime 项目", server.URL, "")
	prefs := filepath.Join(p.agent, "omp-tabs.yml")
	if err := os.WriteFile(prefs, []byte("keys:\n  imeEnter: off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := p.start(100, 30)
	time.Sleep(400 * time.Millisecond)

	// Probe OMP's raw LF behavior with imeEnter off, so the launcher forwards
	// the relayed LF byte unchanged to OMP. The composer sees 0x0A directly.
	w.send(win32Relayed("LF-PROBE-A\n"))
	time.Sleep(900 * time.Millisecond)
	lf := withLast("LF-PROBE")
	if len(lf) != 0 {
		t.Logf("bare LF verified to submit in this OMP build; non-2004 fallback uses spaces: %q", lf[0].Last)
	} else {
		w.send(win32Relayed("LF-PROBE-B") + win32Enter())
		w.wait("LF probe reply", func(v string) bool { return strings.Contains(v, "LF-REPLY") })
		lf = withLast("LF-PROBE")
		if len(lf) != 1 {
			t.Fatalf("bare LF created %d requests, want 1\n%s", len(lf), w.compact())
		}
		last := lf[0].Last
		if !strings.Contains(last, "LF-PROBE-A\nLF-PROBE-B") {
			t.Fatalf("LF did not become an inline line break: %q", last)
		}
		t.Logf("bare LF verified as inline newline in this OMP build: %q", last)
	}
	w.wait("LF probe idle", func(v string) bool { return strings.Contains(v, "LF-REPLY") })

	// Hot reload smart mode for the IME multiline scenario.
	if err := os.WriteFile(prefs, []byte("keys:\n  imeEnter: smart\n"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1600 * time.Millisecond)

	// IME speech-like segments: each piece commits with a trailing CR, one
	// segment uses CRLF. No model request may happen before the physical Enter.
	segments := []string{"第一段中文\r", "第二段中文\r\n", "最后一段\r"}
	for _, seg := range segments {
		w.send(win32Relayed(seg))
		label := strings.TrimRight(seg, "\r\n")
		w.wait("composer "+label, func(v string) bool { return strings.Contains(v, label) })
		time.Sleep(140 * time.Millisecond)
	}
	if got := withLast("段"); len(got) != 0 {
		t.Fatalf("IME segments submitted before physical Enter: %+v\n%s", got, w.compact())
	}
	t.Logf("composer before physical Enter:\n%s", w.compact())
	w.send(win32Enter())
	w.wait("IME reply", func(v string) bool { return strings.Contains(v, "IME-REPLY") })
	ime := []subMockRequest{}
	for _, req := range snapshot() {
		if strings.Contains(req.Last, "第一段中文") || strings.Contains(req.Last, "第二段中文") || strings.Contains(req.Last, "最后一段") {
			ime = append(ime, req)
		}
	}
	if len(ime) != 1 {
		t.Fatalf("multiline IME input created %d user messages, want 1: %+v\n%s", len(ime), ime, w.compact())
	}
	last := ime[0].Last
	wantPart := "第一段中文\n第二段中文\n最后一段"
	if !strings.Contains(last, wantPart) {
		t.Fatalf("multiline message lost lines or CRLF pairing: %q (want substring %q)", last, wantPart)
	}
	if strings.Count(last, "第一段中文") != 1 || strings.Count(last, "第二段中文") != 1 || strings.Count(last, "最后一段") != 1 {
		t.Fatalf("multiline message duplicated content: %q", last)
	}
	fmt.Printf("IME integration request: %q\n", last)
}
