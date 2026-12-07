package preview

import (
	"path"
	"strings"

	"yaji/internal/model"
)

// previewResolution is the result of mapping a request path onto the version's
// immutable file list. fallback=true means the entry HTML was returned for a
// route that does not correspond to a file (SPA history fallback).
type previewResolution struct {
	Path     string
	Fallback bool
}

// resolvePreviewPath implements the path-mode static hosting rules:
//   - exact file first;
//   - directory index for trailing "/";
//   - ".html" and "/index.html" for extensionless paths;
//   - for an HTML entry, root-relative paths resolve under the entry directory
//     (e.g. dist/index.html + assets/app.js -> dist/assets/app.js);
//   - explicit SPA history fallback to the entry when an HTML document is
//     requested and no file matches.
//
// It only returns paths present in files, so a ticket can never expose a
// package path outside the immutable version manifest.
func resolvePreviewPath(requestPath string, files []model.FileMeta, entry *string, acceptsHTML bool) (previewResolution, bool) {
	cleaned, trailingSlash, ok := cleanPreviewRequestPath(requestPath)
	if !ok {
		return previewResolution{}, false
	}
	fileSet := make(map[string]struct{}, len(files))
	for _, file := range files {
		fileSet[file.Path] = struct{}{}
	}
	entryPath := ""
	if entry != nil {
		entryPath = *entry
	}
	if !isExposedFile(entryPath, fileSet) {
		entryPath = ""
	}
	entryIsHTML := strings.HasSuffix(strings.ToLower(entryPath), ".html") || strings.HasSuffix(strings.ToLower(entryPath), ".htm")
	entryDir := ""
	if entryIsHTML && entryPath != "" {
		entryDir = path.Dir(entryPath)
		if entryDir == "." {
			entryDir = ""
		}
	}

	if cleaned == "" {
		if entryPath == "" {
			return previewResolution{}, false
		}
		return previewResolution{Path: entryPath}, true
	}

	// A built site's siteRoot is the entry directory. Try it before the raw
	// package path so /assets/app.js maps to dist/assets/app.js.
	candidates := make([]string, 0, 2)
	if entryIsHTML && entryDir != "" {
		candidates = append(candidates, path.Join(entryDir, cleaned))
	}
	candidates = append(candidates, cleaned)
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		if resolved, found := resolveStaticCandidate(candidate, trailingSlash, fileSet); found {
			return previewResolution{Path: resolved}, true
		}
	}

	if entryIsHTML && acceptsHTML && path.Ext(cleaned) == "" {
		return previewResolution{Path: entryPath, Fallback: true}, true
	}
	return previewResolution{}, false
}

func cleanPreviewRequestPath(raw string) (cleaned string, trailingSlash bool, ok bool) {
	if strings.ContainsAny(raw, "\\\x00") || strings.HasPrefix(raw, "/") {
		return "", false, false
	}
	trailingSlash = strings.HasSuffix(raw, "/")
	cleaned = path.Clean("/" + raw)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "." {
		cleaned = ""
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false, false
	}
	return cleaned, trailingSlash, true
}

func resolveStaticCandidate(candidate string, trailingSlash bool, fileSet map[string]struct{}) (string, bool) {
	if isExposedFile(candidate, fileSet) {
		return candidate, true
	}
	if trailingSlash {
		index := path.Join(candidate, "index.html")
		if isExposedFile(index, fileSet) {
			return index, true
		}
	}
	if path.Ext(candidate) == "" {
		if isExposedFile(candidate+".html", fileSet) {
			return candidate + ".html", true
		}
		index := path.Join(candidate, "index.html")
		if isExposedFile(index, fileSet) {
			return index, true
		}
	}
	return "", false
}

func isExposedFile(candidate string, fileSet map[string]struct{}) bool {
	if candidate == "" {
		return false
	}
	_, ok := fileSet[candidate]
	return ok
}
