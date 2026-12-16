package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

type presentation struct {
	Bio       string   `db:"bio" json:"bio"`
	Avatar    string   `db:"avatar" json:"avatar"`
	Banner    string   `db:"banner" json:"banner"`
	Displayed []string `db:"displayed" json:"displayed"`
	Revision  int64    `db:"revision" json:"revision"`
}

func (s *Server) presentation(ctx context.Context, user string) (presentation, error) {
	data, err := db.One[presentation](ctx, s.Store, `select bio,avatar,banner,displayed,revision from creator_exhibitions where user_id=$1`, user)
	if errors.Is(err, db.ErrNotFound) {
		return presentation{Avatar: "jade", Banner: "pine", Displayed: []string{}}, nil
	}
	if err != nil {
		return presentation{}, err
	}
	return *data, nil
}

func (s *Server) handleCreatorArt(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	slot := r.PathValue("slot")
	if slot != "avatar" && slot != "banner" {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	var photo []byte
	err := s.Store.QueryRow(r.Context(), `select case when $2='avatar' then e.avatar_image else e.banner_image end
        from creator_exhibitions e join users u on u.id=e.user_id where u.status='active' and u.id=$1`, r.PathValue("userId"), slot).Scan(&photo)
	if err != nil || len(photo) == 0 {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(photo)
}

// The browser crops a local photo before sending it. Bound dimensions before
// decoding and re-encode just the pixels so files never retain EXIF or metadata.
func (s *Server) creatorImage(input *string, avatar bool) (*string, []byte, error) {
	if input == nil {
		return nil, nil, nil
	}
	presets := []string{"pine", "tide", "dusk", "night"}
	width, height := 1600, 560
	if avatar {
		presets = []string{"jade", "apricot", "indigo", "rose"}
		width, height = 400, 400
	}
	if slices.Contains(presets, *input) {
		return input, nil, nil
	}
	invalid := s.invalid("请选择预设样式或合适尺寸的 JPEG 图片")
	encoded, ok := strings.CutPrefix(*input, "data:image/jpeg;base64,")
	if !ok || len(encoded) > 750000 {
		return nil, nil, invalid
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, nil, invalid
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > width || cfg.Height > height || cfg.Width < 64 || cfg.Height < 64 {
		return nil, nil, invalid
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, invalid
	}
	var out bytes.Buffer
	if err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, nil, invalid
	}
	custom := "custom"
	return &custom, out.Bytes(), nil
}

type exhibitionPatch struct {
	Bio       *string   `json:"bio"`
	Avatar    *string   `json:"avatar"`
	Banner    *string   `json:"banner"`
	Displayed *[]string `json:"displayed"`
}

func (s *Server) handleEditExhibition(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var patch exhibitionPatch
	if err = httpx.DecodeJSON(r, &patch); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if patch.Bio == nil && patch.Avatar == nil && patch.Banner == nil && patch.Displayed == nil {
		httpx.WriteError(w, r, s.invalid("没有要更新的展示信息"))
		return
	}
	if patch.Bio != nil {
		*patch.Bio = strings.TrimSpace(*patch.Bio)
		if utf8.RuneCountInString(*patch.Bio) > 120 || strings.ContainsRune(*patch.Bio, 0) {
			httpx.WriteError(w, r, s.invalid("个人简介最多 120 字"))
			return
		}
	}
	avatar, portrait, err := s.creatorImage(patch.Avatar, true)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	banner, landscape, err := s.creatorImage(patch.Banner, false)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if patch.Displayed != nil {
		data, err := s.exhibition(r.Context(), actor.ID(), true)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		for i, id := range *patch.Displayed {
			if !slices.Contains(data.Milestones, id) || slices.Contains((*patch.Displayed)[:i], id) {
				httpx.WriteError(w, r, s.invalid("只能展示已达成且不重复的里程碑"))
				return
			}
		}
	}
	_, err = s.Store.Exec(r.Context(), `insert into creator_exhibitions as e (user_id,bio,avatar,banner,avatar_image,banner_image,displayed)
        values ($1,coalesce($2,''),coalesce($3,'jade'),coalesce($4,'pine'),$5,$6,coalesce($7::text[],'{}'))
        on conflict(user_id) do update set bio=coalesce($2,e.bio),avatar=coalesce($3,e.avatar),banner=coalesce($4,e.banner),
        avatar_image=case when $3 is null then e.avatar_image else excluded.avatar_image end,
        banner_image=case when $4 is null then e.banner_image else excluded.banner_image end,
        displayed=coalesce($7,e.displayed),revision=e.revision+1`, actor.ID(), patch.Bio, avatar, banner, portrait, landscape, patch.Displayed)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	s.audit(r, "exhibition.edit", "user", actor.ID(), "success", "", nil)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"updated": true})
}
