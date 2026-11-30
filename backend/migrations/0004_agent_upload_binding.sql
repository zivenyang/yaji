-- Agent upload IDs are locators, not bearer capabilities. A PUT must use the
-- same owner and still-active OAuth authorization for the task issuer.
alter table uploads add column access_token_id text references oauth_tokens(id) on delete cascade;
