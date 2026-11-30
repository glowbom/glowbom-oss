package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLocalProjectBuildActivity(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "desktop-token")
	t.Setenv("GLOWBOM_BIND_HOST", "127.0.0.1")
	manager := newCompanionManager(http.NotFoundHandler())
	t.Cleanup(manager.Shutdown)
	session := testCompanion(t, manager.api)
	project := sharedCompanionProject(t, session)
	other := sharedCompanionProject(t, session)
	job := manager.newRun(project, "phone", OpenCodeAgentRequest{AgentDriver: "codex", Instructions: "Follow the sketch"})
	manager.newRun(other, "phone", OpenCodeAgentRequest{AgentDriver: "codex", Instructions: "Another project"})

	get := func(m *companionManager) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, registryLocalRequest(http.MethodGet, "/companion/builds?recover=1&path="+url.QueryEscape(project.path), ""))
		var value struct {
			Path string           `json:"path"`
			Jobs []map[string]any `json:"jobs"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &value) != nil || value.Path != project.path || len(value.Jobs) != 1 {
			t.Fatalf("unexpected project build activity: %d %s", rec.Code, rec.Body.String())
		}
		return value.Jobs[0]
	}
	if value := get(manager); value["id"] != job.id || value["status"] != "running" || value["instructions"] != "Follow the sketch" {
		t.Fatalf("missing live run: %v", value)
	}
	restored := newCompanionManager(http.NotFoundHandler())
	t.Cleanup(restored.Shutdown)
	if value := get(restored); value["id"] != job.id || value["status"] == "running" {
		t.Fatalf("stale run was not recovered as finished: %v", value)
	}
	rec := httptest.NewRecorder()
	restored.ServeHTTP(rec, registryLocalRequest(http.MethodGet, "/companion/builds?finished="+job.id+"&path="+url.QueryEscape(project.path), ""))
	var incremental struct {
		Jobs      []map[string]any `json:"jobs"`
		Unchanged []string         `json:"unchanged"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &incremental) != nil || len(incremental.Jobs) != 0 || len(incremental.Unchanged) != 1 || incremental.Unchanged[0] != job.id {
		t.Fatalf("finished run was not reused: %s", rec.Body.String())
	}
	local := manager.newRun(project, "desktop", OpenCodeAgentRequest{InstructionAttachmentPaths: []string{"/private/files/sketch.png"}})
	files, _ := local.snapshot(true)["submittedFiles"].([]string)
	if len(files) != 1 || files[0] != "sketch.png" || local.snapshot(false)["submittedFiles"] != nil {
		t.Fatal("local build must retain only the filename and scope it to the owner")
	}
}
