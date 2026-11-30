package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type demoAccessSession struct {
	Version     int    `json:"version"`
	Mode        string `json:"mode"`
	Audience    string `json:"audience"`
	DisplayName string `json:"displayName"`
	StartedAt   int64  `json:"startedAt"`
}

type demoAccessState struct {
	Session *demoAccessSession `json:"session"`
	// Existing Desktop clients read this switch as mediaEnabled.
	ExperimentalEnabled bool `json:"mediaEnabled"`
}

type demoAccessResult struct {
	demoAccessState
	Result string `json:"result"`
}

// A submitted code lasts only for this backend process. A nil state preserves
// explicit developer environment settings until the first code is submitted.
var currentDemoAccess atomic.Pointer[demoAccessState]
var demoAccessUpdate sync.Mutex

// Each experimental feature can use its own startup default until a code is applied.
func experimentalFeaturesEnabled(startupDefault bool) bool {
	state := currentDemoAccess.Load()
	if state == nil {
		return startupDefault
	}
	return state.ExperimentalEnabled
}

func newDemoSession(audience, name string) *demoAccessSession {
	return &demoAccessSession{Version: 1, Mode: "preview", Audience: audience, DisplayName: name, StartedAt: time.Now().UnixMilli()}
}

func clearTeamPreview() {
	demoAccessUpdate.Lock()
	defer demoAccessUpdate.Unlock()
	state := currentDemoAccess.Load()
	if state != nil && state.Session != nil && state.Session.Audience != "demo" {
		currentDemoAccess.Store(&demoAccessState{ExperimentalEnabled: state.ExperimentalEnabled})
	}
}

func applyDemoCode(code string) *demoAccessResult {
	demoAccessUpdate.Lock()
	defer demoAccessUpdate.Unlock()
	next := &demoAccessResult{}
	previous := currentDemoAccess.Load()
	if previous != nil && previous.Session != nil && previous.Session.Audience != "demo" {
		next.Session = previous.Session
	}
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "GLOWBOM-APPLE":
		next.Session = newDemoSession("apple", "Apple review demo")
		next.Result = "apple"
	case "GLOWBOM-YC":
		next.Session = newDemoSession("yc", "YC demo")
		next.Result = "yc"
	case "GLOWBOM-SFP":
		next.Session = newDemoSession("sfp", "Solo Founders Program demo")
		next.Result = "sfp"
	case "GLOWBOM-SPEEDRUN":
		next.Session = newDemoSession("speedrun", "a16z Speedrun demo")
		next.Result = "speedrun"
	case "GLOWBOM-EXPERIENTIAL":
		next.Session = newDemoSession("experiential", "Experiential Labs demo")
		next.Result = "experiential"
	case "GLOWBOM-EXPERIMENTAL-ON":
		next.ExperimentalEnabled = true
		next.Result = "enabled"
		if next.Session == nil {
			next.Session = newDemoSession("demo", "Glowbom demo")
		}
	case "GLOWBOM-EXPERIMENTAL-OFF", "":
		next.Result = "disabled"
	default:
		next.Result = "unrecognized"
	}
	currentDemoAccess.Store(&next.demoAccessState)
	return next
}

func demoAccessHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		state := currentDemoAccess.Load()
		if state == nil {
			state = &demoAccessState{}
		}
		writeJSON(w, state)
	case http.MethodPost:
		var request struct {
			Code *string `json:"code"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || request.Code == nil || decoder.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Enter a code, or leave it blank to turn experimental features off.", http.StatusBadRequest)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		writeJSON(w, applyDemoCode(*request.Code))
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
