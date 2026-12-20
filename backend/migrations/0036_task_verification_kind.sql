-- Null preserves the original repair gate, including inserts by older servers.
-- Other goals never require evidence. No version evidence is reclassified.
alter table agent_tasks add column minimum_verification_kind text
    check (minimum_verification_kind is null or (goal='repair'
        and minimum_verification_kind in ('file_check','isolated_run','real_environment')));
