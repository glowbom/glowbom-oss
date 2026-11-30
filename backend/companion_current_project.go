package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const companionCurrentProjectScope = "current-project"

var errCompanionConnectionActive = errors.New("A phone connection is already active. Turn it off before sharing another project.")
var errCompanionInitialModel = errors.New("Could not share the selected build model")

// A current-project connection is authorized for the selected directory itself.
// The path alone could later refer to a different directory.
type companionCurrentProject struct {
	companionProject
	directory os.FileInfo
}

func selectedCompanionProject(paths []string) (*companionCurrentProject, error) {
	if len(paths) != 1 || !filepath.IsAbs(paths[0]) {
		return nil, errors.New("Choose one open Glowbom project to share.")
	}
	root, err := filepath.EvalSymlinks(paths[0])
	if err != nil {
		return nil, errors.New("The selected project folder is unavailable.")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, errors.New("The selected project folder is unavailable.")
	}
	manifest, err := readChatProjectFile(root, "glowbom.json", 1<<20)
	var project *GlowbomProject
	if err != nil || json.Unmarshal([]byte(manifest), &project) != nil || project == nil {
		return nil, errors.New("Open a Glowbom project before turning on the phone connection.")
	}
	name := strings.TrimSpace(project.Name)
	if name == "" {
		name = filepath.Base(root)
	}
	return &companionCurrentProject{
		companionProject: companionProject{ID: companionProjectID(root), Name: name, CreatedAt: companionProjectDate(project.CreatedAt), Available: true, path: root},
		directory:        info,
	}, nil
}

func (p *companionCurrentProject) available() bool {
	canonical, err := filepath.EvalSymlinks(p.path)
	if err != nil || canonical != p.path {
		return false
	}
	info, err := os.Stat(canonical)
	if err != nil || !os.SameFile(p.directory, info) {
		return false
	}
	manifest, err := filepath.EvalSymlinks(GetProjectPaths(canonical).Manifest)
	if err != nil || !isPathWithin(canonical, manifest) {
		return false
	}
	file, err := os.Stat(manifest)
	return err == nil && file.Mode().IsRegular()
}

func (p *companionCurrentProject) owns(job *companionJob) bool {
	return job != nil && job.kind == "build" && job.projectID == p.ID && job.projectPath == p.path
}

// Only the routes used by the build companion belong to a single-project
// connection. Desktop's broader remote controls keep their existing scope.
func (p *companionCurrentProject) allows(method string, parts []string) bool {
	switch len(parts) {
	case 1:
		return method == http.MethodGet && (parts[0] == "projects" || parts[0] == "models" || parts[0] == "builds")
	case 2:
		return parts[0] == "builds" && parts[1] != "" && (method == http.MethodGet || method == http.MethodDelete)
	case 3:
		if parts[0] == "builds" {
			return parts[1] != "" && parts[2] == "respond" && method == http.MethodPost
		}
		if parts[0] == "projects" && parts[1] == p.ID {
			switch parts[2] {
			case "build-targets":
				return method == http.MethodGet
			case "build", "attachments":
				return method == http.MethodPost
			case "previews":
				return method == http.MethodGet || method == http.MethodPost
			}
		}
	case 5:
		return method == http.MethodPost && parts[0] == "projects" && parts[1] == p.ID && parts[2] == "preview" &&
			validCompanionPreviewTarget(parts[3]) && parts[4] == "browser-session"
	}
	return false
}
