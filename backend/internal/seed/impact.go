package seed

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/notifications"
)

// These are ordinary demo publications with a pinned attribution. The impact
// page always reads the same database facts for demo and non-demo accounts.
func impactWorks(users map[string]model.User, now time.Time) []seedWork {
	type story struct {
		key, author, title, cover, source, version, relation, intro, body string
		days                                                              int
		tags                                                              []string
	}
	stories := []story{
		{"mountainprint", "hezhi", "暮色山岚 · 三色印样", "spectrum", "ridge", "v1.3.0", creation.DerivedFrom,
			"把山脊线里的黄昏拆成三张套色版。",
			`## 第一版 · 天空

把纸面最亮的一小块留给太阳，薄薄铺一层杏色。

## 第二版 · 山谷

用灰紫印远山，往下错开半毫米，让山尖露出一道暖光。

## 第三版 · 前景

最后压上墨蓝。等纸干了，折成一张可以寄出的山景卡。`, 2, []string{"版画", "配色"}},
		{"riversounds", "suran", "听见河岸的二十分钟", "tide", "citywalk", "v1.0.0", creation.CreatedWith,
			"从码头走到旧船厂，记录沿河的三种声音。",
			`## 第 1 站，渡口的铃声

开船前，有两声清脆的铃响。在栏杆边站了五分钟，听见水拍在石阶上。

## 第 2 站，桥下的回声

沿河走八分钟。前面有人推着自行车，车轮碾过桥面的接缝，桥洞里又响了一次。

## 第 3 站，船厂的风

最后七分钟留给旧船厂。风从铁门的缝隙里钻过去，吹出了短短的口哨声。`, 1, []string{"声音", "城市"}},
		{"tinyshow", "hezhi", "口袋展览 · 布展周记", "notes", "weeklynotes", "v1.2.0", creation.CreatedWith,
			"一周的展签、纸样和灯光测试，整理成一张布展清单。",
			`## 这一周

12 张手绘地图已上墙。我们试了三种纸，最后选了吸光的棉纸。

## 负责人

小满负责展签校对，阿泽完成了第二轮灯光测试。

## 下周计划

周二试走参观路线，周四请第一批读者入场。

## 还要确认

西侧展墙下午有反光，遮光帘交期待确认。`, 5, []string{"展览", "周报"}},
		{"nightline", "mingjing", "末班电车观察札记", "city", "citywalk", "v1.0.0", creation.DerivedFrom,
			"把一段街区观察路线改成末班电车的窗边笔记。",
			`## 窗外经过的三盏灯

**起点**　面包店的橙色招牌刚刚熄灭，门口还靠着送货的自行车。

**中途**　列车缓慢越过河面，桥下的灯光被水切成一格一格。

**终点**　站台上最后一盏灯还亮着。司机收起保温杯，向窗外挥了挥手。`, 9, []string{"夜晚", "城市"}},
	}
	works := make([]seedWork, 0, len(stories))
	for _, item := range stories {
		refs := []creation.Relation{{Kind: item.relation, VersionID: seedVersionID(ids.Stable("wk", item.source), item.version)}}
		if item.key == "tinyshow" {
			exhibition := 2 // 展览筹备
			refs[0].ExampleNumber = &exhibition
		}
		works = append(works, seedWork{
			ID: ids.Stable("wk", item.key), Owner: users[item.author].ID, OwnerName: item.author, Title: item.title, Slug: item.key,
			Kind: "doc", DocSubtype: "single", Summary: item.intro, Tags: item.tags, Cover: item.cover, Environment: "offline", Visibility: "public",
			Versions: []seedVersion{{Semver: "v1.0.0", Notes: "初版。", Filename: "index.md", Raw: []byte("# " + item.title + "\n\n" + item.body + "\n"),
				PublishedAt: now.AddDate(0, 0, -item.days), License: licenseUnspecified, LicenseSource: "default",
				Creation: creation.Declaration{Relations: refs},
			}},
		})
	}
	return works
}

// Only seed thank-yous when the sample itself was created. An author can
// remove them in the demo without having them reappear on the next startup.
func seedThanks(ctx context.Context, store *db.Store, users map[string]model.User, created map[string]bool, now time.Time) error {
	for _, t := range []struct {
		author, work, version string
		days                  int
	}{
		{"mingjing", "weeklynotes", "v1.2.0", 13}, {"hezhi", "weeklynotes", "v1.2.0", 4},
		{"suran", "citywalk", "v1.0.0", 1}, {"mingjing", "citywalk", "v1.0.0", 8},
		{"hezhi", "titlehelper", "v1.0.0", 2}, {"linjian", "designweekly", "v1.0.0", 3},
	} {
		id := ids.Stable("wk", t.work)
		if !created[id] {
			continue
		}
		_, err := store.Exec(ctx, `insert into version_thanks(user_id,version_id,created_at) values($1,$2,$3) on conflict do nothing`, users[t.author].ID, seedVersionID(id, t.version), now.AddDate(0, 0, -t.days))
		if err != nil {
			return err
		}
	}
	return nil
}

// Replay only freshly created sample publications, oldest first. Use the real
// audience and milestones, but retain each example's original date in the inbox.
func seedInbox(ctx context.Context, store *db.Store, created map[string]bool) error {
	var ids []string
	for id := range created {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	works, err := db.All[struct {
		ID          string    `db:"id"`
		PublishedAt time.Time `db:"published_at"`
	}](ctx, store, `select id,published_at from works where id=any($1) and visibility='public' and published_at is not null order by published_at,id`, ids)
	if err != nil {
		return err
	}
	return store.WithTx(ctx, func(tx pgx.Tx) error {
		for _, w := range works {
			if err := notifications.Announce(ctx, tx, w.ID, ""); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update notification_outbox set created_at=$2 where work_id=$1 and status='pending' and dedupe_key like 'publication:%'`, w.ID, w.PublishedAt); err != nil {
				return err
			}
		}
		return nil
	})
}
