-- A work like and a version acknowledgement have different meanings. Do not
-- convert acknowledgements into likes or public endorsements.
update creator_exhibitions
set displayed = array_remove(array_remove(displayed, 'thanked'), 'thanks_100'),
    revision = revision + 1
where displayed && array['thanked', 'thanks_100'];

drop table version_thanks;
