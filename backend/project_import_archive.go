package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	projectImportZIPLimit      = 32 << 20
	projectImportExpandedLimit = 64 << 20
	projectImportFileLimit     = 16 << 20
	projectImportEntryLimit    = 4096
	// Leave room for local identity fields within Chat's 64 KiB manifest limit.
	projectImportManifestLimit = 60 << 10
	projectImportStarterIcon   = "01bcee612cf3d50884bde621514e9e82983859ea7d1b06c1b46f22a2007f8552"
)

type projectImportArchive struct {
	Files        map[string][]byte
	Manifest     map[string]json.RawMessage
	Name         string
	Prototype    string
	Translations []string
	HasIcon      bool
	StarterIcon  bool
	ContentHash  string
	ArchiveHash  string
	Warnings     []string
}

var errProjectImportInvalid = errors.New("This Glowbom ZIP is incomplete or contains unsafe paths. Export the project again and try the new ZIP.")

// Uploaded project instructions and source are data. Validation never runs them.
func inspectProjectImport(ctx context.Context, data []byte) (*projectImportArchive, error) {
	if len(data) > projectImportZIPLimit {
		return nil, errors.New("Choose a ZIP smaller than 32 MB.")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) == 0 || len(z.File) > projectImportEntryLimit {
		return nil, errProjectImportInvalid
	}
	prefix, found := "", false
	for _, f := range z.File {
		if projectImportJunk(f.Name) || path.Base(f.Name) != "glowbom.json" {
			continue
		}
		if found || strings.Count(f.Name, "/") > 1 || f.FileInfo().IsDir() {
			return nil, errProjectImportInvalid
		}
		prefix, found = strings.TrimSuffix(f.Name, "glowbom.json"), true
	}
	if !found {
		return nil, nil
	}
	files := map[string][]byte{}
	spellings, kinds := map[string]string{}, map[string]bool{}
	total := 0
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(f.Name, "/")
		directory := f.FileInfo().IsDir()
		if !validProjectImportPath(name) || (!directory && !f.Mode().IsRegular()) ||
			f.Flags&(1|64) != 0 || (f.Method != zip.Store && f.Method != zip.Deflate) ||
			strings.HasSuffix(f.Name, "/") != directory {
			return nil, errProjectImportInvalid
		}
		if projectImportJunk(f.Name) {
			continue
		}
		if prefix != "" {
			if directory && name+"/" == prefix {
				continue
			}
			if !strings.HasPrefix(name, prefix) {
				return nil, errProjectImportInvalid
			}
			name = strings.TrimPrefix(name, prefix)
		}
		parts := strings.Split(name, "/")
		for i := 1; i <= len(parts); i++ {
			item := strings.Join(parts[:i], "/")
			folded, isFile := strings.ToLower(item), i == len(parts) && !directory
			if previous, ok := spellings[folded]; ok && (previous != item || kinds[folded] || isFile) {
				return nil, errProjectImportInvalid
			}
			spellings[folded], kinds[folded] = item, isFile
		}
		if directory {
			continue
		}
		limit := min(projectImportFileLimit, projectImportExpandedLimit-total)
		if name == "glowbom.json" {
			limit = min(limit, projectImportManifestLimit)
		}
		if f.UncompressedSize64 > uint64(limit) {
			return nil, errors.New("This ZIP expands beyond the supported project size. Remove generated build files and export it again.")
		}
		reader, err := f.Open()
		if err != nil {
			return nil, errProjectImportInvalid
		}
		content, readErr := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || len(content) > limit {
			return nil, errProjectImportInvalid
		}
		total += len(content)
		files[name] = content
	}
	archive := &projectImportArchive{Files: files, Translations: []string{}, Warnings: []string{}, ArchiveHash: projectImportHash(data)}
	manifest := files["glowbom.json"]
	if !utf8.Valid(manifest) || json.Unmarshal(manifest, &archive.Manifest) != nil || archive.Manifest == nil {
		return nil, errProjectImportInvalid
	}
	if err := archive.validateManifest(); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	digest := sha256.New()
	for _, name := range names {
		fmt.Fprintf(digest, "%d:%s:%d:", len(name), name, len(files[name]))
		_, _ = digest.Write(files[name])
	}
	archive.ContentHash = hex.EncodeToString(digest.Sum(nil))
	archive.Name = archive.suggestedName()
	return archive, nil
}

func projectImportHash(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func projectImportJunk(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == "__MACOSX" || part == ".DS_Store" {
			return true
		}
	}
	return false
}

func validProjectImportPath(name string) bool {
	if name == "" || len(name) > 512 || !utf8.ValidString(name) || strings.ContainsAny(name, "\\:%<>\"|?*") || path.Clean(name) != name || strings.HasPrefix(name, "/") {
		return false
	}
	for _, ch := range name {
		if unicode.IsControl(ch) {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && len([]rune(base)) == 4 && strings.ContainsRune("123456789¹²³", []rune(base)[3]) {
			return false
		}
	}
	return true
}

func (a *projectImportArchive) referencedFile(key string) (string, error) {
	raw, exists := a.Manifest[key]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", nil
	}
	var name string
	if json.Unmarshal(raw, &name) != nil {
		return "", errProjectImportInvalid
	}
	if name != "" {
		if _, exists := a.Files[name]; !validProjectImportPath(name) || !exists || name == "glowbom.json" {
			return "", errProjectImportInvalid
		}
	}
	return name, nil
}

func (a *projectImportArchive) validateManifest() error {
	if data, exists := a.Files[".glowbom/studio.json"]; exists {
		var state map[string]json.RawMessage
		if len(data) > (1<<20)-4096 || json.Unmarshal(data, &state) != nil || state == nil {
			return errors.New("The ZIP contains invalid Studio project metadata.")
		}
	}
	for _, key := range []string{"promptPath", "initialDrawingPath", "iconPath", "prototypePath", "agentsPath", "prototypeAssetsManifestPath"} {
		if _, err := a.referencedFile(key); err != nil {
			return err
		}
	}
	if name, _ := a.referencedFile("promptPath"); name != "" {
		data := a.Files[name]
		if len(data) > accountPromptLimit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return errors.New("The saved prompt is not readable text under 64 KB. Export the project again with a shorter prompt.")
		}
	}
	if name, _ := a.referencedFile("initialDrawingPath"); name != "" {
		data := a.Files[name]
		if len(data) > accountDrawingLimit || accountImageType(data) == "" {
			return errors.New("The saved reference image must be a PNG, JPEG, or WebP under 10 MB.")
		}
	}
	var targets map[string]struct {
		OutputDir string `json:"outputDir"`
	}
	if raw, ok := a.Manifest["targets"]; ok {
		if json.Unmarshal(raw, &targets) != nil || targets == nil || len(targets) > 32 {
			return errProjectImportInvalid
		}
		for _, target := range targets {
			if !validProjectImportPath(target.OutputDir) {
				return errProjectImportInvalid
			}
			found := false
			for name := range a.Files {
				found = found || strings.HasPrefix(name, target.OutputDir+"/")
			}
			if !found {
				return errProjectImportInvalid
			}
		}
	}
	var exports []importedChatExport
	if raw, ok := a.Manifest["exports"]; ok && (json.Unmarshal(raw, &exports) != nil || len(exports) > 512) {
		return errProjectImportInvalid
	}
	prototype, _ := a.referencedFile("prototypePath")
	translationBytes := 0
	for _, item := range exports {
		content, exists := a.Files[item.Path]
		if !validProjectImportPath(item.Path) || !exists || item.Path == "glowbom.json" {
			return errProjectImportInvalid
		}
		if prototype == "" && item.Format == "htmlProcessed" {
			prototype = item.Path
		}
		if _, source := importedChatStack(item); source {
			translationBytes += len(content)
			if len(content) > maxChatResultBytes || translationBytes > 16<<20 || !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
				return errors.New("The ZIP contains a saved translation that Glowbom cannot open. Export a smaller text result and try again.")
			}
		}
		if translated := projectImportTranslation(item.Format, content); translated != "" && !containsProjectImportString(a.Translations, translated) {
			a.Translations = append(a.Translations, translated)
		}
	}
	if prototype == "" && len(a.Files["prototype/index.html"]) > 0 {
		prototype = "prototype/index.html"
	}
	if prototype == "" {
		for _, item := range exports {
			if item.Format == "html" {
				prototype = item.Path
				break
			}
		}
	}
	if content := a.Files[prototype]; len(bytes.TrimSpace(content)) == 0 || len(content) > maxChatResultBytes || !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return errors.New("This Glowbom ZIP has no readable browser prototype. Export the project with its HTML result.")
	}
	a.Prototype = prototype
	icon, _ := a.referencedFile("iconPath")
	if icon == "" && len(a.Files["icon.png"]) > 0 {
		icon = "icon.png"
	}
	if icon != "" {
		config, _, err := image.DecodeConfig(bytes.NewReader(a.Files[icon]))
		if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 {
			return errors.New("The project icon is not a supported image. Export the project again without that icon.")
		}
		a.StarterIcon = projectImportHash(a.Files[icon]) == projectImportStarterIcon
		a.HasIcon = !a.StarterIcon
	}
	sort.Strings(a.Translations)
	if len(a.Translations) == 0 {
		a.Warnings = append(a.Warnings, "The browser prototype is included. Apple, Android, or web starter folders do not mean those versions have been generated or tested.")
	}
	return nil
}

func containsProjectImportString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func projectImportTranslation(format string, data []byte) string {
	starters := map[string]string{
		"swiftui": "e94c1f138eb771c3eef9b0f6a7c7efbcb00c2c96268bb282c9bd0cc4bfd30c2d",
		"kotlin":  "8a70e27d9a0734b46fc1521ecdf884127d2d8563a77285efd8ba7f2de17d864a",
		"nextjs":  "5aa11d4a9eece564e63c22e0c8b9b9a3d48b1d0602442ac6f3d68e469b3e36b5",
	}
	format = strings.ToLower(format)
	known, ok := starters[format]
	if !ok || len(bytes.TrimSpace(data)) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || projectImportHash(data) == known {
		return ""
	}
	if format == "swiftui" {
		return "swiftUI"
	}
	return format
}

func (a *projectImportArchive) suggestedName() string {
	name := strings.TrimSpace(studioJSONString(a.Manifest, "name"))
	prompt := strings.TrimSpace(studioJSONString(a.Manifest, "prompt"))
	if promptPath, _ := a.referencedFile("promptPath"); prompt == "" && promptPath != "" {
		prompt = strings.TrimSpace(string(a.Files[promptPath]))
	}
	if name == "" || strings.EqualFold(name, prompt) || len(name) > 100 || projectImportEditName(name) {
		tokens := html.NewTokenizer(bytes.NewReader(a.Files[a.Prototype]))
		inTitle := false
		for {
			token := tokens.Next()
			if token == html.ErrorToken {
				break
			}
			if token == html.StartTagToken {
				tag, _ := tokens.TagName()
				inTitle = string(tag) == "title"
			} else if token == html.TextToken && inTitle {
				candidate := projectImportSafeName(string(tokens.Text()))
				if candidate != "" && !projectImportEditName(candidate) {
					name = candidate
				}
				break
			}
		}
	}
	name = projectImportSafeName(name)
	if name == "" || projectImportEditName(name) {
		return "My imported app"
	}
	return name
}

func projectImportEditName(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range []string{"change ", "make this ", "update this ", "fix ", "remove this ", "add this ", "please "} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func projectImportSafeName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) || strings.ContainsRune("/\\:%<>\"|?*", ch) {
			return ' '
		}
		return ch
	}, name)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	for len(name) > 100 {
		runes := []rune(name)
		name = string(runes[:len(runes)-1])
	}
	if !validProjectImportPath(name) {
		return ""
	}
	return name
}
