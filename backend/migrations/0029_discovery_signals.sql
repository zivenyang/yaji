-- The primary key serves per-version counts. Discovery reads one user's active thanks.
create index version_thanks_user_version_idx on version_thanks (user_id,version_id);
