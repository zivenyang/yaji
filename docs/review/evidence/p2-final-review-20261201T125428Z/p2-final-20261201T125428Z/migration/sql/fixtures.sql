-- P2 迁移演练：P1 库旧 feedback(report) fixture；由 p2-migration-drill.sh 生成。
insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values
  ('usr_p2_owner','p2owner','P2 Owner','x','member','active','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z'),
  ('usr_p2_reporter','p2reporter','P2 Reporter','x','member','active','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z');
insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_enabled,issues_visibility,created_at,updated_at) values
  ('wk_p2_pub','usr_p2_owner','P2 公开作品','doc','p2-public','','public',false,false,'{}','','','',1,true,true,'public','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z'),
  ('wk_p2_priv','usr_p2_owner','P2 私有作品','doc','p2-private','','private',false,false,'{}','','','',1,false,true,'internal','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z');
insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at) values
  ('ver_p2_pub','wk_p2_pub','1.0.0','','published','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','passed','upload','本地上传','[]'::jsonb,'2026-11-20T08:00:00Z'),
  ('ver_p2_priv','wk_p2_priv','1.0.0','','published','sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','passed','upload','本地上传','[]'::jsonb,'2026-11-20T08:00:00Z');
insert into feedback(id,work_id,version_id,kind,reporter_id,title,expected,actual,environment,status,internal_reason,created_at,updated_at) values
  ('fb_p2_open','wk_p2_pub','ver_p2_pub','report','usr_p2_reporter','举报标题-待处理','预期A','实际A','环境A','open','内部理由-待处理','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z'),
  ('fb_p2_tracking','wk_p2_pub','ver_p2_pub','report','usr_p2_reporter','举报标题-处理中','','','','tracking','内部理由-处理中','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z'),
  ('fb_p2_resolved','wk_p2_pub','ver_p2_pub','report','usr_p2_reporter','举报标题-已解决','预期C','实际C','环境C','resolved','内部理由-已解决','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z'),
  ('fb_p2_dismissed','wk_p2_priv','ver_p2_priv','report','usr_p2_reporter','举报标题-已驳回','','','','dismissed','内部理由-已驳回','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z');
