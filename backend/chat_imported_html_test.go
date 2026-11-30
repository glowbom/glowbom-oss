package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const importedHTMLSource = `<!doctype html><html><script>const image = "glowbomimages:A quiet seaside harbor";</script></html>`
const importedHTMLPreview = `<!doctype html><html><script>const image = "data:image/png;base64,aW1hZ2U=";</script></html>`

func importedHTMLProject(t *testing.T) string {
	t.Helper()
	project := translationProject(t)
	if err := saveChatPrototype(project, importedHTMLPreview, translationSource, nil, "test/model", nil); err != nil {
		t.Fatal(err)
	}
	writeImportedChatManifest(t, project, importedHTMLExports())
	writeImportedChatCode(t, project, "exports/index.html", importedHTMLSource)
	writeImportedChatCode(t, project, "exports/index.processed.html", importedHTMLPreview)
	return project
}

func importedHTMLExports() []importedChatExport {
	return []importedChatExport{
		{Format: "html", Path: "exports/index.html"},
		{Format: "htmlProcessed", Path: "exports/index.processed.html"},
	}
}

func readImportedHTMLForTest(t *testing.T, project, preview string) (string, error) {
	t.Helper()
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	return readImportedChatHTML(root, preview)
}

func importedHTMLFileSnapshot(t *testing.T, project string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	if err := filepath.WalkDir(project, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		files[name] = sha256.Sum256(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestChatResultImportedHTMLKeepsSourceSeparateFromPreview(t *testing.T) {
	project := importedHTMLProject(t)
	stack := chatStack{ID: "swiftui", Name: "SwiftUI", Description: "SwiftUI views"}
	if _, err := saveChatTranslation(project, stack, "struct HarborView {}", importedHTMLPreview, "", "test/model"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	wantBookSource := currentPrototypeBookSource(root, importedHTMLPreview)
	_ = root.Close()
	if wantBookSource == "" {
		t.Fatal("fixture has no prototype record")
	}
	before := importedHTMLFileSnapshot(t, project)
	result := readTestChatResult(t, project)
	if result.HTML != importedHTMLSource || strings.Contains(result.HTML, "data:image") {
		t.Fatal("HTML source lost its image prompt or used the rendered image")
	}
	if result.SourceHash != chatSourceHash(importedHTMLPreview) || result.BookSource != wantBookSource {
		t.Fatal("displaying imported source changed the preview revision or Book identity")
	}
	if len(result.Translations) != 1 || result.Translations[0].Outdated {
		t.Fatal("displaying imported source marked the current translation as outdated")
	}
	if after := importedHTMLFileSnapshot(t, project); !reflect.DeepEqual(before, after) {
		t.Fatal("opening imported HTML modified project files")
	}
}

func TestChatResultImportedHTMLUsesLocalEdits(t *testing.T) {
	project := importedHTMLProject(t)
	edited := strings.Replace(importedHTMLPreview, "const image", "const changedImage", 1)
	writeImportedChatCode(t, project, "prototype/index.html", edited)
	result := readTestChatResult(t, project)
	if result.HTML != edited || result.SourceHash != chatSourceHash(edited) {
		t.Fatal("the original export hid local prototype changes")
	}
	if result.BookSource != "" {
		t.Fatal("an edited prototype inherited the original Book identity")
	}
}

func TestImportedHTMLFallsBackWithoutAnUnambiguousSourcePair(t *testing.T) {
	for _, kind := range []string{"no exports", "source only", "preview only", "duplicate source", "duplicate preview", "missing source", "missing preview", "empty source", "empty preview"} {
		t.Run(kind, func(t *testing.T) {
			project := importedHTMLProject(t)
			exports := importedHTMLExports()
			switch kind {
			case "no exports":
				exports = nil
			case "source only":
				exports = exports[:1]
			case "preview only":
				exports = exports[1:]
			case "duplicate source":
				exports = append(exports, exports[0])
			case "duplicate preview":
				exports = append(exports, exports[1])
			case "missing source":
				exports[0].Path = "exports/missing.html"
			case "missing preview":
				exports[1].Path = "exports/missing.html"
			case "empty source":
				writeImportedChatCode(t, project, exports[0].Path, " \n")
			case "empty preview":
				writeImportedChatCode(t, project, exports[1].Path, " \n")
			}
			writeImportedChatManifest(t, project, exports)
			got, err := readImportedHTMLForTest(t, project, importedHTMLPreview)
			if err != nil || got != importedHTMLPreview {
				t.Fatalf("missing or ambiguous exports replaced the current prototype: %v", err)
			}
		})
	}
}

func TestImportedHTMLRejectsUnsafeOrInvalidExports(t *testing.T) {
	for _, index := range []int{0, 1} {
		role := []string{"source", "preview"}[index]
		for _, kind := range []string{"traversal", "absolute", "escaping symlink", "oversized", "invalid utf8", "nul", "directory"} {
			t.Run(role+"/"+kind, func(t *testing.T) {
				project := importedHTMLProject(t)
				exports := importedHTMLExports()
				outside := filepath.Join(t.TempDir(), "private.html")
				if err := os.WriteFile(outside, []byte("private source"), 0600); err != nil {
					t.Fatal(err)
				}
				name := exports[index].Path
				switch kind {
				case "traversal":
					exports[index].Path = "../private.html"
				case "absolute":
					exports[index].Path = outside
				case "escaping symlink":
					if err := os.Remove(filepath.Join(project, name)); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(outside, filepath.Join(project, name)); err != nil {
						t.Fatal(err)
					}
				case "oversized":
					writeImportedChatCode(t, project, name, strings.Repeat("x", maxChatResultBytes+1))
				case "invalid utf8":
					writeImportedChatCode(t, project, name, "\xff")
				case "nul":
					writeImportedChatCode(t, project, name, "\x00")
				case "directory":
					exports[index].Path = "exports"
				}
				writeImportedChatManifest(t, project, exports)
				got, err := readImportedHTMLForTest(t, project, importedHTMLPreview)
				if err == nil || strings.Contains(got, "private source") || strings.Contains(err.Error(), "private source") {
					t.Fatalf("accepted invalid %s export or exposed its content: %v", role, err)
				}
			})
		}
	}
}

func TestImportedHTMLNeverTreatsLivePrototypeAsSavedPreview(t *testing.T) {
	for _, kind := range []string{"runtime path", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			project := importedHTMLProject(t)
			exports := importedHTMLExports()
			runtimePath := filepath.Join(project, "prototype/index.html")
			processedPath := filepath.Join(project, exports[1].Path)
			if kind == "runtime path" {
				exports[1].Path = "prototype/index.html"
			} else {
				if err := os.Remove(processedPath); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "symlink" {
					err = os.Symlink("../prototype/index.html", processedPath)
				} else {
					err = os.Link(runtimePath, processedPath)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			writeImportedChatManifest(t, project, exports)
			edited := strings.Replace(importedHTMLPreview, "const image", "const editedImage", 1)
			writeImportedChatCode(t, project, "prototype/index.html", edited)
			got, err := readImportedHTMLForTest(t, project, edited)
			if err != nil || got != edited {
				t.Fatalf("an aliased preview hid newer prototype changes: %v", err)
			}
		})
	}
}

func TestImportedHTMLOptionalLocalArchive(t *testing.T) {
	name := os.Getenv("GLOWBOM_TEST_PROJECT_ZIP")
	if name == "" {
		name = os.Getenv("GLOWBOM_TEST_IMPORT_ZIP")
	}
	if name == "" {
		t.Skip("set GLOWBOM_TEST_PROJECT_ZIP to test an exported project with image prompts")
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
		t.Fatal("could not inspect exported project", err)
	}
	var exports []importedChatExport
	if err := json.Unmarshal(archive.Manifest["exports"], &exports); err != nil {
		t.Fatal("could not read exported project manifest", err)
	}
	var source, processed string
	for _, export := range exports {
		switch export.Format {
		case "html":
			source = string(archive.Files[export.Path])
		case "htmlProcessed":
			processed = string(archive.Files[export.Path])
		}
	}
	if !strings.Contains(source, "glowbomimages:") || source == processed || processed == "" {
		t.Fatal("choose a project with separate HTML image prompts and a processed preview")
	}
	parent := projectImportTestParent(t)
	created, code, err := createProjectImport(context.Background(), archive, parent, archive.Name, normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal("could not import exported project", code, err)
	}
	result := readTestChatResult(t, created.Path)
	if result.HTML != source || result.SourceHash != chatSourceHash(processed) {
		t.Fatal("imported result did not preserve the original source and rendered revision")
	}
	saved, err := os.ReadFile(filepath.Join(created.Path, "prototype/index.html"))
	if err != nil || string(saved) != processed {
		t.Fatal("reading the original source changed the rendered preview", err)
	}
}
