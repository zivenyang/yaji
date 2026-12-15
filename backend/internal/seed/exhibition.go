package seed

import (
	"context"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
)

// Only initialize exhibits alongside their new samples. Re-seeding must not
// restore a removed selection or override an author's privacy choices.
func seedExhibitions(ctx context.Context, store *db.Store, users map[string]model.User, created map[string]bool) error {
	for _, p := range []struct{ user, work, version, bio, avatar, banner string }{
		{"linjian", "citywalk", "v1.0.0", "把日常的小麻烦变成趁手的工具，也写一些散步时想到的事。", "jade", "pine"},
		{"mingjing", "ridge", "v1.3.0", "画山，做小报，记录窗外一闪而过的颜色。", "apricot", "dusk"},
		{"suran", "riversounds", "v1.0.0", "收集城市的声音，偶尔去海边。", "indigo", "tide"},
		{"hezhi", "mountainprint", "v1.0.0", "纸张、色彩和能装进口袋的小型展览。", "rose", "night"},
	} {
		w := ids.Stable("wk", p.work)
		if !created[w] {
			continue
		}
		if _, err := store.Exec(ctx, `insert into creator_exhibitions(user_id,bio,avatar,banner,displayed) values($1,$2,$3,$4,'{published,inspired}') on conflict do nothing`, users[p.user].ID, p.bio, p.avatar, p.banner); err != nil {
			return err
		}
		if _, err := store.Exec(ctx, `insert into gallery_picks(author_id,version_id) values($1,$2) on conflict do nothing`, users[p.user].ID, seedVersionID(w, p.version)); err != nil {
			return err
		}
	}
	for _, c := range []struct{ work, version, source, srcVersion, note string }{
		{"nightline", "v1.0.0", "citywalk", "v1.0.0", "原来散步也可以在一辆电车上。最喜欢车窗里映着的那三盏灯。"},
		{"tinyshow", "v1.0.0", "weeklynotes", "v1.2.0", "把周报写成布展手记，连纸张的触感都保留下来了。"},
		{"ridge", "v1.3.0", "", "", "试着把时间慢慢拨到黄昏，远山会变成温柔的剪影。"},
		{"autumnletter", "v1.0.0", "", "", "读完想去楼下捡一片叶子，寄给很久没见的朋友。"},
	} {
		w := ids.Stable("wk", c.work)
		if !created[w] {
			continue
		}
		var source any
		if c.source != "" {
			source = seedVersionID(ids.Stable("wk", c.source), c.srcVersion)
		}
		if _, err := store.Exec(ctx, `insert into creator_curations(curator_id,work_id,version_id,source_version_id,note) values($1,$2,$3,$4,$5) on conflict do nothing`, users["linjian"].ID, w, seedVersionID(w, c.version), source, c.note); err != nil {
			return err
		}
	}
	return nil
}
