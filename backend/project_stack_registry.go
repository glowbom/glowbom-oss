package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Keep the existing previews.json array readable by older clients. Removals are
// separate because source files and translation history survive removing a stack.
type removedProjectStack struct {
	ID            string `json:"id"`
	TranslationID string `json:"translationId"`
	Directory     string `json:"directory"`
}

type projectStackRegistry struct {
	saved   []previewDefinition
	removed []removedProjectStack
	targets []previewDefinition
}

func (d previewDefinition) translationID() string {
	if d.TranslationID != "" {
		return d.TranslationID
	}
	if chatStackIDPattern.MatchString(d.ID) {
		return d.ID
	}
	// Some older preview IDs support characters that translation IDs do not.
	return "custom-" + chatSourceHash(d.ID)[:32]
}

func readProjectStackRegistry(project string) (projectStackRegistry, error) {
	saved, err := readSavedPreviewDefinitions(project)
	if err != nil {
		return projectStackRegistry{}, err
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return projectStackRegistry{}, err
	}
	defer root.Close()
	state := projectStackRegistry{saved: saved}
	state.removed, err = readRemovedProjectStacks(root)
	if err != nil {
		return state, err
	}
	seen := map[string]bool{"prototype": true, "swiftui": true, "kotlin": true, "nextjs": true}
	removedIDs := state.removedIDs()
	for _, id := range removedIDs {
		seen[id] = true
	}
	for _, d := range saved {
		if slices.ContainsFunc(state.removed, func(r removedProjectStack) bool { return r.ID == d.ID }) {
			continue
		}
		if strings.HasPrefix(d.ID, "custom-") {
			if d.TranslationID == "" && d.translationID() != d.ID {
				d.TranslationID = d.translationID()
			}
			seen[d.translationID()] = true
		}
		state.targets = append(state.targets, d)
	}
	legacy := legacyProjectStacks(root, seen)
	for _, stack := range legacy {
		id := stack.ID
		if !strings.HasPrefix(id, "custom-") {
			id = "custom-legacy-" + chatSourceHash(stack.ID)[:24]
		}
		// Older translations described source output without choosing a build
		// folder. Use a dedicated destination and leave the original export alone.
		d := previewDefinition{ID: id, Name: stack.Name, Directory: "stacks/" + stack.ID, TranslationID: stack.ID, TranslationDescription: stack.Description}
		if !slices.ContainsFunc(state.targets, func(existing previewDefinition) bool { return existing.ID == id }) {
			state.targets = append(state.targets, d)
		}
	}
	return state, nil
}

func readRemovedProjectStacks(root *os.Root) ([]removedProjectStack, error) {
	data, err := readImportedChatFile(root, ".glowbom/removed-stacks.json", 512<<10)
	if err != nil || data == nil {
		return nil, err
	}
	var removed []removedProjectStack
	if json.Unmarshal(data, &removed) != nil {
		return nil, errors.New("Could not read the project's removed stacks.")
	}
	for _, record := range removed {
		if !strings.HasPrefix(record.ID, "custom-") || !chatStackIDPattern.MatchString(record.TranslationID) || isDefaultTranslation(record.TranslationID) || !filepath.IsLocal(record.Directory) {
			return nil, errors.New("The project's removed stack settings are invalid.")
		}
	}
	return removed, nil
}

func checkTranslationTarget(root *os.Root, id string) error {
	removed, err := readRemovedProjectStacks(root)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(removed, func(r removedProjectStack) bool { return r.TranslationID == id }) {
		return errors.New("This stack was removed from the project. Its saved source is unchanged.")
	}
	return nil
}

func (s projectStackRegistry) removedIDs() []string {
	ids := []string{}
	for _, r := range s.removed {
		ids = append(ids, r.ID)
		if r.TranslationID != "" && r.TranslationID != r.ID {
			ids = append(ids, r.TranslationID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s projectStackRegistry) saveRemoved(project string) error {
	// An in-flight translation and a removal commit in order. A translation
	// that loses this race keeps the previously saved source intact.
	chatResultMu.Lock()
	defer chatResultMu.Unlock()
	data, err := json.MarshalIndent(s.removed, "", "  ")
	if err != nil || len(data) > 512<<10 {
		return errors.New("The project's removed stacks are too large to save.")
	}
	return writePreviewSettings(project, "removed-stacks.json", append(data, '\n'))
}

// Preview polling only needs the stack metadata. Completed local translation
// files written by Glowbom begin with the ID, name and description.
func localLegacyStacks(root *os.Root, seen map[string]bool) []chatStack {
	info, err := root.Lstat(".glowbom/translations")
	if err != nil || !info.IsDir() {
		return nil
	}
	dir, err := root.Open(".glowbom/translations")
	if err != nil {
		return nil
	}
	defer dir.Close()
	entries, err := dir.ReadDir(513)
	if (err != nil && !errors.Is(err, io.EOF)) || len(entries) > 512 {
		return nil
	}
	var stacks []chatStack
	for _, entry := range entries {
		if len(stacks) >= maxChatTranslations {
			break
		}
		name := entry.Name()
		id, _, _ := strings.Cut(name, ".")
		if seen[id] || !chatTranslationFilePattern.MatchString(name) || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(".glowbom/translations", name)
		marker, err := root.Lstat(path + ".ready")
		if err != nil || !marker.Mode().IsRegular() {
			continue
		}
		if stack, ok := readLocalStackHeader(root, path, id); ok {
			seen[id] = true
			stacks = append(stacks, stack)
		}
	}
	return stacks
}

func legacyProjectStacks(root *os.Root, seen map[string]bool) []chatStack {
	stacks := localLegacyStacks(root, seen)
	data, err := readImportedChatFile(root, "glowbom.json", 64<<10)
	var manifest struct {
		Exports []importedChatExport `json:"exports"`
	}
	if err == nil && json.Unmarshal(data, &manifest) == nil && len(manifest.Exports) <= 512 {
		for _, export := range manifest.Exports {
			if len(stacks) >= maxChatTranslations {
				break
			}
			stack, ok := importedChatStack(export)
			if !ok || seen[stack.ID] || !validImportedChatPath(export.Path) {
				continue
			}
			if hasImportedStackCode(root, export.Path) {
				seen[stack.ID] = true
				stacks = append(stacks, stack)
			}
		}
	}
	slices.SortFunc(stacks, func(a, b chatStack) int { return strings.Compare(a.ID, b.ID) })
	return stacks
}

type importedStackProbe struct {
	info       os.FileInfo
	start, end int64
	found      bool
}

var importedStackProbes = struct {
	sync.Mutex
	files map[string]importedStackProbe
}{files: make(map[string]importedStackProbe)}

// Check at most 1 KiB per manifest entry per inspection. The manifest has at
// most 512 entries. Start at both ends so indented source is usually found on
// the first check. Remember progress through padding and completed results.
func hasImportedStackCode(root *os.Root, path string) bool {
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxChatResultBytes {
		return false
	}
	key := filepath.Join(root.Name(), path)
	importedStackProbes.Lock()
	defer importedStackProbes.Unlock()
	probe, ok := importedStackProbes.files[key]
	if !ok || !os.SameFile(info, probe.info) || info.Size() != probe.info.Size() || !info.ModTime().Equal(probe.info.ModTime()) {
		probe = importedStackProbe{info: info, end: info.Size()}
	}
	if probe.found || probe.start >= probe.end {
		return probe.found
	}
	file, err := root.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var chunk [512]byte
	front := min(int64(len(chunk)), probe.end-probe.start)
	n, err := file.ReadAt(chunk[:front], probe.start)
	if err != nil && err != io.EOF {
		return false
	}
	probe.start += int64(n)
	probe.found = len(bytes.TrimSpace(chunk[:n])) > 0
	if !probe.found && probe.end > probe.start {
		back := min(int64(len(chunk)), probe.end-probe.start)
		n, err = file.ReadAt(chunk[:back], probe.end-back)
		if err != nil && err != io.EOF {
			return false
		}
		probe.end -= int64(n)
		probe.found = len(bytes.TrimSpace(chunk[:n])) > 0
	}
	if !ok && len(importedStackProbes.files) >= 2048 {
		clear(importedStackProbes.files)
	}
	importedStackProbes.files[key] = probe
	return probe.found
}

// Portable JSON can have its fields in any order. Cache only the metadata of
// uncommon records whose source appears before the stack fields.
type cachedStackHeader struct {
	info  os.FileInfo
	stack chatStack
}

var reorderedStackHeaders = struct {
	sync.Mutex
	entries map[string]cachedStackHeader
}{entries: make(map[string]cachedStackHeader)}

func readReorderedStackHeader(file *os.File, id string) (chatStack, bool) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxChatTranslationRecordBytes {
		return chatStack{}, false
	}
	reorderedStackHeaders.Lock()
	defer reorderedStackHeaders.Unlock()
	previous, ok := reorderedStackHeaders.entries[file.Name()]
	if ok && os.SameFile(info, previous.info) && info.Size() == previous.info.Size() && info.ModTime() == previous.info.ModTime() {
		return previous.stack, true
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return chatStack{}, false
	}
	var stack chatStack
	if json.NewDecoder(io.LimitReader(file, maxChatTranslationRecordBytes)).Decode(&stack) != nil || stack.ID != id || validateChatStack(stack) != nil {
		return chatStack{}, false
	}
	if len(reorderedStackHeaders.entries) >= 64 {
		clear(reorderedStackHeaders.entries)
	}
	reorderedStackHeaders.entries[file.Name()] = cachedStackHeader{info, stack}
	return stack, true
}

func readLocalStackHeader(root *os.Root, path, id string) (chatStack, bool) {
	file, err := root.Open(path)
	if err != nil {
		return chatStack{}, false
	}
	defer file.Close()
	// JSON can escape a character to six bytes. Bound header reads even for
	// malformed files with a large code field before the stack metadata.
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	if tok, err := decoder.Token(); err != nil || tok != json.Delim('{') {
		return chatStack{}, false
	}
	var stack chatStack
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return chatStack{}, false
		}
		var field *string
		switch key {
		case "id":
			field = &stack.ID
		case "name":
			field = &stack.Name
		case "description":
			field = &stack.Description
		default:
			return readReorderedStackHeader(file, id)
		}
		if err := decoder.Decode(field); err != nil {
			return chatStack{}, false
		}
		if stack.ID == id && stack.Name != "" && stack.Description != "" {
			return stack, validateChatStack(stack) == nil
		}
	}
	return chatStack{}, false
}
