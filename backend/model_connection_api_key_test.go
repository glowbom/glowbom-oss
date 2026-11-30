package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestExperientialConfiguredAPIKeyConnection(t *testing.T) {
	service := modelConnectionFixture(t, "v1", func(request *http.Request) string {
		if request.URL.Path != "/config/providers" {
			t.Error("unexpected metadata request", request.URL.Path)
		}
		return `{"providers":[{"id":"explabs","source":"config","key":"private-api-key","options":{"baseURL":"https://api.experientiallabs.ai/v1"},"models":{"test":{"api":{"id":"test","url":"https://api.experientiallabs.ai/v1","npm":"@ai-sdk/openai-compatible"}}}}]}`
	})
	writeModelConnectionAuthFixture(t, `{"explabs":{"type":"api","key":"private-api-key"}}`)
	models := []chatModel{{ID: "explabs/test"}}
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "api-key")
}

func writeModelConnectionAuthFixture(t *testing.T, contents string) {
	t.Helper()
	paths, err := userOpenCodeRuntimePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.AuthFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.AuthFile, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConfiguredAPIKeyConnectionPreservesOverrides(t *testing.T) {
	for _, test := range []struct {
		name, source, key, options, auth, npm, headers, modelOptions string
		kind                                                         string
	}{
		{name: "retained saved key", key: `"private-api-key"`, kind: "api-key"},
		{name: "matching option wins", key: `"private-old-key"`, options: `{"apiKey":"private-api-key"}`, kind: "api-key"},
		{name: "different option", key: `"private-api-key"`, options: `{"apiKey":"private-other-key"}`},
		{name: "empty option", key: `"private-api-key"`, options: `{"apiKey":""}`},
		{name: "null option", key: `"private-api-key"`, options: `{"apiKey":null}`},
		{name: "duplicate null option", key: `"private-api-key"`, options: `{"apiKey":"private-api-key","apiKey":null}`},
		{name: "OAuth stored", key: `"private-api-key"`, auth: `{"type":"oauth","access":"private-api-key"}`},
		{name: "different saved key", key: `"private-other-key"`},
		{name: "missing runtime key"},
		{name: "custom loader", source: "custom", key: `"private-api-key"`},
		{name: "environment source", source: "env", key: `"private-api-key"`},
		{name: "unknown SDK", key: `"private-api-key"`, npm: "custom-sdk"},
		{name: "provider auth header", key: `"private-api-key"`, options: `{"headers":{"Authorization":"Bearer private-other-key"}}`},
		{name: "model auth header", key: `"private-api-key"`, headers: `{"Authorization":"Bearer private-other-key"}`},
		{name: "model API override", key: `"private-api-key"`, modelOptions: `{"apiKey":"private-other-key"}`},
		{name: "custom fetch", key: `"private-api-key"`, options: `{"fetch":true}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.source == "" {
				test.source = "config"
			}
			if test.key == "" {
				test.key = "null"
			}
			if test.options == "" {
				test.options = `{}`
			}
			if test.auth == "" {
				test.auth = `{"type":"api","key":"private-api-key"}`
			}
			if test.npm == "" {
				test.npm = "@ai-sdk/openai-compatible"
			}
			if test.headers == "" {
				test.headers = `{}`
			}
			if test.modelOptions == "" {
				test.modelOptions = `{}`
			}
			catalog := `{"providers":[{"id":"explabs","source":"` + test.source + `","key":` + test.key + `,"options":` + test.options + `,"models":{"test":{"api":{"npm":"` + test.npm + `"},"headers":` + test.headers + `,"options":` + test.modelOptions + `}}}]}`
			service := modelConnectionFixture(t, "v1", func(*http.Request) string { return catalog })
			writeModelConnectionAuthFixture(t, `{"explabs":`+test.auth+`}`)
			models := []chatModel{{ID: "explabs/test"}}
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", test.kind)
		})
	}
}

func TestConnectionMetadataDoesNotRetainDecodedKeys(t *testing.T) {
	var auth modelConnectionAuth
	if json.Unmarshal([]byte(`{"type":"api","key":"private-api-key"}`), &auth) != nil {
		t.Fatal("fixture")
	}
	encoded, err := json.Marshal(auth)
	if err != nil || string(encoded) != `{"type":"api","key":{}}` {
		t.Fatalf("unsafe decoded metadata: %s", encoded)
	}
}
