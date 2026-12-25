package platform

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestM4Frozen(t *testing.T) {
	for name, expected := range map[string]string{"m4.json": "e6d5cac63f083a10a622a5698260852205984144a012e8475dd045b968e9995c", "m4-direct.json": "0c8d1d939901ad2b3cee2199ae4f9b8745c5e6e3384a69ee6319303b7d32526c"} {
		raw, e := os.ReadFile("testdata/m4/" + name)
		if e != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != expected {
			t.Fatal(name)
		}
		var d Doc
		if json.Unmarshal(raw, &d) != nil {
			t.Fatal(name)
		}
		rr := Nested(d, "review-receipt")
		if Hash(rr["request"]) != Nested(rr, "response")["request_hash"] {
			t.Fatal("receipt digest")
		}
		if name == "m4-direct.json" {
			continue
		}
		count := 0
		for op, val := range Nested(d, "operations") {
			v := val.(Doc)
			o, ok := Operations[op]
			if ok != (v["status"] == "supported") {
				t.Fatal(op)
			}
			if !ok {
				continue
			}
			count++
			if o.Tool != v["tool"] || o.Family != v["family"] || o.Scope != v["scope"] || o.Action != v["action"] || o.Revision != v["revision"] || Hash(strings.Fields(o.Target)) != Hash(v["target"]) || Hash(strings.Fields(o.Snapshot)) != Hash(v["snapshot"]) || Hash(strings.Fields(o.Arguments)) != Hash(v["arguments"]) {
				t.Fatal(op)
			}
		}
		if len(Operations) != count {
			t.Fatal("unexpected capability")
		}
		for _, x := range d["flows"].([]any) {
			flow := x.(Doc)
			for _, step := range flow["steps"].([]any) {
				b, _ := json.Marshal(step)
				parsed, e := ParseDoc(b)
				c := Nested(parsed, "constraints")
				s := Nested(c, "snapshot")
				if e != nil || !ValidConstraints(c) || Hash(flow["basis"]) != s["basis"] || Hash(flow["payload"]) != s["payload"] {
					t.Fatal(flow["name"])
				}
			}
		}
	}
}
func TestM4Closed(t *testing.T) {
	for _, x := range []string{`{"a":1,"a":1}`, `{"x":{"a":1,"a":2}}`, `{"x":null}`, `{"x":1.0}`, `{"x":-0}`, `{"x":2e1}`, `{"x":9007199254740992}`, `{"a":"\ud800"}`} {
		if _, e := ParseDoc([]byte(x)); e == nil {
			t.Fatal(x)
		}
	}
}
