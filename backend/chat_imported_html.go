package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"unicode/utf8"
)

// A web export keeps image prompts in its source and resolved images in its
// preview. Use that source only while it still describes the current preview.
// Reading a result must not restore an old export over a later local edit.
func readImportedChatHTML(root *os.Root, preview string) (string, error) {
	data, err := readImportedChatFile(root, "glowbom.json", 64<<10)
	if err != nil {
		return "", err
	}
	if len(data) == 0 || preview == "" {
		return preview, nil
	}
	var manifest struct {
		Exports []importedChatExport `json:"exports"`
	}
	if json.Unmarshal(data, &manifest) != nil || len(manifest.Exports) > 512 {
		return "", errors.New("Could not read the project's saved HTML source.")
	}
	var sourcePath, previewPath string
	var sources, previews int
	for _, export := range manifest.Exports {
		switch strings.ToLower(strings.TrimSpace(export.Format)) {
		case "html":
			sourcePath = export.Path
			sources++
		case "htmlprocessed":
			previewPath = export.Path
			previews++
		}
	}
	// A missing or ambiguous pair cannot establish which source is current.
	if sources != 1 || previews != 1 {
		return preview, nil
	}
	processed, err := readImportedChatFile(root, previewPath, maxChatResultBytes)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(processed) || strings.ContainsRune(string(processed), '\x00') {
		return "", errors.New("The saved HTML preview is not valid source text.")
	}
	if string(processed) != preview {
		return preview, nil
	}
	// Comparing the live file to itself (including an alias) cannot prove that
	// an old export still matches it after an edit.
	liveInfo, liveErr := root.Stat("prototype/index.html")
	processedInfo, processedErr := root.Stat(previewPath)
	if liveErr != nil || processedErr != nil || os.SameFile(liveInfo, processedInfo) {
		return preview, nil
	}
	source, err := readImportedChatFile(root, sourcePath, maxChatResultBytes)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(source) || strings.ContainsRune(string(source), '\x00') {
		return "", errors.New("The saved HTML is not valid source text.")
	}
	if strings.TrimSpace(string(source)) == "" {
		return preview, nil
	}
	return string(source), nil
}
