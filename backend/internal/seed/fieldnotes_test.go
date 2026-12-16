package seed

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"yaji/internal/creation"
	"yaji/internal/model"
)

func TestFieldNotesAreConsistent(t *testing.T) {
	authors := map[string]model.User{}
	for _, name := range []string{"linjian", "suran", "chenlu", "hezhi", "mingjing"} {
		authors[name] = model.User{ID: "usr_" + name}
	}
	now := time.Now()
	covers := map[string]bool{}
	for _, cover := range [][]byte{botanicalCover, inksCover, soundCover, journalCover, labelCover, letterCover} {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(cover))
		if err != nil || cfg.Width < 800 || cfg.Height < 430 {
			t.Fatal(cfg, err)
		}
		covers["upload:"+sha256Hex(cover)] = true
	}
	kinds := map[string]seedWork{}
	versions := map[string]bool{}
	for _, work := range fieldNotes(authors, now) {
		if strings.HasPrefix(work.Cover, "upload:") && !covers[work.Cover] {
			t.Fatal("unavailable cover", work.Title)
		}
		for _, prior := range kinds {
			if work.Cover == prior.Cover {
				t.Fatal("repeated cover", work.Title)
			}
		}
		kinds[work.Kind] = work
		version := work.Versions[0]
		if version.PublishedAt.After(now) || work.Owner == "" || work.Visibility != "public" {
			t.Fatal(work.Title)
		}
		raw, err := json.Marshal(version.Creation)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := creation.Parse(raw); err != nil {
			t.Fatal(work.Title, err)
		}
		for _, ref := range version.Creation.Relations {
			if !versions[ref.VersionID] {
				t.Fatalf("%s: missing source %s", work.Title, ref.VersionID)
			}
		}
		versions[seedVersionID(work.ID, version.Semver)] = true
	}
	if len(kinds) != 7 {
		t.Fatal("missing work type")
	}
	skill := kinds["skill"].Versions[0]
	for _, term := range []string{"名称", "地点", "记录", "待确认"} {
		if !strings.Contains(string(skill.Files[1].Data), term) || !strings.Contains(skill.Creation.Showcase.Examples[0].After, term) {
			t.Fatal(term)
		}
	}
	for i, sample := range kinds["plugin"].Versions[0].Creation.Showcase.Examples {
		rows, err := csv.NewReader(strings.NewReader(string(kinds["bundle"].Versions[0].Files[i].Data))).ReadAll()
		if err != nil || len(rows) != 6 {
			t.Fatal(err, rows)
		}
		for _, row := range rows[1:] {
			if !strings.Contains(sample.After, strings.ToUpper(row[1])) || !strings.Contains(string(botanical), row[1]) {
				t.Fatal(row)
			}
		}
	}
}

func TestSummerLetterCredits(t *testing.T) {
	users := map[string]model.User{"chenlu": {ID: "usr_chenlu"}}
	now := time.Now()
	letter := summerLetter(users, now)
	v := letter.Versions[0]
	refs := v.Creation.Relations
	if len(refs) != 2 || refs[0].Kind != creation.InspiredBy || refs[1].Kind != creation.CreatedWith || v.PublishedAt.After(now) {
		t.Fatal(refs)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(firefliesCover)); err != nil {
		t.Fatal(err)
	}
	for _, source := range fieldNotes(users, now) {
		sv := source.Versions[0]
		if seedVersionID(source.ID, sv.Semver) != refs[1].VersionID {
			continue
		}
		for _, color := range []string{"#ffbf23", "#ff7052", "#5289ac", "#071a46", "#203980"} {
			if !strings.Contains(strings.ToLower(sv.Creation.Showcase.Examples[1].After), color) || !bytes.Contains(v.Files[0].Data, []byte(color)) {
				t.Fatal(color)
			}
		}
		return
	}
	t.Fatal("missing palette")
}
