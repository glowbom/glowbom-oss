package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type chatInputs struct {
	Version     int             `json:"version"`
	Source      string          `json:"source"`
	Prompt      string          `json:"prompt"`
	Drawing     string          `json:"drawing,omitempty"`
	DrawingType string          `json:"drawingType,omitempty"`
	InputSketch *sketchDocument `json:"inputSketch,omitempty"`
}

// Recover saved creation inputs without opening the Book or starting work.
func chatInputsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	project, err := chatProjectRoot(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, "Open a Glowbom project first.", http.StatusBadRequest)
		return
	}
	prompt, drawing, drawingType := savedProjectInputs(project)
	result := chatInputs{Version: 1, Source: "none", Prompt: ""}
	if prompt != "" || drawing != "" {
		result.Source, result.Prompt, result.Drawing, result.DrawingType = "project", prompt, drawing, drawingType
	} else if recovered, ok := readCurrentPrototypeInputs(project); ok {
		result = recovered
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, result)
}

func readCurrentPrototypeInputs(project string) (chatInputs, bool) {
	chatResultMu.Lock()
	defer chatResultMu.Unlock()
	html, err := readChatProjectFile(project, "prototype/index.html", maxChatResultBytes)
	if err != nil || html == "" {
		return chatInputs{}, false
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return chatInputs{}, false
	}
	defer root.Close()
	source := currentPrototypeBookSource(root, html)
	if source == "" {
		return chatInputs{}, false
	}
	data, err := bookRead(root, source, 2<<20)
	var record struct {
		Messages          []chatMessage `json:"messages"`
		InputSketchPath   string        `json:"inputSketchPath"`
		InputCarouselPath string        `json:"inputCarouselPath"`
		Attachments       []struct {
			Path string `json:"path"`
		} `json:"attachments"`
	}
	if err != nil || json.Unmarshal(data, &record) != nil || record.InputCarouselPath != "" {
		// A carousel cannot be represented by one drawing without losing its scope.
		return chatInputs{}, false
	}
	result := chatInputs{Version: 1, Source: "prototype"}
	for _, message := range record.Messages {
		if message.Role == "user" {
			result.Prompt = savedPrototypePrompt(message.Text)
		}
	}
	base := filepath.ToSlash(filepath.Dir(source))
	if record.InputSketchPath == "input-sketch.json" {
		data, err := bookRead(root, base+"/input-sketch.json", maxSketchDocumentBytes)
		var sketch sketchDocument
		if err == nil && json.Unmarshal(data, &sketch) == nil && validateSketchDocument(&sketch) == nil {
			result.InputSketch = &sketch
		}
	}
	if result.InputSketch == nil {
		for _, attachment := range record.Attachments {
			if !strings.HasPrefix(attachment.Path, "inputs/") || !accountProjectInputPath(attachment.Path) {
				continue
			}
			data, err := bookRead(root, base+"/"+attachment.Path, accountDrawingLimit)
			if err != nil || len(data) == 0 {
				continue
			}
			kind := accountImageType(data)
			if kind == "" {
				continue
			}
			result.Drawing, result.DrawingType = base64.StdEncoding.EncodeToString(data), kind
			break
		}
	}
	return result, result.Prompt != "" || result.Drawing != "" || result.InputSketch != nil
}

func savedPrototypePrompt(request string) string {
	if !utf8.ValidString(request) || strings.ContainsRune(request, 0) || len(request) > accountPromptLimit {
		return ""
	}
	if strings.HasPrefix(request, "Create the first working browser prototype in prototype/index.html from ") || strings.HasPrefix(request, "Update the existing browser prototype in prototype/index.html.\n\n") {
		if _, description, found := strings.Cut(request, "\n\nUser request:\n"); found {
			return strings.TrimSpace(description)
		}
		if strings.HasSuffix(request, "\n\nUse the sketch as the design brief.") {
			return ""
		}
	}
	return strings.TrimSpace(request)
}
