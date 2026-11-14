-- psql -X -v ON_ERROR_STOP=1 -v app_role=multica_app -f grant.sql
-- Run as the migration owner on the isolated, successfully migrated copy.
BEGIN;
REVOKE ALL ON SCHEMA kun_d21_write FROM PUBLIC, :"app_role";
REVOKE ALL ON ALL TABLES IN SCHEMA kun_d21_write FROM PUBLIC, :"app_role";
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA kun_d21_write FROM PUBLIC, :"app_role";
GRANT USAGE ON SCHEMA kun_d21_write TO :"app_role";
GRANT EXECUTE ON FUNCTION kun_d21_write.allowed(uuid,text,uuid,uuid,boolean),
 kun_d21_write.historical(uuid,text,uuid) TO :"app_role";
COMMIT;
