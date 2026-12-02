-- P4 迁移演练：P2/P3 存量 fixture（0001→0015 后写入；由 migration-drill.sh 生成）。
insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values
  ('usr_p4_owner','p4owner','P4 Owner','x','member','active','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z'),
  ('usr_p4_reporter','p4reporter','P4 Reporter','x','member','active','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z');
insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_enabled,issues_visibility,created_at,updated_at) values
  ('wk_p4_pub','usr_p4_owner','P4 公开作品','doc','p4-public','','public',false,false,'{}','','','',1,true,true,'public','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z'),
  ('wk_p4_priv','usr_p4_owner','P4 私有作品','doc','p4-private','','private',false,false,'{}','','','',1,false,true,'internal','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z');
insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,dist_sha256,manifest_sha256) values
  ('ver_p4_pub','wk_p4_pub','1.0.0','','published','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','passed','upload','本地上传','[]'::jsonb,'2026-11-20T08:00:00Z',null,null),
  ('ver_p4_priv','wk_p4_priv','1.0.0','','published','sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','passed','upload','本地上传','[]'::jsonb,'2026-11-20T08:00:00Z',null,null);
insert into issues(id,work_id,number,author_id,title,body,state,state_reason,visibility,fixed_version_id,closed_at,created_at,updated_at) values
  ('iss_p4_fixture','wk_p4_pub',1,'usr_p4_owner','P4 Issue','正文','closed','completed','public','ver_p4_pub','2026-11-21T09:30:00Z','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z');
insert into issue_comments(id,issue_id,author_id,body,created_at,deleted_at) values
  ('cmt_p4_fixture','iss_p4_fixture','usr_p4_reporter','评论','2026-11-20T08:00:00Z',null);
insert into reports(id,work_id,version_id,reporter_id,category,detail,status,internal_reason,created_at,updated_at) values
  ('rpt_p4_fixture','wk_p4_pub','ver_p4_pub','usr_p4_reporter','other','举报详情','open','内部理由','2026-11-20T08:00:00Z','2026-11-21T09:30:00Z');
insert into notifications(id,user_id,type,work_id,issue_id,payload,dedupe_key,read_at,created_at) values
  ('ntf_p4_fixture','usr_p4_owner','issue_opened','wk_p4_pub','iss_p4_fixture','{"title":"P4 Issue"}','p4-fixture',null,'2026-11-20T08:00:00Z');
insert into audit(id,operation_id,actor_type,action,target_type,target_id,result,meta,created_at) values
  ('aud_p4_fixture','op_p4_fixture','system','test.migration_fixture','work','wk_p4_pub','success','{}'::jsonb,'2026-11-20T08:00:00Z');
insert into download_tickets(id,token_hash,work_id,version_id,user_id,expires_at,created_at,issued_visibility) values
  ('dl_p4_fixture','tok_dl_p4_fixture','wk_p4_pub','ver_p4_pub',null,'2026-12-31T00:00:00Z','2026-11-20T08:00:00Z','public');
insert into preview_tickets(id,token_hash,work_id,version_id,user_id,expires_at,created_at,issued_visibility) values
  ('pv_p4_fixture','tok_pv_p4_fixture','wk_p4_pub','ver_p4_pub',null,'2026-12-31T00:00:00Z','2026-11-20T08:00:00Z','public');
insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at) values
  ('up_p4_fixture','usr_p4_owner','p4.bin',4,'sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc','pending','tok_up_p4_fixture','tmp/uploads/up_p4_fixture/package','2026-12-31T00:00:00Z','2026-11-20T08:00:00Z');
insert into analytics_events(id,work_id,version_id,event_type,visitor_key,actor_id,source,occurred_at) values
  ('evt_p4_view','wk_p4_pub','ver_p4_pub','work.view','visitor-p4',null,'feed','2026-11-20T08:00:00Z'),
  ('evt_p4_install','wk_p4_pub','ver_p4_pub','version.install','visitor-p4',null,'download','2026-11-20T08:00:00Z');
insert into analytics_seen(visitor_key,work_id,event_type,version_id,bucket_key,bucket_date) values
  ('visitor-p4','wk_p4_pub','work.view','ver_p4_pub','2026-11-20T08:00','2026-11-20');
insert into work_stats_daily(work_id,day,views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments) values
  ('wk_p4_pub','2026-11-20',10,4,2,3,3,1,5,2,1,2);
insert into work_version_stats_daily(work_id,version_id,day,views,installs,installers) values
  ('wk_p4_pub','ver_p4_pub','2026-11-20',10,3,3);
insert into work_stats_baseline(work_id,views,installs,captured_at) values
  ('wk_p4_pub',7,2,'2026-11-20T08:00:00Z') on conflict (work_id) do nothing;
insert into analytics_job_state(job,status,last_aggregated_day,last_run_at,last_success_at,last_error,detail) values
  ('aggregate','ok','2026-11-20','2026-11-20T08:00:00Z','2026-11-20T08:00:00Z','','{"startedAt":"2026-11-20T08:00:00Z"}')
on conflict (job) do update set status='ok', last_aggregated_day=excluded.last_aggregated_day, last_success_at=excluded.last_success_at;
