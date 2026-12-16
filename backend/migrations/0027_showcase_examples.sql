-- Reshape existing version metadata in the migration transaction. File digests,
-- public pointers and the order of the author's existing example do not change.
alter table work_versions disable trigger work_versions_immutable_trg;
update work_versions
set profile = jsonb_set(profile, '{showcase}',
    ((profile->'showcase') - 'before' - 'after') ||
    jsonb_build_object('examples', jsonb_build_array(jsonb_build_object(
        'before', profile#>'{showcase,before}', 'after', profile#>'{showcase,after}'))))
where profile->'showcase' ?& array['before','after'];
alter table work_versions enable trigger work_versions_immutable_trg;
