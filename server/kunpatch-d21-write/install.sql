-- Run once by the migration owner, offline, AFTER D21 apply/verify and BEFORE
-- any application writes. No business rows change. Never run against a live DB.
BEGIN;
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=current_user AND rolsuper) THEN
  RAISE EXCEPTION 'D21_WRITE_MIGRATION_OWNER_REQUIRED';
 END IF;
 IF EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND backend_type='client backend') THEN
  RAISE EXCEPTION 'D21_WRITE_OFFLINE_REQUIRED';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM kun_d21.state WHERE step='complete') THEN
  RAISE EXCEPTION 'D21_WRITE_MIGRATION_INCOMPLETE';
 END IF;
 IF EXISTS (SELECT 1 FROM kun_d21.digest_diff('final')) THEN
  RAISE EXCEPTION 'D21_WRITE_BASELINE_CHANGED';
 END IF;
END $$;
CREATE SCHEMA kun_d21_write;
REVOKE ALL ON SCHEMA kun_d21_write FROM PUBLIC;
CREATE TABLE kun_d21_write.objects (
 kind text NOT NULL CHECK(kind IN ('issue','project')),
 id uuid NOT NULL,
 workspace_id uuid NOT NULL,
 PRIMARY KEY(kind,id)
);
CREATE TABLE kun_d21_write.grants (
 kind text NOT NULL,
 id uuid NOT NULL,
 user_id uuid NOT NULL,
 manage boolean NOT NULL,
 PRIMARY KEY(kind,id,user_id)
);
-- Snapshot the old visibility model, not the widened live visibility.
INSERT INTO kun_d21_write.objects
 SELECT 'issue',id,workspace_id FROM public.issue
 UNION ALL SELECT 'project',id,workspace_id FROM public.project;
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM kun_d21_write.objects o LEFT JOIN kun_d21.visibility_before v ON v.tbl=o.kind AND v.id=o.id WHERE v.id IS NULL OR v.visibility NOT IN ('private','project','workspace')) THEN
  RAISE EXCEPTION 'D21_WRITE_HISTORY_MISSING';
 END IF;
END $$;
CREATE TEMP VIEW old_project_access AS
 SELECT m.workspace_id,m.user_id,p.id AS project_id
 FROM public.member m JOIN public.project p ON p.workspace_id=m.workspace_id
 WHERE m.role='owner'
 OR (p.lead_type='member' AND p.lead_id=m.user_id)
 OR EXISTS (SELECT 1 FROM public.project_member pm WHERE pm.project_id=p.id AND pm.workspace_id=m.workspace_id AND pm.user_id=m.user_id);
CREATE TEMP VIEW old_module_access AS
 SELECT m.workspace_id,m.user_id,k.module
 FROM public.member m CROSS JOIN (VALUES('issues'),('projects')) k(module)
 LEFT JOIN public.workspace_module_visibility v ON v.workspace_id=m.workspace_id AND v.module=k.module
 WHERE m.role IN ('owner','admin') OR coalesce(v.visibility,'workspace')='workspace'
 OR (v.visibility='project' AND EXISTS (SELECT 1 FROM old_project_access a WHERE a.workspace_id=m.workspace_id AND a.user_id=m.user_id AND a.project_id=v.project_id));
INSERT INTO kun_d21_write.grants
 SELECT 'issue',i.id,m.user_id,m.role IN ('owner','admin')
 FROM public.issue i
 JOIN kun_d21.visibility_before v ON v.tbl='issue' AND v.id=i.id
 JOIN public.member m ON m.workspace_id=i.workspace_id AND m.role IN ('owner','admin','member')
 JOIN old_module_access ma ON ma.workspace_id=m.workspace_id AND ma.user_id=m.user_id AND ma.module='issues'
 WHERE m.role='owner' OR v.visibility='workspace'
 OR (i.creator_type='member' AND i.creator_id=m.user_id)
 OR (i.assignee_type='member' AND i.assignee_id=m.user_id)
 OR EXISTS (SELECT 1 FROM public.agent a WHERE a.workspace_id=m.workspace_id AND a.owner_id=m.user_id AND ((i.creator_type='agent' AND a.id=i.creator_id) OR (i.assignee_type='agent' AND a.id=i.assignee_id)))
 OR (v.visibility='project' AND (
  EXISTS (SELECT 1 FROM old_project_access a WHERE a.workspace_id=m.workspace_id AND a.user_id=m.user_id AND a.project_id=i.project_id)
  OR EXISTS (SELECT 1 FROM public.resource_share s WHERE s.workspace_id=m.workspace_id AND s.resource_type='issue' AND s.resource_id=i.id::text AND s.member_id=m.user_id)));
INSERT INTO kun_d21_write.grants
 SELECT 'project',p.id,m.user_id,coalesce(m.role IN ('owner','admin') OR (p.lead_type='member' AND p.lead_id=m.user_id),false)
 FROM public.project p
 JOIN kun_d21.visibility_before v ON v.tbl='project' AND v.id=p.id
 JOIN public.member m ON m.workspace_id=p.workspace_id AND m.role IN ('owner','admin','member')
 JOIN old_module_access ma ON ma.workspace_id=m.workspace_id AND ma.user_id=m.user_id AND ma.module='projects'
 WHERE m.role='owner' OR v.visibility='workspace' OR p.created_by=m.user_id
 OR EXISTS (SELECT 1 FROM public.agent a WHERE a.workspace_id=m.workspace_id AND a.owner_id=m.user_id AND p.lead_type='agent' AND a.id=p.lead_id)
 OR (v.visibility='project' AND EXISTS (SELECT 1 FROM old_project_access a WHERE a.workspace_id=m.workspace_id AND a.user_id=m.user_id AND a.project_id=p.id));
DROP VIEW old_module_access;
DROP VIEW old_project_access;
-- This is a capability lookup, never a table-returning API. The authenticated
-- server supplies the user id; clients cannot query PostgreSQL directly.
CREATE FUNCTION kun_d21_write.allowed(ws uuid, resource_kind text, resource_id uuid, actor uuid, management boolean DEFAULT false)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT resource_kind IN ('issue','project')
 AND EXISTS (SELECT 1 FROM public.member m WHERE m.workspace_id=ws AND m.user_id=actor AND m.role IN ('owner','admin','member'))
 AND (
  (NOT EXISTS (SELECT 1 FROM kun_d21_write.objects o WHERE o.kind=resource_kind AND o.id=resource_id)
   AND NOT EXISTS (SELECT 1 FROM kun_d21.visibility_before v WHERE v.tbl=resource_kind AND v.id=resource_id))
  OR EXISTS (SELECT 1 FROM kun_d21_write.objects o JOIN kun_d21_write.grants g USING(kind,id)
    WHERE o.kind=resource_kind AND o.id=resource_id AND o.workspace_id=ws AND g.user_id=actor AND (NOT management OR g.manage))
 );
$$;
CREATE FUNCTION kun_d21_write.historical(ws uuid, resource_kind text, resource_id uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 -- The retained migration ledger prevents a lost object row from looking new.
 SELECT EXISTS(SELECT 1 FROM kun_d21_write.objects WHERE kind=resource_kind AND id=resource_id AND workspace_id=ws)
 OR EXISTS(SELECT 1 FROM kun_d21.visibility_before WHERE tbl=resource_kind AND id=resource_id);
$$;
REVOKE ALL ON ALL TABLES IN SCHEMA kun_d21_write FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA kun_d21_write FROM PUBLIC;
COMMIT;
