package api

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
)

// Only the changed paths and declaration summaries are returned. The client
// must not have to download either release to decide whether to update.
type releaseComparison struct {
	FromVersionID string             `json:"fromVersionId"`
	FromSemver    string             `json:"fromSemver"`
	Added         pathChanges        `json:"added"`
	Modified      pathChanges        `json:"modified"`
	Removed       pathChanges        `json:"removed"`
	Changed       []string           `json:"changed"`
	Before        declarationSummary `json:"before"`
	After         declarationSummary `json:"after"`
}

type declarationSummary struct {
	License      reuseLicensePreview `json:"license"`
	Required     int                 `json:"required"`
	Optional     int                 `json:"optional"`
	Requirements []string            `json:"requirements"`
}

type pathChanges struct {
	Count int      `json:"count"`
	Paths []string `json:"paths"`
}

func pathsChanged(paths []string) pathChanges {
	slices.Sort(paths)
	return pathChanges{Count: len(paths), Paths: paths[:min(30, len(paths))]}
}

var manifestDigest = regexp.MustCompile(`(?i)^(sha256:)?[0-9a-f]{64}$`)

func qualityManifest(v *model.WorkVersion) (map[string]string, error) {
	// WorkVersion.Decode tolerates malformed legacy manifests for ordinary
	// browsing. Treat a partial decode as unknown, never as an empty diff.
	var files []model.FileMeta
	invalid := httpx.Err(409, "invalid_artifact", "无法核对固定版文件清单")
	if json.Unmarshal(v.FilesJSON, &files) != nil || len(files) == 0 {
		return nil, invalid
	}
	out := make(map[string]string, len(files))
	for _, f := range files {
		if f.Path == "" || out[f.Path] != "" || !manifestDigest.MatchString(f.SHA256) {
			return nil, invalid
		}
		out[f.Path] = strings.TrimPrefix(strings.ToLower(f.SHA256), "sha256:")
	}
	return out, nil
}

func describeRelease(v *model.WorkVersion) (declarationSummary, map[string]bool, error) {
	out := declarationSummary{License: previewLicense(v.License)}
	if len(v.Requirements) > 0 && json.Unmarshal(v.Requirements, &out.Requirements) != nil {
		return out, nil, httpx.Err(409, "invalid_artifact", "无法核对运行要求")
	}
	if out.Requirements == nil {
		out.Requirements = []string{}
	}
	deps := map[string]bool{}
	for _, l := range v.Relations {
		if l.Kind != creation.DependsOn {
			continue
		}
		deps[l.VersionID] = l.Optional
		if l.Optional {
			out.Optional++
		} else {
			out.Required++
		}
	}
	return out, deps, nil
}

// A file-backed license can change without any change to the declaration.
// Compare the referenced bytes using the complete, normalized manifest, before
// limiting the paths displayed to a reader. Never return the license text.
func licenseFileDigest(raw json.RawMessage, files map[string]string) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var ref struct {
		File string `json:"file"`
	}
	if err := json.Unmarshal(raw, &ref); err != nil {
		return "", httpx.Err(409, "invalid_artifact", "无法核对许可声明")
	}
	if ref.File == "" {
		return "", nil
	}
	digest, ok := files[ref.File]
	if !ok {
		return "", httpx.ErrDetails(409, "invalid_artifact", "文件清单中缺少许可声明引用的文件，无法核对许可变化", map[string]any{"reason": "license_file_unavailable"})
	}
	return digest, nil
}

func compareReleases(from, to *model.WorkVersion) (*releaseComparison, error) {
	before, err := qualityManifest(from)
	if err != nil {
		return nil, err
	}
	after, err := qualityManifest(to)
	if err != nil {
		return nil, err
	}
	added, modified, removed := []string{}, []string{}, []string{}
	for path, sha := range after {
		if old, ok := before[path]; !ok {
			added = append(added, path)
		} else if old != sha {
			modified = append(modified, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			removed = append(removed, path)
		}
	}
	old, oldDeps, err := describeRelease(from)
	if err != nil {
		return nil, err
	}
	current, newDeps, err := describeRelease(to)
	if err != nil {
		return nil, err
	}
	beforeLicense, err := licenseFileDigest(from.License, before)
	if err != nil {
		return nil, err
	}
	afterLicense, err := licenseFileDigest(to.License, after)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	// Compare public declarations, including custom license text, without
	// copying the full text or private copyright fields into the report.
	for _, field := range []struct {
		name      string
		different bool
	}{
		{"license", beforeLicense != afterLicense || !slices.Equal(from.License, to.License)},
		{"copyright", !slices.Equal(legaldoc.SanitizeCopyrightJSON(from.Copyright), legaldoc.SanitizeCopyrightJSON(to.Copyright))},
		{"requirements", !slices.Equal(old.Requirements, current.Requirements)},
		{"dependencies", !maps.Equal(oldDeps, newDeps)},
		{"capability", !reflect.DeepEqual(from.Profile.Capability, to.Profile.Capability)},
		{"showcase", !reflect.DeepEqual(from.Profile.Showcase, to.Profile.Showcase)},
	} {
		if field.different {
			changed = append(changed, field.name)
		}
	}
	return &releaseComparison{FromVersionID: from.ID, FromSemver: from.Semver, Added: pathsChanged(added), Modified: pathsChanged(modified), Removed: pathsChanged(removed), Changed: changed, Before: old, After: current}, nil
}
