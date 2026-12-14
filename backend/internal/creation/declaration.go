// Package creation describes the human example and reusable method of a fixed
// work version. A file format says nothing about either role.
package creation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Capability struct {
	Task   string `json:"task"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Usage  string `json:"usage"`
}

type Showcase struct {
	Headline string `json:"headline"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
}

// Only Profile is safe to serialize directly on a version. Relations require
// a new visibility decision for each endpoint, even for a previously read link.
type Profile struct {
	Capability *Capability `json:"capability,omitempty"`
	Showcase   *Showcase   `json:"showcase,omitempty"`
}

const (
	DependsOn   = "depends_on"
	CreatedWith = "created_with"
	DerivedFrom = "derived_from"
	ShowcaseOf  = "showcase_of"
	MaxLinks    = 30
)

type Relation struct {
	Kind      string `json:"kind"`
	VersionID string `json:"versionId"`
	Optional  bool   `json:"optional,omitempty"`
}

type Declaration struct {
	Profile
	Relations []Relation `json:"relations"`
}

var versionID = regexp.MustCompile(`^ver_[a-zA-Z0-9_-]{1,100}$`)

func Parse(raw []byte) (Declaration, error) {
	var d Declaration
	if len(raw) == 0 {
		return d, nil
	}
	if len(raw) > 32<<10 || !json.Valid(raw) || bytes.TrimSpace(raw)[0] != '{' {
		return d, errors.New("creation 必须是 32 KiB 以内的 JSON 对象")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, fmt.Errorf("creation 格式不正确: %w", err)
	}
	if c := d.Capability; c != nil {
		if !valid(&c.Task, 160) || !valid(&c.Input, 500) || !valid(&c.Output, 500) || !valid(&c.Usage, 2000) {
			return d, errors.New("capability 必填 task、input、output、usage，长度上限分别为 160、500、500、2000 字符")
		}
	}
	if s := d.Showcase; s != nil {
		s.Before = strings.TrimSpace(s.Before)
		s.After = strings.TrimSpace(s.After)
		if !valid(&s.Headline, 100) || (s.Before == "") != (s.After == "") || utf8.RuneCountInString(s.Before) > 800 || utf8.RuneCountInString(s.After) > 800 {
			return d, errors.New("showcase 需要 1–100 字的 headline，提供对照样例时 before 与 after 需成对填写，各最多 800 字")
		}
	}
	if len(d.Relations) > MaxLinks {
		return d, errors.New("relations 最多 30 项")
	}
	seen := map[[2]string]bool{}
	for _, rel := range d.Relations {
		switch rel.Kind {
		case DependsOn, CreatedWith, DerivedFrom, ShowcaseOf:
		default:
			return d, errors.New("不支持的关系类型")
		}
		if rel.Optional && rel.Kind != DependsOn {
			return d, errors.New("只有运行依赖可标为 optional")
		}
		key := [2]string{rel.Kind, rel.VersionID}
		if !versionID.MatchString(rel.VersionID) || seen[key] {
			return d, errors.New("关系必须使用固定 versionId，同一关系不能重复")
		}
		seen[key] = true
	}
	return d, nil
}

func valid(v *string, limit int) bool {
	*v = strings.TrimSpace(*v)
	return *v != "" && utf8.RuneCountInString(*v) <= limit && !strings.ContainsRune(*v, 0)
}
