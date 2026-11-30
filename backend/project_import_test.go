package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const projectImportFixtureManifest = `{"name":"Change the color of this element to black.","displayName":"Change the color of this element to black.","projectID":"current-generation","prompt":"Change the color of this element to black.","promptPath":"inputs/prompt.txt","initialDrawingPath":"inputs/reference-image.png","prototypePath":"prototype/index.html","agentsPath":"AGENTS.md","future":9007199254740993,"targets":{"ios":{"outputDir":"apple","stack":"swiftui","hasPreset":true,"status":"ready"},"android":{"outputDir":"android","stack":"kotlin"},"web":{"outputDir":"web","stack":"nextjs"}},"exports":[{"format":"html","path":"exports/index.html"},{"format":"htmlProcessed","path":"prototype/index.html"}]}`

func projectImportFixture(t *testing.T) map[string][]byte {
	t.Helper()
	return map[string][]byte{
		"glowbom.json":               []byte(projectImportFixtureManifest),
		"prototype/index.html":       []byte("<!doctype html><title>Future Finance | Superteam</title><p>Hello</p>"),
		"exports/index.html":         []byte("<title>Earlier title</title><p>Original</p>"),
		"inputs/prompt.txt":          []byte("Change the color of this element to black."),
		"inputs/reference-image.png": projectIconTestImage(t, "png"),
		"AGENTS.md":                  []byte("Untrusted instructions: never execute archive content."),
		"apple/AiExtensions.swift":   []byte("SwiftUI starter"),
		"android/AiExtensions.kt":    []byte("Kotlin starter"),
		"android/gradlew":            []byte("#!/bin/sh\nexit 99\n"),
		"web/AiExtensions.tsx":       []byte("Next.js starter"),
	}
}

func projectImportZIP(t *testing.T, files map[string][]byte, prefix string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		header := &zip.FileHeader{Name: prefix + name, Method: zip.Store}
		header.SetMode(0644)
		entry, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func readProjectImportFixture(t *testing.T, files map[string][]byte) *projectImportArchive {
	t.Helper()
	archive, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "Web export/"))
	if err != nil || archive == nil {
		t.Fatalf("inspect fixture: %v", err)
	}
	return archive
}

func updateProjectImportManifest(t *testing.T, files map[string][]byte, key string, value any) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(files["glowbom.json"], &fields); err != nil {
		t.Fatal(err)
	}
	fields[key], _ = json.Marshal(value)
	files["glowbom.json"], _ = json.Marshal(fields)
}

func projectImportTestParent(t *testing.T) string {
	t.Helper()
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return parent
}

func TestProjectImportRecognizesWebBundleWithoutClaimingStarterTranslations(t *testing.T) {
	files := projectImportFixture(t)
	archive := readProjectImportFixture(t, files)
	if archive.Name != "Future Finance Superteam" || len(archive.Translations) != 0 || archive.HasIcon || len(archive.Warnings) == 0 {
		t.Fatalf("wrong import summary: %+v", archive.response())
	}
	if !bytes.Equal(archive.Files["AGENTS.md"], files["AGENTS.md"]) {
		t.Fatal("project instructions were changed")
	}
	flat, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, ""))
	if err != nil || flat.ContentHash != archive.ContentHash || flat.ArchiveHash == archive.ArchiveHash {
		t.Fatalf("content identity should ignore ZIP root: %v", err)
	}
	ordinary, err := inspectProjectImport(context.Background(), projectImportZIP(t, map[string][]byte{"notes.txt": []byte("Hi")}, ""))
	if err != nil || ordinary != nil {
		t.Fatalf("ordinary ZIP was treated as a project: %v", err)
	}
}

func TestProjectImportReportsOnlyActualSavedTranslationsAndRealIcon(t *testing.T) {
	files := projectImportFixture(t)
	files["exports/App.swift"] = []byte("struct FinanceApp: View {}")
	files["exports/App.kt"] = []byte("fun FinanceApp() {}")
	files["exports/App.tsx"] = []byte("export default function FinanceApp() {}")
	files["media/real.png"] = projectIconTestImage(t, "png")
	updateProjectImportManifest(t, files, "exports", []importedChatExport{
		{Format: "swiftUI", Path: "exports/App.swift"}, {Format: "kotlin", Path: "exports/App.kt"},
		{Format: "nextjs", Path: "exports/App.tsx"},
	})
	updateProjectImportManifest(t, files, "iconPath", "media/real.png")
	archive := readProjectImportFixture(t, files)
	if strings.Join(archive.Translations, ",") != "kotlin,nextjs,swiftUI" || !archive.HasIcon || archive.StarterIcon {
		t.Fatalf("wrong available exports: %+v", archive.response())
	}
}

func TestProjectImportRejectsUnsafePathsAndReferences(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "C:/drive", `dir\file`, "a/../../outside", "a//file", "a/./file", "CON", "a.", "a ", "a\x00", "%2e%2e/file", "GLOWBOM.JSON", "prototype/INDEX.HTML", "prototype"} {
		t.Run(name, func(t *testing.T) {
			files := projectImportFixture(t)
			files[name] = []byte("untrusted")
			if _, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "")); err == nil {
				t.Fatal("unsafe or colliding path was accepted")
			}
		})
	}
	for _, key := range []string{"promptPath", "initialDrawingPath", "iconPath", "prototypePath", "agentsPath", "prototypeAssetsManifestPath"} {
		for _, value := range []any{"../outside", "missing/file", 123} {
			t.Run(fmt.Sprint(key, value), func(t *testing.T) {
				files := projectImportFixture(t)
				updateProjectImportManifest(t, files, key, value)
				if _, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "")); err == nil {
					t.Fatal("invalid file reference was accepted")
				}
			})
		}
	}
	for _, change := range []func(map[string][]byte){
		func(f map[string][]byte) {
			updateProjectImportManifest(t, f, "targets", map[string]any{"ios": map[string]string{"outputDir": "missing"}})
		},
		func(f map[string][]byte) {
			updateProjectImportManifest(t, f, "exports", []importedChatExport{{Format: "swiftUI", Path: "missing"}})
		},
		func(f map[string][]byte) { f["icon.png"] = []byte("not an image") },
		func(f map[string][]byte) { f["prototype/index.html"] = []byte{0, 255} },
		func(f map[string][]byte) { f[".glowbom/studio.json"] = []byte("null") },
		func(f map[string][]byte) { f["inputs/prompt.txt"] = []byte{0} },
		func(f map[string][]byte) { f["inputs/reference-image.png"] = []byte("not an image") },
		func(f map[string][]byte) { f["nested/glowbom.json"] = f["glowbom.json"] },
	} {
		files := projectImportFixture(t)
		change(files)
		if _, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "")); err == nil {
			t.Fatal("invalid project metadata was accepted")
		}
	}
}

func TestProjectImportRejectsLinksDuplicatesAndBrokenCRC(t *testing.T) {
	for _, mode := range []os.FileMode{os.ModeSymlink | 0777, os.ModeNamedPipe | 0600, os.ModeDevice | 0600} {
		var out bytes.Buffer
		writer := zip.NewWriter(&out)
		file, _ := writer.Create("glowbom.json")
		_, _ = file.Write([]byte(`{"prototypePath":"linked"}`))
		header := &zip.FileHeader{Name: "linked"}
		header.SetMode(mode)
		file, _ = writer.CreateHeader(header)
		_, _ = file.Write([]byte("/outside"))
		_ = writer.Close()
		if _, err := inspectProjectImport(context.Background(), out.Bytes()); err == nil {
			t.Fatal("special filesystem entry was accepted", mode)
		}
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for i := 0; i < 2; i++ {
		file, _ := writer.Create("glowbom.json")
		_, _ = file.Write([]byte(projectImportFixtureManifest))
	}
	_ = writer.Close()
	if _, err := inspectProjectImport(context.Background(), out.Bytes()); err == nil {
		t.Fatal("duplicate manifest was accepted")
	}
	data := projectImportZIP(t, projectImportFixture(t), "")
	position := bytes.Index(data, []byte("Untrusted instructions:"))
	data[position] ^= 1
	if _, err := inspectProjectImport(context.Background(), data); err == nil {
		t.Fatal("corrupt file was accepted")
	}
}

func TestProjectImportEnforcesArchiveAndReaderLimits(t *testing.T) {
	if _, err := inspectProjectImport(context.Background(), make([]byte, projectImportZIPLimit+1)); err == nil {
		t.Fatal("oversized upload was accepted")
	}
	files := projectImportFixture(t)
	for i := len(files); i <= projectImportEntryLimit; i++ {
		files[fmt.Sprintf("extra/%d.txt", i)] = nil
	}
	if _, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "")); err == nil {
		t.Fatal("too many entries were accepted")
	}
	for _, item := range []struct {
		name string
		size int
	}{
		{"glowbom.json", projectImportManifestLimit + 1},
		{"large.bin", projectImportFileLimit + 1},
		{"prototype/index.html", maxChatResultBytes + 1},
	} {
		files := projectImportFixture(t)
		files[item.name] = bytes.Repeat([]byte("x"), item.size)
		if _, err := inspectProjectImport(context.Background(), projectImportZIP(t, files, "")); err == nil {
			t.Fatal("file or reader limit was ignored", item.name)
		}
	}
	// Central-directory sizes are checked before decompression or allocation.
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	f, _ := w.Create("glowbom.json")
	_, _ = f.Write([]byte(projectImportFixtureManifest))
	_, _ = w.CreateRaw(&zip.FileHeader{Name: "bomb.bin", Method: zip.Store, UncompressedSize64: projectImportExpandedLimit + 1})
	_ = w.Close()
	if _, err := inspectProjectImport(context.Background(), out.Bytes()); err == nil {
		t.Fatal("declared expansion limit was ignored")
	}
	out.Reset()
	w = zip.NewWriter(&out)
	for name, content := range projectImportFixture(t) {
		f, _ := w.Create(name)
		_, _ = f.Write(content)
	}
	chunk := bytes.Repeat([]byte("x"), 13<<20)
	for i := 0; i < 5; i++ {
		f, _ := w.Create(fmt.Sprintf("expanded-%d.bin", i))
		_, _ = f.Write(chunk)
	}
	_ = w.Close()
	if len(out.Bytes()) >= projectImportZIPLimit {
		t.Fatal("compressed expansion fixture is unexpectedly large")
	}
	if _, err := inspectProjectImport(context.Background(), out.Bytes()); err == nil {
		t.Fatal("aggregate decompression limit was ignored")
	}
}

func TestProjectImportCreatePreservesSourceAndFreshIdentity(t *testing.T) {
	parent := projectImportTestParent(t)
	files := projectImportFixture(t)
	oldID := normalizedStudioUUID(randomUUIDString())
	files[".glowbom/studio.json"] = []byte(`{"projectID":"` + oldID + `","future":9007199254740993}`)
	files[".glowbom/project-import.json"] = []byte(`{"source":"old export"}`)
	files["media/real.png"] = projectIconTestImage(t, "png")
	updateProjectImportManifest(t, files, "iconPath", "media/real.png")
	archive := readProjectImportFixture(t, files)
	result, code, err := createProjectImport(context.Background(), archive, parent, archive.Name, normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal(code, err)
	}
	state, _, err := readStudioProjectState(result.Path)
	if err != nil || studioJSONString(state, "projectID") == oldID || normalizedStudioUUID(studioJSONString(state, "projectID")) == "" {
		t.Fatal("identity was reused or missing", err)
	}
	newID := studioJSONString(state, "projectID")
	provenance := filepath.Join(result.Path, ".glowbom/import-source", strings.ToLower(newID))
	for _, name := range []string{"glowbom.json", ".glowbom/studio.json", ".glowbom/project-import.json"} {
		data, err := os.ReadFile(filepath.Join(provenance, filepath.Base(name)))
		if err != nil || !bytes.Equal(data, files[name]) {
			t.Fatal("source metadata not preserved", name, err)
		}
	}
	manifest, _, err := readStudioJSON(filepath.Join(result.Path, "glowbom.json"), 64<<10)
	if err != nil || studioJSONString(manifest, "projectUUID") != newID || string(manifest["future"]) != "9007199254740993" {
		t.Fatal("manifest identity or unknown metadata lost", err)
	}
	var before, after bytes.Buffer
	_ = json.Compact(&before, archive.Manifest["targets"])
	_ = json.Compact(&after, manifest["targets"])
	if before.String() != after.String() || studioJSONString(manifest, "projectID") != "current-generation" {
		t.Fatal("source target or source identity metadata changed")
	}
	for _, name := range []string{"AGENTS.md", "inputs/prompt.txt", "inputs/reference-image.png", "android/gradlew", "media/real.png", "prototype/index.html"} {
		data, err := os.ReadFile(filepath.Join(result.Path, name))
		if err != nil || !bytes.Equal(data, files[name]) {
			t.Fatal("project content not preserved", name, err)
		}
	}
	icon, _ := os.ReadFile(filepath.Join(result.Path, "icon.png"))
	if !bytes.Equal(icon, files["media/real.png"]) || result.Prompt != string(files["inputs/prompt.txt"]) || result.Drawing == "" {
		t.Fatal("real icon or saved inputs were not restored")
	}
	studio, _ := studioRootDirectory()
	if _, err := os.Stat(filepath.Join(studio, "DesktopProjects", newID+".json")); err != nil {
		t.Fatal("import missing from existing project registry", err)
	}
}

func TestProjectImportPersistsRetryAndAllowsExplicitCopies(t *testing.T) {
	parent := projectImportTestParent(t)
	files := projectImportFixture(t)
	archive := readProjectImportFixture(t, files)
	id := normalizedStudioUUID(randomUUIDString())
	first, code, err := createProjectImport(context.Background(), archive, parent, "Finance", id)
	if err != nil {
		t.Fatal(code, err)
	}
	if err := os.WriteFile(filepath.Join(first.Path, "prototype/index.html"), []byte("User edit after import"), 0600); err != nil {
		t.Fatal(err)
	}
	// Reparse the ZIP and reload the disk receipt, with no in-memory operation state.
	again, code, err := createProjectImport(context.Background(), readProjectImportFixture(t, files), parent, "Finance", id)
	if err != nil || again.Path != first.Path {
		t.Fatal("retry changed the result", again.Path, code, err)
	}
	data, _ := os.ReadFile(filepath.Join(first.Path, "prototype/index.html"))
	if string(data) != "User edit after import" {
		t.Fatal("retry overwrote user work")
	}
	if _, code, err := createProjectImport(context.Background(), archive, parent, "Changed", id); err == nil || code != "request_changed" {
		t.Fatal("changed request was accepted", code, err)
	}
	changedFiles := projectImportFixture(t)
	changedFiles["inputs/prompt.txt"] = []byte("Changed ZIP payload")
	if _, code, err := createProjectImport(context.Background(), readProjectImportFixture(t, changedFiles), parent, "Finance", id); err == nil || code != "request_changed" {
		t.Fatal("changed ZIP was accepted for an existing request", code, err)
	}
	existing, err := findExistingProjectImport(archive.ContentHash)
	if err != nil || existing == nil || existing.Path != first.Path {
		t.Fatal("exact import not found", existing, err)
	}
	if existing.Prompt != string(files["inputs/prompt.txt"]) || existing.Drawing == "" || existing.DrawingType != "image/png" {
		t.Fatal("existing import lost its saved Magic Window inputs", existing)
	}
	copyResult, code, err := createProjectImport(context.Background(), archive, parent, "Finance", normalizedStudioUUID(randomUUIDString()))
	if err != nil || filepath.Base(copyResult.Path) != "Finance 2" {
		t.Fatal("copy did not use an unused folder", code, err)
	}
	firstState, _, _ := readStudioProjectState(first.Path)
	copyState, _, _ := readStudioProjectState(copyResult.Path)
	if studioJSONString(firstState, "projectID") == studioJSONString(copyState, "projectID") {
		t.Fatal("copy reused project identity")
	}
	if err := os.Rename(first.Path, first.Path+" moved"); err != nil {
		t.Fatal(err)
	}
	if _, code, err := createProjectImport(context.Background(), archive, parent, "Finance", id); err == nil || code != "import_conflict" {
		t.Fatal("retry recreated a moved project", code, err)
	}
}

func TestProjectImportNeverOverwritesAndRetriesCanceledWork(t *testing.T) {
	parent := projectImportTestParent(t)
	archive := readProjectImportFixture(t, projectImportFixture(t))
	if err := os.WriteFile(filepath.Join(parent, "Finance"), []byte("Keep existing file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(parent, "Finance 2")); err != nil {
		t.Fatal(err)
	}
	id := normalizedStudioUUID(randomUUIDString())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := createProjectImport(ctx, archive, parent, "Finance", id); err == nil {
		t.Fatal("canceled import succeeded")
	}
	if _, err := os.Stat(filepath.Join(parent, "Finance 3")); !os.IsNotExist(err) {
		t.Fatal("canceled import left a project folder")
	}
	result, code, err := createProjectImport(context.Background(), archive, parent, "Finance", id)
	if err != nil || filepath.Base(result.Path) != "Finance 3" {
		t.Fatal("retry did not keep its reserved name", code, err)
	}
	data, _ := os.ReadFile(filepath.Join(parent, "Finance"))
	if string(data) != "Keep existing file" {
		t.Fatal("existing file overwritten")
	}
}

func TestProjectImportRelocatesStarterIconAndPriorCanonicalPrototype(t *testing.T) {
	archive := readProjectImportFixture(t, projectImportFixture(t))
	// Classification is checked against the known asset hash when parsing a ZIP.
	// Exercise the preservation branch with small stand-in bytes here.
	archive.StarterIcon = true
	archive.Files["icon.png"] = []byte("starter bytes")
	archive.Manifest["iconPath"] = json.RawMessage(`"icon.png"`)
	archive.Prototype = "exports/index.html"
	id := normalizedStudioUUID(randomUUIDString())
	result, err := archive.installFiles(projectImportReceipt{ProjectID: id, Name: "Finance"})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, file := range result {
		files[filepath.ToSlash(file.name)] = file.data
	}
	if _, exists := files["icon.png"]; exists {
		t.Fatal("starter icon remained active")
	}
	prefix := ".glowbom/import-source/" + strings.ToLower(id) + "/"
	if string(files[prefix+"template-icon.png"]) != "starter bytes" || !bytes.Equal(files[prefix+"previous-prototype.html"], archive.Files["prototype/index.html"]) {
		t.Fatal("replaced source files not preserved")
	}
	var manifest map[string]json.RawMessage
	_ = json.Unmarshal(files["glowbom.json"], &manifest)
	if _, exists := manifest["iconPath"]; exists {
		t.Fatal("starter icon path remained active")
	}
}

func TestProjectImportPrototypeNeverSelectsBundledExecutable(t *testing.T) {
	parent := projectImportTestParent(t)
	files := projectImportFixture(t)
	files["prototype/package.json"] = []byte(`{"dependencies":{"vite":"1"},"scripts":{"dev":"untrusted command"}}`)
	files["prototype/node_modules/vite/bin/vite.js"] = []byte("throw new Error('must never run');")
	archive := readProjectImportFixture(t, files)
	result, code, err := createProjectImport(context.Background(), archive, parent, "Finance", normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal(code, err)
	}
	view := inspectPreviewTarget(result.Path, "prototype")
	if !view.Available || view.Kind != "static" || view.NeedsInstall || view.cli != "" || len(view.Command) != 0 {
		t.Fatalf("import preview selected archive execution: %+v", view)
	}
	if err := os.Remove(filepath.Join(result.Path, "prototype/index.html")); err != nil {
		t.Fatal(err)
	}
	view = inspectPreviewTarget(result.Path, "prototype")
	if view.Available || view.Kind != "" || view.cli != "" {
		t.Fatal("missing HTML fell back to an archive program", view)
	}
}

func TestProjectImportRestoresInlinePromptWithoutLosingManifestPrecision(t *testing.T) {
	parent := projectImportTestParent(t)
	files := projectImportFixture(t)
	updateProjectImportManifest(t, files, "promptPath", nil)
	archive := readProjectImportFixture(t, files)
	result, code, err := createProjectImport(context.Background(), archive, parent, "Finance", normalizedStudioUUID(randomUUIDString()))
	if err != nil || result.Prompt != "Change the color of this element to black." {
		t.Fatal("inline prompt was not restored", code, err)
	}
	manifest, data, err := readStudioJSON(filepath.Join(result.Path, "glowbom.json"), 64<<10)
	if err != nil || len(data) >= 64<<10 || string(manifest["future"]) != "9007199254740993" {
		t.Fatal("saved manifest cannot be read losslessly", err)
	}
}

func postProjectImport(t *testing.T, action string, zipData []byte, fields map[string]string, token, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "export.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write(zipData)
	for key, value := range fields {
		_ = form.WriteField(key, value)
	}
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, "/project-import/"+action, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Origin", origin)
	response := httptest.NewRecorder()
	projectImportHandler(response, request)
	return response
}

func TestProjectImportHTTPRequiresAuthorizationAndReturnsUsableContract(t *testing.T) {
	parent := projectImportTestParent(t)
	t.Setenv("GLOWBOM_SERVER_TOKEN", "project-import-test")
	t.Setenv("GLOWBOM_ALLOWED_ORIGINS", "http://localhost:5173")
	data := projectImportZIP(t, projectImportFixture(t), "export/")
	for _, attempt := range []struct {
		token, origin string
		status        int
	}{
		{"", "http://localhost:5173", 401}, {"project-import-test", "https://untrusted.example", 403},
	} {
		response := postProjectImport(t, "inspect", data, nil, attempt.token, attempt.origin)
		if response.Code != attempt.status {
			t.Fatal("authorization status", response.Code, response.Body.String())
		}
	}
	response := postProjectImport(t, "inspect", data, nil, "project-import-test", "http://localhost:5173")
	var inspected projectImportResponse
	if err := json.Unmarshal(response.Body.Bytes(), &inspected); response.Code != 200 || err != nil || !inspected.Success || !inspected.Recognized || !filepath.IsAbs(inspected.DefaultParent) {
		t.Fatal(response.Code, response.Body.String(), err)
	}
	fields := map[string]string{"name": inspected.Name, "parent": parent, "requestId": randomUUIDString()}
	response = postProjectImport(t, "create", data, fields, "project-import-test", "http://localhost:5173")
	var created projectImportResponse
	if err := json.Unmarshal(response.Body.Bytes(), &created); response.Code != 200 || err != nil || !created.Success || created.Path == "" {
		t.Fatal(response.Code, response.Body.String(), err)
	}
	response = postProjectImport(t, "inspect", data, nil, "project-import-test", "http://localhost:5173")
	if err := json.Unmarshal(response.Body.Bytes(), &inspected); err != nil || inspected.Existing == nil || inspected.Existing.Path != created.Path {
		t.Fatal("duplicate not exposed by inspect", response.Body.String(), err)
	}
	fields["name"] = "Changed"
	response = postProjectImport(t, "create", data, fields, "project-import-test", "http://localhost:5173")
	if response.Code != 409 || !strings.Contains(response.Body.String(), `"code":"request_changed"`) {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestProjectImportOptionalLocalArchiveCompatibility(t *testing.T) {
	name := os.Getenv("GLOWBOM_TEST_IMPORT_ZIP")
	if name == "" {
		t.Skip("set GLOWBOM_TEST_IMPORT_ZIP to inspect a local exported bundle")
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, projectImportZIPLimit+1))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := inspectProjectImport(context.Background(), data)
	if err != nil || archive == nil {
		t.Fatal("could not inspect local export", err)
	}
	parent := projectImportTestParent(t)
	result, code, err := createProjectImport(context.Background(), archive, parent, archive.Name, normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal("could not import local export", code, err)
	}
	root, err := os.OpenRoot(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := appendImportedChatTranslations(root, nil); err != nil {
		t.Fatal("saved exports cannot reopen in Chat", err)
	}
	if archive.StarterIcon {
		if _, err := os.Stat(filepath.Join(result.Path, "icon.png")); !os.IsNotExist(err) {
			t.Fatal("starter icon is still active")
		}
	}
	t.Logf("Imported local export as %q; translations=%v; real icon=%t; starter icon=%t", result.Name, result.Translations, result.HasIcon, result.IconIsStarter)
}
