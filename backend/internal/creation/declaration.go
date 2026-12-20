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

const MaxExamples = 4

type Example struct {
	Label  string `json:"label,omitempty"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type Showcase struct {
	Headline string    `json:"headline"`
	Examples []Example `json:"examples,omitempty"`
}

// Cards only carry the first example. This is a projection, not a write format.
type ShowcaseCard struct {
	Showcase
	ExampleCount int `json:"exampleCount"`
}

func (s *Showcase) Card() *ShowcaseCard {
	if s == nil {
		return nil
	}
	first := *s
	if len(first.Examples) > 1 {
		first.Examples = first.Examples[:1:1]
	}
	return &ShowcaseCard{Showcase: first, ExampleCount: len(s.Examples)}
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
	InspiredBy  = "inspired_by"
	DerivedFrom = "derived_from"
	ShowcaseOf  = "showcase_of"
	MaxLinks    = 30
)

// IsCredit identifies declared creative links used in discovery, impact and notifications.
func IsCredit(kind string) bool {
	return kind == CreatedWith || kind == DerivedFrom || kind == ShowcaseOf || kind == InspiredBy
}

// Position always refers to the source snapshot, never to a result's file order.
type Position struct {
	ExampleNumber *int `json:"exampleNumber,omitempty"`
	Part          *int `json:"part,omitempty"`
}

// Reuse is an input to version creation. Only the resulting credit relations
// are persisted. User notes, local paths and the draft itself are not fields.
type Reuse struct {
	Origin          string `json:"origin"`
	WorkID          string `json:"workId"`
	VersionID       string `json:"versionId"`
	MethodVersionID string `json:"methodVersionId"`
	Position
}

func (r Reuse) Credits() []Relation {
	method := Relation{Kind: CreatedWith, VersionID: r.MethodVersionID}
	if r.VersionID == r.MethodVersionID {
		method.Position = r.Position
		return []Relation{method}
	}
	return []Relation{{Kind: InspiredBy, VersionID: r.VersionID, Position: r.Position}, method}
}

type Relation struct {
	Position
	Kind      string `json:"kind"`
	VersionID string `json:"versionId"`
	Optional  bool   `json:"optional,omitempty"`
}

type Declaration struct {
	Profile
	Relations []Relation `json:"relations"`
	Reuse     *Reuse     `json:"reuse,omitempty"`
}

var (
	versionID = regexp.MustCompile(`^ver_[a-zA-Z0-9_-]{1,100}$`)
	workID    = regexp.MustCompile(`^wk_[a-zA-Z0-9_-]{1,100}$`)
)

// Validate checks the reusable-source pin without accepting any prompt or file material.
// The platform handler performs current visibility, method, and dependency checks.
func (r Reuse) Validate() error {
	if r.Origin == "" || !workID.MatchString(r.WorkID) || !versionID.MatchString(r.VersionID) || !versionID.MatchString(r.MethodVersionID) {
		return errors.New("reuse 需要实例地址、作品 ID 和两个固定版本 ID")
	}
	if (r.ExampleNumber != nil && (*r.ExampleNumber < 1 || *r.ExampleNumber > MaxExamples || r.Part != nil)) || (r.Part != nil && *r.Part < 1) {
		return errors.New("reuse 只能指定一组样例或一个文件，序号从 1 开始")
	}
	return nil
}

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
		if !valid(&s.Headline, 100) || len(s.Examples) > MaxExamples {
			return d, fmt.Errorf("showcase 需要 1–100 字的 headline，最多 %d 组样例", MaxExamples)
		}
		seen := make(map[[2]string]bool)
		for i := range s.Examples {
			item := &s.Examples[i]
			item.Label = strings.TrimSpace(item.Label)
			if utf8.RuneCountInString(item.Label) > 24 || strings.ContainsRune(item.Label, 0) || !valid(&item.Before, 800) || !valid(&item.After, 800) {
				return d, fmt.Errorf("第 %d 组样例需要 1–800 字的 before 和 after，可选 label 最多 24 字", i+1)
			}
			pair := [2]string{item.Before, item.After}
			if seen[pair] {
				return d, fmt.Errorf("第 %d 组样例重复", i+1)
			}
			seen[pair] = true
		}
	}
	count := len(d.Relations)
	if r := d.Reuse; r != nil {
		if err := r.Validate(); err != nil {
			return d, err
		}
		count += len(r.Credits())
	}
	if count > MaxLinks {
		return d, errors.New("含自动署名在内，relations 最多 30 项")
	}
	seen := map[[2]string]bool{}
	for _, rel := range d.Relations {
		if rel.ExampleNumber != nil || rel.Part != nil {
			return d, errors.New("样例或文件序号只在 reuse 中指定")
		}
		if rel.Kind != DependsOn && !IsCredit(rel.Kind) {
			return d, errors.New("不支持的关系类型")
		}
		if rel.Optional && rel.Kind != DependsOn {
			return d, errors.New("只有运行依赖可标为 optional")
		}
		if r := d.Reuse; r != nil && IsCredit(rel.Kind) && (rel.VersionID == r.VersionID || rel.VersionID == r.MethodVersionID) {
			return d, errors.New("reuse 已包含这项创作来源，无需重复声明")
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
