package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"maps"
	"regexp"
	"strconv"
	"strings"
)

const CentralWrite = "yaji-reviewed-write-v3"
const DirectWrite = "yaji-direct-reviewed-write-v1"

type Operation struct {
	Family, Scope, Tool, Action, Target, Arguments, Snapshot string
	Revision                                                 bool
}

var Operations = map[string]Operation{
	"draft.create":      {"draft", "yaji:publish", "yaji_create_work", "create", "intent", "title kind allowFork idempotency_key", "basis payload", false},
	"draft.version":     {"draft", "yaji:publish", "yaji_create_version", "version", "intent work_id operation_id", "workId semver publish files license creation idempotency_key", "basis payload", false},
	"community.issue":   {"community", "yaji:feedback", "yaji_create_issue", "issue", "work_id version_id visibility", "workId versionContextId title body visibility idempotency_key", "basis payload", false},
	"community.comment": {"community", "yaji:feedback", "yaji_comment_issue", "comment", "work_id version_id visibility issue_id", "issueId body idempotency_key", "basis payload", false},
	"community.topic":   {"community", "yaji:feedback", "yaji_create_topic", "topic", "work_id version_id visibility", "workId workCard body idempotency_key", "basis payload", false},
	"community.reply":   {"community", "yaji:feedback", "yaji_reply_to_topic", "reply", "work_id version_id visibility topic_id", "topicId body idempotency_key", "basis payload", false},
	"publish.start":     {"publish", "yaji:publish", "yaji_start_task", "publish", "work_id version_id", "workId versionId goal idempotency_key", "basis payload expectedSnapshot", false},
	"publish.advance":   {"publish", "yaji:publish", "yaji_advance_task", "publish", "work_id version_id task_id operation_id?", "taskId revision action expectedSnapshot idempotency_key", "basis payload expectedSnapshot", true},
	"publish.finish":    {"publish", "yaji:publish", "yaji_advance_task", "finish", "work_id version_id task_id", "taskId revision action idempotency_key", "basis payload", true},
	"publish.cancel":    {"publish", "yaji:publish", "yaji_advance_task", "cancel", "work_id version_id task_id", "taskId revision action idempotency_key", "basis payload", true},
	"share.start":       {"share", "yaji:publish", "yaji_start_task", "share", "work_id version_id", "workId versionId goal idempotency_key", "basis payload expectedSnapshot", false},
	"share.advance":     {"share", "yaji:publish", "yaji_advance_task", "share", "work_id version_id task_id operation_id?", "taskId revision action expectedSnapshot idempotency_key", "basis payload expectedSnapshot", true},
	"share.finish":      {"share", "yaji:publish", "yaji_advance_task", "finish", "work_id version_id task_id", "taskId revision action idempotency_key", "basis payload", true},
	"share.cancel":      {"share", "yaji:publish", "yaji_advance_task", "cancel", "work_id version_id task_id", "taskId revision action idempotency_key", "basis payload", true},
}

// Object fields are case-sensitive. Validate the original representation before
// unmarshalling, including duplicate keys, unpaired surrogates and unsafe numbers.
type Doc = map[string]any

func ParseDoc(raw []byte) (Doc, error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, Denied
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m Doc
	if d.Decode(&m) != nil || m == nil || !validJSON(m, 0) {
		return nil, Denied
	}
	return m, nil
}
func validJSON(v any, depth int) bool {
	if depth > 40 {
		return false
	}
	switch x := v.(type) {
	case Doc:
		for k, y := range x {
			if !validJSON(y, depth+1) || strings.ContainsRune(k, 0) {
				return false
			}
		}
	case []any:
		for _, y := range x {
			if !validJSON(y, depth+1) {
				return false
			}
		}
	case json.Number:
		n, e := x.Int64()
		return e == nil && n >= 0 && n <= MaxInteger && x.String() != "-0"
	case string:
		return !strings.ContainsRune(x, 0)
	case bool:
	default:
		return false
	}
	return true
}
func Hash(x any) string {
	b, e := json.Marshal(x)
	v := jsontext.Value(b)
	if e != nil || v.Canonicalize() != nil {
		return ""
	}
	s := sha256.Sum256(v)
	return hex.EncodeToString(s[:])
}
func String(d Doc, k string) string { x, _ := d[k].(string); return x }
func Nested(d Doc, k string) Doc    { x, _ := d[k].(Doc); return x }
func Int(d Doc, k string) int64 {
	switch v := d[k].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, _ := strconv.ParseInt(v.String(), 10, 64)
		return n
	}
	return 0
}
func Only(d Doc, keys string) Doc {
	out := Doc{}
	for _, k := range strings.Fields(keys) {
		if x, ok := d[k]; ok {
			out[k] = x
		}
	}
	return out
}
func Exact(d Doc, keys string) bool {
	if d == nil {
		return false
	}
	n := 0
	for _, key := range strings.Fields(keys) {
		k := strings.TrimSuffix(key, "?")
		if _, ok := d[k]; ok {
			n++
		} else if k == key {
			return false
		}
	}
	return n == len(d)
}

var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")
var idPattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")
var prefixes = map[string]string{"work_id": "wk_", "version_id": "ver_", "operation_id": "op_", "task_id": "task_", "issue_id": "iss_", "topic_id": "top_", "approval_id": "apr_", "comment_id": "cmt_", "reply_id": "trp_"}

func ValidID(k, v string) bool {
	p := prefixes[k]
	return p != "" && strings.HasPrefix(v, p) && len(v) > len(p) && idPattern.MatchString(v)
}
func ValidSelection(d Doc, first bool) bool {
	op := String(d, "operation")
	o, ok := Operations[op]
	t := Nested(d, "target")
	if !ok || !Exact(t, o.Target) || !jtiPattern.MatchString(String(d, "decision_id")) || o.Revision != (d["revision"] != nil) || o.Revision && !positive(Int(d, "revision")) {
		return false
	}
	for k := range t {
		v := String(t, k)
		switch k {
		case "intent":
			if !digestPattern.MatchString(v) {
				return false
			}
		case "visibility":
			if v != "public" && (v != "internal" || op == "community.topic" || op == "community.reply") {
				return false
			}
		case "operation_id":
			if first || o.Revision && Int(d, "revision") != 1 || !ValidID(k, v) {
				return false
			}
		default:
			if !ValidID(k, v) {
				return false
			}
		}
	}
	return true
}
func BusinessKey(decision, op string) string { return "m4-" + Hash([]string{decision, op}) }
func ValidConstraints(d Doc) bool {
	if !Exact(d, "operation target decision_id snapshot idempotency_key revision?") || !ValidSelection(d, false) {
		return false
	}
	op := String(d, "operation")
	s := Nested(d, "snapshot")
	if !Exact(s, Operations[op].Snapshot) || d["idempotency_key"] != BusinessKey(String(d, "decision_id"), op) {
		return false
	}
	for k := range s {
		if !digestPattern.MatchString(String(s, k)) {
			return false
		}
	}
	return true
}
func First(d Doc) Doc {
	a := Only(d, "operation target revision")
	t := maps.Clone(Nested(d, "target"))
	a["target"] = t
	if t["operation_id"] != nil {
		delete(a, "revision")
		delete(t, "operation_id")
		if d["operation"] == "draft.version" {
			a["operation"] = "draft.create"
			delete(t, "work_id")
		} else {
			a["operation"] = Operations[String(d, "operation")].Family + ".start"
			delete(t, "task_id")
		}
	}
	return a
}
