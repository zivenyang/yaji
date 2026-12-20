package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/policy"
)

// Only public attribution facts belong in the preview. In particular the
// author-provided license text, file names, examples and usage stay out.
type reuseCreditPreview struct {
	creation.Position
	Kind         string              `json:"kind"`
	WorkID       string              `json:"workId"`
	VersionID    string              `json:"versionId"`
	Title        string              `json:"title"`
	Semver       string              `json:"semver"`
	Author       string              `json:"author"`
	AuthorID     string              `json:"authorId"`
	License      reuseLicensePreview `json:"license"`
	ExampleLabel string              `json:"exampleLabel,omitempty"`
}

type reuseLicensePreview struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

func previewLicense(raw json.RawMessage) reuseLicensePreview {
	var license reuseLicensePreview
	if err := json.Unmarshal(raw, &license); err != nil || license.Kind == "" {
		return reuseLicensePreview{Kind: legaldoc.LicenseKindUnspecified}
	}
	return license
}

type reuseMethodPreview struct {
	reuseMethod
	WorkID      string `json:"workId"`
	Environment string `json:"environment"`
}

type reusePreview struct {
	Reuse           creation.Reuse       `json:"reuse"`
	Credits         []reuseCreditPreview `json:"credits"`
	Method          reuseMethodPreview   `json:"method"`
	MissingRequired int                  `json:"missingRequired"`
	MissingOptional int                  `json:"missingOptional"`
	CanReuse        bool                 `json:"canReuse"`
}

func (s *Server) previewReuse(ctx context.Context, ref *creation.Reuse) (reusePreview, error) {
	var out reusePreview
	if ref == nil {
		return out, s.invalid("缺少固定创作参考")
	}
	if err := ref.Validate(); err != nil {
		return out, s.invalid(err.Error())
	}
	if !sameHTTPOrigin(ref.Origin, s.Cfg.PublicOrigin) {
		return out, s.invalid("创作参考来自其他实例，请核对原作")
	}
	err := s.Store.WithReadOnlySnapshot(ctx, func(snapshotCtx context.Context) error {
		selection, err := s.resolveReuseSelection(snapshotCtx, ref)
		if err != nil {
			return err
		}
		out = selection.preview(*ref)
		return nil
	})
	return out, err
}

func (selection resolvedReuse) preview(ref creation.Reuse) reusePreview {
	method := selection.Method
	out := reusePreview{
		Reuse:           ref,
		Method:          reuseMethodPreview{reuseMethod: method.method(), WorkID: method.WorkID, Environment: method.Environment},
		MissingRequired: selection.Dependencies.MissingRequired,
		MissingOptional: selection.Dependencies.MissingOptional,
		CanReuse:        selection.Dependencies.MissingRequired == 0,
	}
	for _, credit := range ref.Credits() {
		row := selection.Source
		if credit.VersionID == method.ID {
			row = method
		}
		p := row.reference(credit)
		out.Credits = append(out.Credits, reuseCreditPreview{
			Kind: p.Kind, WorkID: p.WorkID, VersionID: p.VersionID, Title: p.Title, Semver: p.Semver,
			Author: p.Author, AuthorID: p.AuthorID, License: previewLicense(row.License),
			Position: p.Position, ExampleLabel: p.ExampleLabel,
		})
	}
	return out
}

func (s *Server) handleReusePreview(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	if r.ContentLength != 0 {
		httpx.WriteError(w, r, s.invalid("预览只接受固定创作参考，不接受请求正文"))
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		httpx.WriteError(w, r, s.invalid("无法解析创作参考参数"))
		return
	}
	ref := creation.Reuse{WorkID: r.PathValue("workId"), VersionID: r.PathValue("versionId")}
	for key, values := range q {
		if len(values) != 1 {
			httpx.WriteError(w, r, s.invalid("创作参考参数不能重复"))
			return
		}
		switch key {
		case "origin":
			ref.Origin = values[0]
		case "methodVersionId":
			ref.MethodVersionID = values[0]
		case "exampleNumber", "part":
			n, err := strconv.Atoi(values[0])
			if err != nil || n < 1 {
				httpx.WriteError(w, r, s.invalid("样例和文件序号必须为正整数"))
				return
			}
			if key == "exampleNumber" {
				ref.ExampleNumber = &n
			} else {
				ref.Part = &n
			}
		default:
			httpx.WriteError(w, r, s.invalid("预览只接受固定创作参考"))
			return
		}
	}
	result, err := s.previewReuse(r.Context(), &ref)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}
