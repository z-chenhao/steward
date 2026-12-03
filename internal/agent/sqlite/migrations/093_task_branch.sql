-- A branch stores only its origin and the accepted excerpt bound. The original
-- delivery keeps ownership of its text and all attached resources.
CREATE TABLE task_branch (
 task_id TEXT PRIMARY KEY REFERENCES task(task_id),
 source_task_id TEXT NOT NULL REFERENCES task(task_id),
 source_message_id TEXT NOT NULL REFERENCES conversation_intent(message_id),
 request_key TEXT NOT NULL UNIQUE,
 graph_revision TEXT NOT NULL,
 revoked_at INTEGER,
 seed_bytes INTEGER NOT NULL CHECK(seed_bytes BETWEEN 1 AND 8192),
 CHECK(task_id<>source_task_id)
) STRICT;
CREATE TRIGGER task_branch_identity BEFORE UPDATE ON task_branch
WHEN NEW.task_id<>OLD.task_id OR NEW.source_task_id<>OLD.source_task_id OR NEW.source_message_id<>OLD.source_message_id
 OR NEW.request_key<>OLD.request_key OR NEW.graph_revision<>OLD.graph_revision OR NEW.seed_bytes<>OLD.seed_bytes
 OR OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
BEGIN SELECT RAISE(ABORT,'immutable Task branch identity'); END;
CREATE TABLE task_branch_input (
 task_id TEXT NOT NULL REFERENCES task_branch(task_id),
 request_key TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 PRIMARY KEY(task_id,request_key)
) STRICT;

-- The Task timeline can contain related Main replies and pending messages.
-- Branching admits only unambiguous delivered text with current authority.
CREATE VIEW task_branch_delivery AS
SELECT t.task_id,t.task_ref,t.agent_id,t.conversation_id,c.message_id,c.sequence,c.message_json
FROM task t
JOIN task_update u USING(task_id)
JOIN main_inbox i ON i.event_id=u.event_id AND i.agent_id=t.agent_id
JOIN main_reply m ON m.run_id=i.run_id
JOIN run r ON r.run_id=m.run_id AND r.agent_id=t.agent_id AND r.conversation_id=t.conversation_id
JOIN conversation_intent c ON c.message_id=m.message_id AND c.flushed=1
JOIN delivery_request d ON d.delivery_id=m.delivery_id AND d.message_id=c.message_id AND d.conversation_id=t.conversation_id
LEFT JOIN memory_privacy p ON p.agent_id=t.agent_id
WHERE t.agent_id=(SELECT agent_id FROM agent_config WHERE singleton=1)
 AND t.created_at>coalesce(p.updated_at,0) AND d.created_at>coalesce(p.updated_at,0)
 AND c.sequence>coalesce(p.history_floor,0) AND d.status='sent' AND u.occurred_at<=d.created_at
 AND json_extract(c.message_json,'$.conversation_id')=t.conversation_id
 AND json_extract(c.message_json,'$.role')='assistant' AND json_extract(c.message_json,'$.source')='main'
 AND EXISTS(SELECT 1 FROM json_each(c.message_json,'$.content') x
   WHERE json_extract(x.value,'$.type')='text' AND trim(json_extract(x.value,'$.text'),char(9,10,13,32))<>'')
 AND NOT EXISTS(SELECT 1 FROM task_branch b WHERE b.task_id=t.task_id AND b.revoked_at IS NOT NULL)
 AND (SELECT count(*) FROM json_each(c.message_json,'$.content') x WHERE json_extract(x.value,'$.type')='text')=1
 AND NOT EXISTS(SELECT 1 FROM main_inbox other JOIN task_update update_event USING(event_id)
   WHERE other.run_id=i.run_id AND update_event.task_id<>t.task_id)
 AND NOT EXISTS(SELECT 1 FROM message_route route JOIN channel_binding b USING(binding_id)
   WHERE route.message_id=c.message_id AND b.enabled=0);
