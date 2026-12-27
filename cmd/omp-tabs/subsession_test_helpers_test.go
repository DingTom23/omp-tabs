package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// newSubProject creates a private profile with reasoning-capable models and
// the given config additions, for subsession model/effort and approval tests.
func newSubProject(t *testing.T, name, server, configExtra string) *testProject {
	t.Helper()
	home := t.TempDir()
	p := &testProject{t: t, bin: os.Getenv("OMP_TABS_TEST_EXE"), home: home, cwd: filepath.Join(home, name),
		agent: filepath.Join(home, ".omp", "agent"), localData: filepath.Join(home, "local")}
	for _, d := range []string{p.agent, p.cwd, p.localData, filepath.Join(home, "roaming")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	settings := "setupVersion: 3\ncomposer:\n  predictions: false\nupdate:\n  auto: false\nmodels:\n  offline: true\n  noJudge: true\n  noSpotlight: true\nmodelRoles:\n  default: local-fixture/alpha\npersonality: none\nretry:\n  enabled: false\ndefaultThinkingLevel: high\n" + configExtra
	thinking := func(efforts ...string) map[string]any {
		return map[string]any{"mode": "effort", "efforts": efforts}
	}
	models := map[string]any{"providers": map[string]any{
		"local-fixture": map[string]any{
			"api": "openai-completions", "apiKey": "dummy", "baseUrl": server + "/v1",
			"models": []any{
				map[string]any{"id": "alpha", "name": "Local Probe", "reasoning": true, "thinking": thinking("low", "medium", "high"), "contextWindow": 200000, "maxTokens": 4096, "input": []string{"text"}},
				map[string]any{"id": "beta", "name": "Beta Model", "reasoning": true, "thinking": thinking("low", "high"), "contextWindow": 200000, "maxTokens": 4096, "input": []string{"text"}},
				map[string]any{"id": "plain", "name": "Plain Model", "reasoning": false, "contextWindow": 200000, "maxTokens": 4096, "input": []string{"text"}},
			},
		},
	}}
	modelsJSON, _ := json.Marshal(models)
	for file, data := range map[string]string{"config.yml": settings, "models.yml": string(modelsJSON), "last-changelog-version": "19.8.6"} {
		if err := os.WriteFile(filepath.Join(p.agent, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// viewPos finds text in the rendered window. Coordinates are 1-based terminal
// cells, ready for testWindow.click.
func viewPos(t *testing.T, w *testWindow, needle string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(w.view(), "\n") {
		if before, _, ok := strings.Cut(line, needle); ok {
			return ansi.StringWidth(before) + 2, y + 1
		}
	}
	t.Fatalf("waiting to click %q\n%s", needle, w.compact())
	return 0, 0
}

func clickView(t *testing.T, w *testWindow, needle string) {
	t.Helper()
	x, y := viewPos(t, w, needle)
	w.click(x, y)
}

func parentRequests(reqs []subMockRequest) []subMockRequest {
	var out []subMockRequest
	for _, req := range reqs {
		if req.Parent {
			out = append(out, req)
		}
	}
	return out
}
func childRequests(reqs []subMockRequest) []subMockRequest {
	var out []subMockRequest
	for _, req := range reqs {
		if !req.Parent {
			out = append(out, req)
		}
	}
	return out
}
