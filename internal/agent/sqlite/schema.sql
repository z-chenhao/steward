-- Generated empty schema v91; migrations SHA-256: 11823ffc85bb241e4097dbefd37e8b94395de3d2afe306dd9e39866066c2439d
-- Update: go test ./internal/agent/sqlite -run '^TestFreshSchemaSnapshotMatchesHistory$' -args -update-state-schema
CREATE TABLE event_outbox (
    outbox_id TEXT PRIMARY KEY,
    event_id TEXT NOT NULL UNIQUE,
    subject TEXT NOT NULL CHECK (length(subject) > 0),
    type TEXT NOT NULL CHECK (length(type) > 0),
    payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
    occurred_at INTEGER NOT NULL,
    published_at INTEGER,
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0)
, dead_at INTEGER, failure_code TEXT, failure_count INTEGER NOT NULL DEFAULT 0 CHECK(failure_count>=0)) STRICT;
CREATE INDEX event_outbox_pending ON event_outbox(outbox_id) WHERE published_at IS NULL;
CREATE TABLE event_inbox (
    consumer TEXT NOT NULL CHECK (length(consumer) > 0),
    event_id TEXT NOT NULL,
    processed_at INTEGER NOT NULL,
    PRIMARY KEY (consumer, event_id)
) STRICT;
CREATE TABLE auth_connection (
    connection_id TEXT PRIMARY KEY,
    provider TEXT NOT NULL CHECK (length(trim(provider)) > 0),
    auth_kind TEXT NOT NULL CHECK (auth_kind IN ('api_key', 'chatgpt_oauth')),
    credential_ref TEXT NOT NULL UNIQUE CHECK (length(credential_ref) > 0),
    account_label TEXT,
    workspace_label TEXT,
    status TEXT NOT NULL CHECK (status IN ('connected', 'refreshing', 'reauth_required', 'logged_out')),
    expires_at INTEGER,
    last_refreshed_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL CHECK (updated_at >= created_at),
    version INTEGER NOT NULL CHECK (version >= 1),
    CHECK (auth_kind != 'chatgpt_oauth' OR provider = 'openai')
) STRICT;
CREATE INDEX auth_connection_provider_status ON auth_connection(provider, status);
CREATE TABLE model_profile (
    profile_id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    provider_kind TEXT NOT NULL CHECK (provider_kind IN ('openai_compatible', 'openai_account')),
    endpoint TEXT,
    wire_api TEXT NOT NULL CHECK (wire_api IN ('openai_completions', 'openai_responses')),
    model_id TEXT NOT NULL CHECK (length(trim(model_id)) > 0),
    auth_connection_id TEXT REFERENCES auth_connection(connection_id),
    reasoning_effort TEXT,
    context_window INTEGER NOT NULL CHECK (context_window > 0),
    max_output_tokens INTEGER NOT NULL CHECK (max_output_tokens > 0 AND max_output_tokens <= context_window),
    generation_defaults_json TEXT NOT NULL CHECK (json_valid(generation_defaults_json) AND json_type(generation_defaults_json) = 'object'),
    compatibility_json TEXT NOT NULL CHECK (json_valid(compatibility_json) AND json_type(compatibility_json) = 'object'),
    capabilities_json TEXT NOT NULL CHECK (json_valid(capabilities_json) AND json_type(capabilities_json) = 'object'),
    status TEXT NOT NULL CHECK (status IN ('unverified', 'ready', 'unavailable', 'reauth_required', 'invalid')),
    verified_at INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL CHECK (updated_at >= created_at),
    version INTEGER NOT NULL CHECK (version >= 1),
    CHECK (status != 'ready' OR verified_at IS NOT NULL),
    CHECK ((provider_kind = 'openai_compatible' AND endpoint IS NOT NULL AND length(endpoint) > 0)
        OR (provider_kind = 'openai_account' AND endpoint IS NULL AND auth_connection_id IS NOT NULL AND wire_api = 'openai_responses'))
) STRICT;
CREATE INDEX model_profile_provider_model_endpoint ON model_profile(provider_kind, model_id, endpoint);
CREATE TRIGGER model_profile_auth_insert BEFORE INSERT ON model_profile
WHEN NEW.auth_connection_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM auth_connection a WHERE a.connection_id = NEW.auth_connection_id AND
    ((NEW.provider_kind = 'openai_compatible' AND a.auth_kind = 'api_key') OR
     (NEW.provider_kind = 'openai_account' AND a.auth_kind = 'chatgpt_oauth' AND a.provider = 'openai')))
BEGIN SELECT RAISE(ABORT, 'invalid profile authentication relationship'); END;
CREATE TRIGGER model_profile_auth_update BEFORE UPDATE ON model_profile
WHEN NEW.auth_connection_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM auth_connection a WHERE a.connection_id = NEW.auth_connection_id AND
    ((NEW.provider_kind = 'openai_compatible' AND a.auth_kind = 'api_key') OR
     (NEW.provider_kind = 'openai_account' AND a.auth_kind = 'chatgpt_oauth' AND a.provider = 'openai')))
BEGIN SELECT RAISE(ABORT, 'invalid profile authentication relationship'); END;
CREATE TRIGGER auth_connection_version_insert BEFORE INSERT ON auth_connection WHEN NEW.version != 1
BEGIN SELECT RAISE(ABORT, 'initial auth version must be 1'); END;
CREATE TRIGGER auth_connection_version_update BEFORE UPDATE ON auth_connection
WHEN NEW.version != OLD.version + 1 OR NEW.connection_id != OLD.connection_id OR NEW.created_at != OLD.created_at
  OR NEW.provider != OLD.provider OR NEW.auth_kind != OLD.auth_kind OR NEW.credential_ref != OLD.credential_ref
  OR NEW.updated_at < OLD.updated_at
BEGIN SELECT RAISE(ABORT, 'invalid auth version or identity'); END;
CREATE TRIGGER model_profile_version_insert BEFORE INSERT ON model_profile WHEN NEW.version != 1
BEGIN SELECT RAISE(ABORT, 'initial profile version must be 1'); END;
CREATE TRIGGER model_profile_version_update BEFORE UPDATE ON model_profile
WHEN NEW.version != OLD.version + 1 OR NEW.profile_id != OLD.profile_id OR NEW.created_at != OLD.created_at OR NEW.updated_at < OLD.updated_at
BEGIN SELECT RAISE(ABORT, 'invalid profile version or identity'); END;
CREATE TABLE model_snapshot (
    snapshot_id TEXT PRIMARY KEY,
    profile_id TEXT NOT NULL REFERENCES model_profile(profile_id),
    profile_version INTEGER NOT NULL CHECK (profile_version >= 1),
    provider_kind TEXT NOT NULL CHECK (provider_kind IN ('openai_compatible', 'openai_account')),
    endpoint_hash TEXT CHECK (endpoint_hash IS NULL OR (length(endpoint_hash) = 64 AND endpoint_hash NOT GLOB '*[^0-9a-f]*')),
    wire_api TEXT NOT NULL CHECK (wire_api IN ('openai_completions', 'openai_responses')),
    model_id TEXT NOT NULL,
    auth_connection_id TEXT REFERENCES auth_connection(connection_id),
    reasoning_effort TEXT,
    context_window INTEGER NOT NULL CHECK (context_window > 0),
    max_output_tokens INTEGER NOT NULL CHECK (max_output_tokens > 0 AND max_output_tokens <= context_window),
    generation_defaults_json TEXT NOT NULL CHECK (json_valid(generation_defaults_json) AND json_type(generation_defaults_json) = 'object'),
    compatibility_json TEXT NOT NULL CHECK (json_valid(compatibility_json) AND json_type(compatibility_json) = 'object'),
    capabilities_json TEXT NOT NULL CHECK (json_valid(capabilities_json) AND json_type(capabilities_json) = 'object'),
    created_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER model_snapshot_no_update BEFORE UPDATE ON model_snapshot
BEGIN SELECT RAISE(ABORT, 'model snapshots are immutable'); END;
CREATE TRIGGER model_snapshot_no_delete BEFORE DELETE ON model_snapshot
BEGIN SELECT RAISE(ABORT, 'model snapshots are immutable'); END;
CREATE TRIGGER model_snapshot_no_replace BEFORE INSERT ON model_snapshot
WHEN EXISTS (SELECT 1 FROM model_snapshot WHERE snapshot_id = NEW.snapshot_id)
BEGIN SELECT RAISE(ABORT, 'model snapshots are immutable'); END;
CREATE TRIGGER model_profile_no_replace BEFORE INSERT ON model_profile
WHEN EXISTS (SELECT 1 FROM model_profile WHERE profile_id = NEW.profile_id)
BEGIN SELECT RAISE(ABORT, 'profile identity already exists'); END;
CREATE TRIGGER auth_connection_no_replace BEFORE INSERT ON auth_connection
WHEN EXISTS (SELECT 1 FROM auth_connection WHERE connection_id = NEW.connection_id)
BEGIN SELECT RAISE(ABORT, 'auth identity already exists'); END;
CREATE TABLE agent_config (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    agent_id TEXT NOT NULL UNIQUE,
    active_model_profile_id TEXT REFERENCES model_profile(profile_id),
    setup_status TEXT NOT NULL CHECK (setup_status IN ('setup_required','ready','degraded')),
    config_version INTEGER NOT NULL CHECK (config_version >= 1),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL CHECK (updated_at >= created_at),
    CHECK ((active_model_profile_id IS NULL AND setup_status = 'setup_required') OR
           (active_model_profile_id IS NOT NULL AND setup_status IN ('ready','degraded')))
) STRICT;
CREATE TABLE model_probe (
    profile_id TEXT PRIMARY KEY REFERENCES model_profile(profile_id),
    profile_version INTEGER NOT NULL CHECK (profile_version >= 1),
    auth_version INTEGER NOT NULL CHECK (auth_version >= 0),
    bridge_identity TEXT NOT NULL CHECK (length(bridge_identity) > 0),
    result_json TEXT NOT NULL CHECK (json_valid(result_json)),
    verified_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER agent_config_version_update BEFORE UPDATE ON agent_config
WHEN NEW.config_version != OLD.config_version+1 OR NEW.agent_id != OLD.agent_id
  OR NEW.created_at != OLD.created_at OR NEW.updated_at < OLD.updated_at
BEGIN SELECT RAISE(ABORT, 'invalid agent configuration version'); END;
CREATE TABLE model_endpoint (endpoint TEXT PRIMARY KEY) STRICT;
CREATE TRIGGER model_profile_endpoint_insert AFTER INSERT ON model_profile WHEN NEW.endpoint IS NOT NULL
BEGIN INSERT OR IGNORE INTO model_endpoint(endpoint) VALUES(NEW.endpoint); END;
CREATE TRIGGER model_profile_endpoint_update AFTER UPDATE OF endpoint ON model_profile WHEN NEW.endpoint IS NOT NULL
BEGIN INSERT OR IGNORE INTO model_endpoint(endpoint) VALUES(NEW.endpoint); END;
CREATE TRIGGER model_endpoint_immutable_update BEFORE UPDATE ON model_endpoint BEGIN SELECT RAISE(ABORT, 'immutable endpoint'); END;
CREATE TRIGGER model_endpoint_immutable_delete BEFORE DELETE ON model_endpoint BEGIN SELECT RAISE(ABORT, 'immutable endpoint'); END;
CREATE TABLE provider_usage (
    generation_id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL,
    snapshot_id TEXT NOT NULL,
    snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
    input_tokens INTEGER CHECK(input_tokens >= 0),
    output_tokens INTEGER CHECK(output_tokens >= 0),
    cache_read_tokens INTEGER CHECK(cache_read_tokens >= 0),
    cache_write_tokens INTEGER CHECK(cache_write_tokens >= 0),
    latency_ms INTEGER NOT NULL CHECK(latency_ms >= 0),
    error_code TEXT NOT NULL,
    recorded_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER provider_usage_immutable_update BEFORE UPDATE ON provider_usage BEGIN SELECT RAISE(ABORT, 'immutable usage'); END;
CREATE TRIGGER provider_usage_immutable_delete BEFORE DELETE ON provider_usage BEGIN SELECT RAISE(ABORT, 'immutable usage'); END;
CREATE TABLE installation_auth (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    device_id TEXT NOT NULL CHECK(length(device_id)=36)
) STRICT;
CREATE TABLE account_registration (
    connection_id TEXT PRIMARY KEY REFERENCES auth_connection(connection_id),
    client_id TEXT NOT NULL,
    subject_hash TEXT NOT NULL CHECK(length(subject_hash)=64),
    auth_epoch INTEGER NOT NULL DEFAULT 1 CHECK(auth_epoch>=1),
    UNIQUE(client_id,subject_hash)
) STRICT;
CREATE TRIGGER installation_auth_stable_update BEFORE UPDATE ON installation_auth
BEGIN SELECT RAISE(ABORT,'stable installation identity'); END;
CREATE TRIGGER installation_auth_stable_delete BEFORE DELETE ON installation_auth
BEGIN SELECT RAISE(ABORT,'stable installation identity'); END;
CREATE TRIGGER account_registration_immutable BEFORE UPDATE ON account_registration
WHEN NEW.connection_id!=OLD.connection_id OR NEW.client_id!=OLD.client_id OR NEW.subject_hash!=OLD.subject_hash OR NEW.auth_epoch!=OLD.auth_epoch+1
BEGIN SELECT RAISE(ABORT,'immutable account registration'); END;
CREATE TRIGGER account_registration_no_replace BEFORE INSERT ON account_registration
WHEN EXISTS(SELECT 1 FROM account_registration WHERE connection_id=NEW.connection_id)
BEGIN SELECT RAISE(ABORT,'immutable account registration'); END;
CREATE TRIGGER account_registration_no_delete BEFORE DELETE ON account_registration
BEGIN SELECT RAISE(ABORT,'immutable account registration'); END;
CREATE TRIGGER auth_connection_legal_transition BEFORE UPDATE ON auth_connection
WHEN NOT (
 (OLD.status='connected' AND NEW.status IN ('connected','refreshing','reauth_required','logged_out')) OR
 (OLD.status='refreshing' AND NEW.status IN ('connected','reauth_required','logged_out')) OR
 (OLD.status='reauth_required' AND NEW.status IN ('connected','logged_out')) OR
 (OLD.status='logged_out' AND NEW.status='connected'))
BEGIN SELECT RAISE(ABORT,'illegal authentication transition'); END;
CREATE TABLE capability_snapshot (
 snapshot_id TEXT PRIMARY KEY, agent_config_version INTEGER NOT NULL, role TEXT NOT NULL CHECK(role IN ('main','worker')),
 tool_specs_hash TEXT NOT NULL, skill_set_hash TEXT NOT NULL, data_scope TEXT NOT NULL,
 can_spawn_agents INTEGER NOT NULL CHECK(can_spawn_agents IN (0,1)), tools_json TEXT NOT NULL CHECK(json_valid(tools_json)), created_at INTEGER NOT NULL
, format_version INTEGER NOT NULL DEFAULT 1 CHECK(format_version IN (1,2))) STRICT;
CREATE TRIGGER capability_no_update BEFORE UPDATE ON capability_snapshot BEGIN SELECT RAISE(ABORT,'immutable capability'); END;
CREATE TRIGGER capability_no_delete BEFORE DELETE ON capability_snapshot BEGIN SELECT RAISE(ABORT,'immutable capability'); END;
CREATE TRIGGER capability_no_replace BEFORE INSERT ON capability_snapshot WHEN EXISTS(SELECT 1 FROM capability_snapshot WHERE snapshot_id=NEW.snapshot_id) BEGIN SELECT RAISE(ABORT,'immutable capability'); END;
CREATE TABLE run (
 run_id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, conversation_id TEXT NOT NULL,
 task_id TEXT, parent_run_id TEXT REFERENCES run(run_id), root_run_id TEXT REFERENCES run(run_id),
 kind TEXT NOT NULL CHECK(kind IN ('main','worker')), worker_position TEXT CHECK(worker_position IN ('root','child')),
 status TEXT NOT NULL CHECK(status IN ('queued','running','waiting','completed','failed','cancelled')),
 wait_reason TEXT CHECK(wait_reason IN ('user_input','approval','external_event','resource')),
 task_epoch INTEGER, depth INTEGER NOT NULL DEFAULT 0,
 capability_snapshot_id TEXT NOT NULL REFERENCES capability_snapshot(snapshot_id), model_snapshot_id TEXT NOT NULL REFERENCES model_snapshot(snapshot_id),
 desired_state TEXT NOT NULL DEFAULT 'running', checkpoint_ref TEXT, result_ref TEXT, error_code TEXT,
 checkpoint_json TEXT NOT NULL CHECK(json_valid(checkpoint_json)), history_boundary INTEGER NOT NULL,
 started_at INTEGER, ended_at INTEGER, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, version INTEGER NOT NULL CHECK(version>=1),
 CHECK((kind='main' AND task_id IS NULL AND parent_run_id IS NULL AND worker_position IS NULL AND depth=0) OR
       (kind='worker' AND task_id IS NOT NULL AND ((worker_position='root' AND parent_run_id IS NULL) OR (worker_position='child' AND parent_run_id IS NOT NULL)))),
 CHECK((status='waiting')=(wait_reason IS NOT NULL)),
 CHECK((status IN ('completed','failed','cancelled'))=(ended_at IS NOT NULL))
) STRICT;
CREATE UNIQUE INDEX one_root ON run(task_id) WHERE kind='worker' AND worker_position='root' AND status IN ('queued','running','waiting');
CREATE INDEX run_parent_status ON run(parent_run_id,status);
CREATE INDEX run_task_status ON run(task_id,status);
CREATE INDEX run_recovery ON run(status,wait_reason);
CREATE TRIGGER run_no_delete BEFORE DELETE ON run BEGIN SELECT RAISE(ABORT,'run audit retained'); END;
CREATE TRIGGER run_no_replace BEFORE INSERT ON run WHEN EXISTS(SELECT 1 FROM run WHERE run_id=NEW.run_id) BEGIN SELECT RAISE(ABORT,'run identity exists'); END;
CREATE TRIGGER run_initial BEFORE INSERT ON run WHEN NEW.version!=1 OR NEW.status!='queued' BEGIN SELECT RAISE(ABORT,'run starts queued at version one'); END;
CREATE TABLE run_claim (
 run_id TEXT PRIMARY KEY REFERENCES run(run_id), epoch INTEGER NOT NULL, token TEXT, expires_at INTEGER NOT NULL, version INTEGER NOT NULL
) STRICT;
CREATE INDEX run_claim_expiry ON run_claim(expires_at);
CREATE TABLE main_input (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, agent_id TEXT NOT NULL, request_key TEXT NOT NULL,
 run_id TEXT NOT NULL REFERENCES run(run_id), message_id TEXT NOT NULL UNIQUE, message_json TEXT NOT NULL CHECK(json_valid(message_json)),
 UNIQUE(agent_id,request_key)
) STRICT;
CREATE INDEX main_input_run_sequence ON main_input(run_id,sequence);
CREATE TRIGGER input_no_update BEFORE UPDATE ON main_input BEGIN SELECT RAISE(ABORT,'immutable input'); END;
CREATE TRIGGER input_no_delete BEFORE DELETE ON main_input BEGIN SELECT RAISE(ABORT,'input audit retained'); END;
CREATE TABLE conversation_intent (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, message_id TEXT NOT NULL UNIQUE, message_json TEXT NOT NULL CHECK(json_valid(message_json)), flushed INTEGER NOT NULL DEFAULT 0
, memory_created_at INTEGER NOT NULL DEFAULT 0) STRICT;
CREATE TRIGGER conversation_intent_identity BEFORE UPDATE ON conversation_intent WHEN NEW.sequence!=OLD.sequence OR NEW.message_id!=OLD.message_id OR NEW.message_json!=OLD.message_json OR NEW.flushed<OLD.flushed BEGIN SELECT RAISE(ABORT,'immutable message intent'); END;
CREATE TRIGGER intent_no_delete BEFORE DELETE ON conversation_intent BEGIN SELECT RAISE(ABORT,'message audit retained'); END;
CREATE TABLE model_generation (
 generation_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES run(run_id), step_index INTEGER NOT NULL,
 request_json TEXT NOT NULL CHECK(json_valid(request_json)), request_hash TEXT NOT NULL, owner_token TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('pending','completed','failed')), result_json TEXT, error_code TEXT NOT NULL DEFAULT '',
 attempt_count INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, completed_at INTEGER, reference_rates_managed INTEGER NOT NULL DEFAULT 0 CHECK(reference_rates_managed IN (0,1)), UNIQUE(run_id,step_index)
) STRICT;
CREATE TRIGGER generation_frozen BEFORE UPDATE ON model_generation WHEN OLD.status!='pending' OR NEW.request_json!=OLD.request_json OR NEW.request_hash!=OLD.request_hash OR NEW.generation_id!=OLD.generation_id OR NEW.run_id!=OLD.run_id OR NEW.step_index!=OLD.step_index BEGIN SELECT RAISE(ABORT,'immutable model exchange'); END;
CREATE TRIGGER generation_no_delete BEFORE DELETE ON model_generation BEGIN SELECT RAISE(ABORT,'generation audit retained'); END;
CREATE TRIGGER generation_no_replace BEFORE INSERT ON model_generation WHEN EXISTS(SELECT 1 FROM model_generation WHERE generation_id=NEW.generation_id) BEGIN SELECT RAISE(ABORT,'immutable model exchange'); END;
CREATE TABLE tool_invocation (
 invocation_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES run(run_id), parent_invocation_id TEXT REFERENCES tool_invocation(invocation_id),
 provider_exchange_id TEXT NOT NULL REFERENCES model_generation(generation_id), provider_call_id TEXT NOT NULL,
 tool_name TEXT NOT NULL, arguments_json TEXT NOT NULL, request_hash TEXT NOT NULL, replay_policy TEXT NOT NULL CHECK(replay_policy IN ('safe','query_before_retry','never')),
 idempotency_key TEXT NOT NULL UNIQUE, status TEXT NOT NULL CHECK(status IN ('queued','running','waiting','succeeded','failed','cancelled','unknown')),
 wait_reason TEXT, attempt_count INTEGER NOT NULL DEFAULT 0, result_ref TEXT, error_json TEXT, result_json TEXT,
 result_ready_at INTEGER, delivery_seq INTEGER NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, version INTEGER NOT NULL, desired_state TEXT NOT NULL DEFAULT 'running' CHECK(desired_state IN ('running','cancelled')), policy_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(policy_json)), conflict_keys TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(conflict_keys)), next_wake_at INTEGER, execution_token TEXT, reconciliation_json TEXT CHECK(reconciliation_json IS NULL OR json_valid(reconciliation_json)),
 UNIQUE(run_id,provider_exchange_id,provider_call_id)
) STRICT;
CREATE TRIGGER invocation_no_delete BEFORE DELETE ON tool_invocation BEGIN SELECT RAISE(ABORT,'tool audit retained'); END;
CREATE TRIGGER invocation_no_replace BEFORE INSERT ON tool_invocation WHEN EXISTS(SELECT 1 FROM tool_invocation WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'tool identity exists'); END;
CREATE TABLE main_reply (
 exchange_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id), run_id TEXT NOT NULL REFERENCES run(run_id), message_id TEXT NOT NULL UNIQUE, delivery_id TEXT NOT NULL UNIQUE
) STRICT;
CREATE TABLE run_trace (
 run_id TEXT NOT NULL REFERENCES run(run_id), sequence INTEGER NOT NULL, event_json TEXT NOT NULL CHECK(json_valid(event_json)), occurred_at INTEGER NOT NULL,
 PRIMARY KEY(run_id,sequence)
) STRICT;
CREATE TABLE task (
 task_id TEXT PRIMARY KEY, task_ref TEXT NOT NULL UNIQUE, agent_id TEXT NOT NULL, conversation_id TEXT NOT NULL,
 title TEXT NOT NULL, anchor_task TEXT NOT NULL, anchor_artifact_refs TEXT NOT NULL CHECK(json_valid(anchor_artifact_refs)),
 status TEXT NOT NULL CHECK(status IN ('active','paused','completed','cancelled')), task_epoch INTEGER NOT NULL CHECK(task_epoch>=1),
 progress_summary TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
 completed_at INTEGER, cancelled_at INTEGER, version INTEGER NOT NULL CHECK(version>=1), completion_policy TEXT NOT NULL DEFAULT 'once' CHECK(completion_policy IN ('once','ongoing')), explicit_end_epoch INTEGER NOT NULL DEFAULT 0 CHECK(explicit_end_epoch>=0),
 CHECK((status='completed')=(completed_at IS NOT NULL)), CHECK((status='cancelled')=(cancelled_at IS NOT NULL))
) STRICT;
CREATE INDEX task_agent_status ON task(agent_id,status,updated_at);
CREATE TRIGGER task_no_delete BEFORE DELETE ON task BEGIN SELECT RAISE(ABORT,'task audit retained'); END;
CREATE TRIGGER task_no_replace BEFORE INSERT ON task WHEN EXISTS(SELECT 1 FROM task WHERE task_id=NEW.task_id) BEGIN SELECT RAISE(ABORT,'task identity exists'); END;
CREATE TRIGGER task_initial BEFORE INSERT ON task WHEN NEW.version!=1 OR NEW.status!='active' OR NEW.task_epoch!=1 BEGIN SELECT RAISE(ABORT,'task starts active at epoch/version one'); END;
CREATE TRIGGER worker_task_initial BEFORE INSERT ON run WHEN NEW.kind='worker' AND NOT EXISTS(SELECT 1 FROM task t WHERE t.task_id=NEW.task_id AND t.agent_id=NEW.agent_id AND t.conversation_id=NEW.conversation_id AND t.task_epoch=NEW.task_epoch AND t.status='active') BEGIN SELECT RAISE(ABORT,'invalid worker task scope'); END;
CREATE TABLE task_instruction (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, instruction_id TEXT NOT NULL UNIQUE, task_id TEXT NOT NULL REFERENCES task(task_id),
 task_epoch INTEGER NOT NULL, source_message_id TEXT, instruction TEXT NOT NULL, artifact_refs TEXT NOT NULL CHECK(json_valid(artifact_refs)), created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX task_instruction_epoch ON task_instruction(task_id,task_epoch,sequence);
CREATE TRIGGER instruction_no_update BEFORE UPDATE ON task_instruction BEGIN SELECT RAISE(ABORT,'immutable task instruction'); END;
CREATE TRIGGER instruction_no_delete BEFORE DELETE ON task_instruction BEGIN SELECT RAISE(ABORT,'instruction audit retained'); END;
CREATE TABLE task_request (
 source_message_id TEXT NOT NULL, request_hash TEXT NOT NULL, receipt_json TEXT NOT NULL CHECK(json_valid(receipt_json)),
 invocation_id TEXT NOT NULL UNIQUE REFERENCES tool_invocation(invocation_id), PRIMARY KEY(source_message_id,request_hash)
) STRICT;
CREATE TABLE task_invocation (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id), request_hash TEXT NOT NULL, receipt_json TEXT NOT NULL CHECK(json_valid(receipt_json))
) STRICT;
CREATE TRIGGER task_request_no_update BEFORE UPDATE ON task_request BEGIN SELECT RAISE(ABORT,'immutable task request'); END;
CREATE TRIGGER task_invocation_no_update BEFORE UPDATE ON task_invocation BEGIN SELECT RAISE(ABORT,'immutable task invocation'); END;
CREATE TABLE worker_result (
 run_id TEXT NOT NULL REFERENCES run(run_id), exchange_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id),
 content TEXT NOT NULL, created_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER result_no_update BEFORE UPDATE ON worker_result BEGIN SELECT RAISE(ABORT,'immutable worker result'); END;
CREATE TABLE task_update (
 event_id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES task(task_id), root_run_id TEXT NOT NULL REFERENCES run(run_id),
 task_epoch INTEGER NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('completed','failed','needs_input','unknown')),
 content TEXT NOT NULL, artifact_refs TEXT NOT NULL CHECK(json_valid(artifact_refs)), occurred_at INTEGER NOT NULL,
 UNIQUE(root_run_id,kind)
) STRICT;
CREATE TRIGGER task_update_no_update BEFORE UPDATE ON task_update BEGIN SELECT RAISE(ABORT,'immutable task update'); END;
CREATE TRIGGER task_update_no_delete BEFORE DELETE ON task_update BEGIN SELECT RAISE(ABORT,'task update audit retained'); END;
CREATE TABLE main_inbox (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, event_id TEXT NOT NULL UNIQUE REFERENCES task_update(event_id),
 request_id TEXT NOT NULL UNIQUE, agent_id TEXT NOT NULL, run_id TEXT REFERENCES run(run_id), message_json TEXT NOT NULL CHECK(json_valid(message_json)), created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX inbox_pending ON main_inbox(agent_id,sequence) WHERE run_id IS NULL;
CREATE TRIGGER inbox_identity BEFORE UPDATE ON main_inbox WHEN NEW.event_id!=OLD.event_id OR NEW.request_id!=OLD.request_id OR NEW.message_json!=OLD.message_json OR (OLD.run_id IS NOT NULL AND (NEW.run_id IS NOT NULL OR EXISTS(SELECT 1 FROM model_generation g WHERE g.run_id=OLD.run_id))) BEGIN SELECT RAISE(ABORT,'immutable inbox assignment'); END;
CREATE TRIGGER instruction_no_replace BEFORE INSERT ON task_instruction WHEN EXISTS(SELECT 1 FROM task_instruction WHERE instruction_id=NEW.instruction_id OR sequence=NEW.sequence) BEGIN SELECT RAISE(ABORT,'instruction identity exists'); END;
CREATE TRIGGER task_request_no_delete BEFORE DELETE ON task_request BEGIN SELECT RAISE(ABORT,'task request audit retained'); END;
CREATE TRIGGER task_request_no_replace BEFORE INSERT ON task_request WHEN EXISTS(SELECT 1 FROM task_request WHERE (source_message_id=NEW.source_message_id AND request_hash=NEW.request_hash) OR invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'task request identity exists'); END;
CREATE TRIGGER task_invocation_no_delete BEFORE DELETE ON task_invocation BEGIN SELECT RAISE(ABORT,'task receipt audit retained'); END;
CREATE TRIGGER task_invocation_no_replace BEFORE INSERT ON task_invocation WHEN EXISTS(SELECT 1 FROM task_invocation WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'task receipt identity exists'); END;
CREATE TRIGGER result_no_delete BEFORE DELETE ON worker_result BEGIN SELECT RAISE(ABORT,'worker result audit retained'); END;
CREATE TRIGGER result_no_replace BEFORE INSERT ON worker_result WHEN EXISTS(SELECT 1 FROM worker_result WHERE exchange_id=NEW.exchange_id) AND (NEW.run_id!=(SELECT run_id FROM worker_result WHERE exchange_id=NEW.exchange_id) OR NEW.content!=(SELECT content FROM worker_result WHERE exchange_id=NEW.exchange_id)) BEGIN SELECT RAISE(ABORT,'worker result identity conflict'); END;
CREATE TRIGGER task_update_no_replace BEFORE INSERT ON task_update WHEN EXISTS(SELECT 1 FROM task_update WHERE event_id=NEW.event_id OR (root_run_id=NEW.root_run_id AND kind=NEW.kind)) BEGIN SELECT RAISE(ABORT,'task update identity exists'); END;
CREATE TRIGGER inbox_no_delete BEFORE DELETE ON main_inbox BEGIN SELECT RAISE(ABORT,'main inbox audit retained'); END;
CREATE TRIGGER task_version BEFORE UPDATE ON task WHEN NEW.version!=OLD.version+1 OR NEW.task_id!=OLD.task_id OR NEW.task_ref!=OLD.task_ref
 OR NEW.agent_id!=OLD.agent_id OR NEW.conversation_id!=OLD.conversation_id OR NEW.title!=OLD.title OR NEW.anchor_task!=OLD.anchor_task
 OR NEW.anchor_artifact_refs!=OLD.anchor_artifact_refs OR NEW.created_at!=OLD.created_at OR NEW.completion_policy!=OLD.completion_policy
 OR NEW.task_epoch!=OLD.task_epoch+CASE WHEN (NEW.status!=OLD.status AND NEW.status IN ('paused','cancelled')) OR (NEW.status='active' AND (OLD.status!='active' OR NEW.task_epoch!=OLD.task_epoch)) THEN 1 ELSE 0 END
 OR (NEW.status!=OLD.status AND NOT ((OLD.status='active' AND NEW.status IN ('paused','completed','cancelled')) OR (OLD.status='paused' AND NEW.status='cancelled') OR (OLD.status IN ('paused','completed','cancelled') AND NEW.status='active')))
BEGIN SELECT RAISE(ABORT,'invalid task transition'); END;
CREATE TRIGGER run_version BEFORE UPDATE ON run WHEN NEW.version!=OLD.version+1 OR OLD.status IN ('completed','failed','cancelled')
 OR NEW.run_id!=OLD.run_id OR NEW.agent_id!=OLD.agent_id OR NEW.kind!=OLD.kind OR NEW.model_snapshot_id!=OLD.model_snapshot_id
 OR NEW.capability_snapshot_id!=OLD.capability_snapshot_id OR NEW.created_at!=OLD.created_at OR NEW.history_boundary!=OLD.history_boundary
 OR NEW.conversation_id!=OLD.conversation_id OR NEW.task_id IS NOT OLD.task_id OR NEW.parent_run_id IS NOT OLD.parent_run_id
 OR NEW.root_run_id IS NOT OLD.root_run_id OR NEW.worker_position IS NOT OLD.worker_position OR NEW.depth!=OLD.depth OR NEW.task_epoch IS NOT OLD.task_epoch
 OR NOT ((NEW.status=OLD.status AND NEW.desired_state!='running' AND NEW.checkpoint_json=OLD.checkpoint_json) OR (OLD.status='queued' AND NEW.status IN ('running','cancelled')) OR (OLD.status='running' AND NEW.status IN ('running','waiting','completed','failed','cancelled')) OR (OLD.status='waiting' AND NEW.status IN ('running','cancelled')))
BEGIN SELECT RAISE(ABORT,'invalid run transition'); END;
CREATE INDEX invocation_wait ON tool_invocation(status,wait_reason,next_wake_at);
CREATE TABLE approval (
 approval_id TEXT PRIMARY KEY, invocation_id TEXT NOT NULL UNIQUE REFERENCES tool_invocation(invocation_id),
 risk_type TEXT NOT NULL, scope TEXT NOT NULL, frozen_arguments_hash TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('pending','approved','denied','expired','invalidated')),
 decision_source TEXT, expires_at INTEGER NOT NULL, decided_at INTEGER,
 created_at INTEGER NOT NULL, version INTEGER NOT NULL CHECK(version>=1)
) STRICT;
CREATE INDEX approval_expiry ON approval(status,expires_at);
CREATE TRIGGER approval_initial BEFORE INSERT ON approval WHEN NEW.status!='pending' OR NEW.version!=1 BEGIN SELECT RAISE(ABORT,'approval starts pending'); END;
CREATE TRIGGER approval_transition BEFORE UPDATE ON approval WHEN NEW.version!=OLD.version+1
 OR NEW.approval_id!=OLD.approval_id OR NEW.invocation_id!=OLD.invocation_id OR NEW.risk_type!=OLD.risk_type OR NEW.scope!=OLD.scope
 OR NEW.frozen_arguments_hash!=OLD.frozen_arguments_hash OR NEW.expires_at!=OLD.expires_at OR NEW.created_at!=OLD.created_at
 OR NOT ((OLD.status='pending' AND NEW.status IN ('approved','denied','expired','invalidated')) OR (OLD.status='approved' AND NEW.status IN ('expired','invalidated')))
BEGIN SELECT RAISE(ABORT,'invalid approval transition'); END;
CREATE TRIGGER approval_no_delete BEFORE DELETE ON approval BEGIN SELECT RAISE(ABORT,'approval audit retained'); END;
CREATE TRIGGER approval_no_replace BEFORE INSERT ON approval WHEN EXISTS(SELECT 1 FROM approval WHERE approval_id=NEW.approval_id) BEGIN SELECT RAISE(ABORT,'approval identity exists'); END;
CREATE TRIGGER invocation_transition BEFORE UPDATE ON tool_invocation WHEN NEW.version!=OLD.version+1 OR OLD.status IN ('succeeded','failed','cancelled')
 OR NEW.arguments_json!=OLD.arguments_json OR NEW.request_hash!=OLD.request_hash OR NEW.replay_policy!=OLD.replay_policy OR NEW.idempotency_key!=OLD.idempotency_key
 OR NEW.provider_call_id!=OLD.provider_call_id OR NEW.provider_exchange_id!=OLD.provider_exchange_id OR NEW.tool_name!=OLD.tool_name OR NEW.run_id!=OLD.run_id
 OR NEW.created_at!=OLD.created_at OR NEW.delivery_seq!=OLD.delivery_seq
 OR NEW.invocation_id!=OLD.invocation_id OR NEW.parent_invocation_id IS NOT OLD.parent_invocation_id OR NEW.policy_json!=OLD.policy_json OR NEW.conflict_keys!=OLD.conflict_keys
 OR (OLD.desired_state='cancelled' AND NEW.desired_state!='cancelled')
 OR NOT ((OLD.status='queued' AND NEW.status IN ('queued','running','waiting','cancelled'))
 OR (OLD.status='running' AND NEW.status IN ('running','waiting','succeeded','failed','cancelled','unknown'))
 OR (OLD.status='waiting' AND NEW.status IN ('waiting','running','cancelled','unknown'))
 OR (OLD.status='unknown' AND NEW.status IN ('succeeded','failed') AND NEW.reconciliation_json IS NOT NULL))
BEGIN SELECT RAISE(ABORT,'invalid tool transition'); END;
CREATE TRIGGER invocation_wait_reason BEFORE UPDATE ON tool_invocation WHEN
 (NEW.status='waiting' AND (NEW.wait_reason IS NULL OR NEW.wait_reason NOT IN ('approval','child_run','external_event','retry_backoff','resource')))
 OR (NEW.status!='waiting' AND NEW.wait_reason IS NOT NULL)
BEGIN SELECT RAISE(ABORT,'invalid tool wait'); END;
CREATE TABLE artifact (
 artifact_id TEXT PRIMARY KEY, artifact_ref TEXT NOT NULL UNIQUE,
 owner_user_id TEXT NOT NULL, owner_agent_id TEXT NOT NULL,
 task_id TEXT REFERENCES task(task_id), run_id TEXT REFERENCES run(run_id),
 media_type TEXT NOT NULL, name TEXT NOT NULL, byte_size INTEGER NOT NULL CHECK(byte_size>=0),
 content_hash TEXT NOT NULL, storage_key TEXT NOT NULL UNIQUE,
 visibility TEXT NOT NULL CHECK(visibility IN ('agent','task','run')),
 retention_class TEXT NOT NULL CHECK(retention_class='standard'),
 created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, deleted_at INTEGER,
 version INTEGER NOT NULL DEFAULT 1 CHECK(version>=1), put_key TEXT UNIQUE
, method_graph TEXT REFERENCES rsi_graph(revision), semantic_kind TEXT CHECK(
 (semantic_kind IS NULL)=(method_graph IS NULL) AND
 (semantic_kind IS NULL OR semantic_kind IN ('file','image','audio','video'))));
CREATE INDEX artifact_scope ON artifact(owner_user_id,owner_agent_id,task_id,run_id);
CREATE INDEX artifact_expiry ON artifact(expires_at) WHERE deleted_at IS NULL;
CREATE TABLE artifact_reference (
 artifact_ref TEXT NOT NULL REFERENCES artifact(artifact_ref),
 holder_kind TEXT NOT NULL, holder_id TEXT NOT NULL,
 PRIMARY KEY(artifact_ref,holder_kind,holder_id)
);
CREATE TABLE artifact_publication (
 run_id TEXT NOT NULL REFERENCES run(run_id), artifact_ref TEXT NOT NULL REFERENCES artifact(artifact_ref),
 PRIMARY KEY(run_id,artifact_ref)
);
CREATE TRIGGER artifact_immutable BEFORE UPDATE ON artifact WHEN
 NEW.artifact_id IS NOT OLD.artifact_id OR NEW.artifact_ref IS NOT OLD.artifact_ref OR
 NEW.owner_user_id IS NOT OLD.owner_user_id OR NEW.owner_agent_id IS NOT OLD.owner_agent_id OR
 NEW.task_id IS NOT OLD.task_id OR NEW.run_id IS NOT OLD.run_id OR NEW.media_type IS NOT OLD.media_type OR
 NEW.name IS NOT OLD.name OR NEW.byte_size IS NOT OLD.byte_size OR NEW.content_hash IS NOT OLD.content_hash OR
 NEW.storage_key IS NOT OLD.storage_key OR NEW.visibility IS NOT OLD.visibility OR
 NEW.retention_class IS NOT OLD.retention_class OR NEW.created_at IS NOT OLD.created_at OR
 NEW.expires_at IS NOT OLD.expires_at OR NEW.put_key IS NOT OLD.put_key OR
 OLD.deleted_at IS NOT NULL OR NEW.deleted_at IS NULL OR NEW.version!=OLD.version+1
 BEGIN SELECT RAISE(ABORT,'immutable artifact'); END;
CREATE TRIGGER artifact_no_delete BEFORE DELETE ON artifact BEGIN SELECT RAISE(ABORT,'artifact tombstone required'); END;
CREATE TRIGGER artifact_no_replace BEFORE INSERT ON artifact WHEN EXISTS(
 SELECT 1 FROM artifact WHERE artifact_id=NEW.artifact_id OR artifact_ref=NEW.artifact_ref OR storage_key=NEW.storage_key OR put_key=NEW.put_key)
 BEGIN SELECT RAISE(ABORT,'immutable artifact'); END;
CREATE TABLE delivery_request (
 delivery_id TEXT PRIMARY KEY, message_id TEXT NOT NULL UNIQUE,
 conversation_id TEXT NOT NULL, channel TEXT NOT NULL, destination_ref TEXT NOT NULL,
 intent TEXT NOT NULL CHECK(intent IN ('completion','failure','needs_input','approval')),
 status TEXT NOT NULL CHECK(status IN ('pending','sending','retry','sent','failed','unknown')),
 idempotency_key TEXT NOT NULL UNIQUE, attempt_count INTEGER NOT NULL DEFAULT 0 CHECK(attempt_count>=0),
 last_error TEXT, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, version INTEGER NOT NULL CHECK(version>=1)
) STRICT;
CREATE TABLE delivery_outbox (
 delivery_id TEXT PRIMARY KEY REFERENCES delivery_request(delivery_id),
 next_wake_at INTEGER NOT NULL, claim_token TEXT, claim_expires_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX delivery_outbox_wake ON delivery_outbox(next_wake_at,claim_expires_at);
CREATE TRIGGER delivery_identity BEFORE UPDATE ON delivery_request WHEN
 NEW.version!=OLD.version+1 OR NEW.delivery_id!=OLD.delivery_id OR NEW.message_id!=OLD.message_id OR NEW.conversation_id!=OLD.conversation_id OR
 NEW.channel!=OLD.channel OR NEW.destination_ref!=OLD.destination_ref OR NEW.intent!=OLD.intent OR
 NEW.idempotency_key!=OLD.idempotency_key OR NEW.created_at!=OLD.created_at OR
 NEW.attempt_count<OLD.attempt_count OR OLD.status IN ('sent','failed') OR
 NOT ((OLD.status IN ('pending','retry') AND NEW.status='sending') OR
      (OLD.status='sending' AND NEW.status IN ('sending','sent','retry','failed','unknown')) OR
      (OLD.status='unknown' AND NEW.status IN ('unknown','sent','failed')))
 BEGIN SELECT RAISE(ABORT,'invalid delivery transition'); END;
CREATE TRIGGER delivery_no_delete BEFORE DELETE ON delivery_request BEGIN SELECT RAISE(ABORT,'delivery audit retained'); END;
CREATE TRIGGER delivery_no_replace BEFORE INSERT ON delivery_request WHEN EXISTS(SELECT 1 FROM delivery_request WHERE delivery_id=NEW.delivery_id OR idempotency_key=NEW.idempotency_key OR message_id=NEW.message_id) BEGIN SELECT RAISE(ABORT,'delivery identity exists'); END;
CREATE TRIGGER delivery_initial BEFORE INSERT ON delivery_request WHEN NEW.version!=1 OR NEW.status!='pending' OR NEW.attempt_count!=0 OR NEW.idempotency_key!=NEW.delivery_id BEGIN SELECT RAISE(ABORT,'delivery starts pending with Host key'); END;
CREATE TABLE notification_intent (
 message_id TEXT PRIMARY KEY REFERENCES conversation_intent(message_id),
 intent TEXT NOT NULL CHECK(intent IN ('failure','needs_input','approval'))
) STRICT;
CREATE TRIGGER notification_no_update BEFORE UPDATE ON notification_intent BEGIN SELECT RAISE(ABORT,'immutable notification'); END;
CREATE TRIGGER notification_no_delete BEFORE DELETE ON notification_intent BEGIN SELECT RAISE(ABORT,'notification audit retained'); END;
CREATE TABLE terminal_message (
 idempotency_key TEXT PRIMARY KEY, delivery_id TEXT NOT NULL UNIQUE, message_id TEXT NOT NULL UNIQUE,
 destination_ref TEXT NOT NULL, envelope_json TEXT NOT NULL CHECK(json_valid(envelope_json))
) STRICT;
CREATE TRIGGER terminal_immutable BEFORE UPDATE ON terminal_message BEGIN SELECT RAISE(ABORT,'immutable terminal receipt'); END;
CREATE TRIGGER terminal_retained BEFORE DELETE ON terminal_message BEGIN SELECT RAISE(ABORT,'terminal history retained'); END;
CREATE TRIGGER terminal_no_replace BEFORE INSERT ON terminal_message WHEN EXISTS(SELECT 1 FROM terminal_message WHERE idempotency_key=NEW.idempotency_key OR delivery_id=NEW.delivery_id OR message_id=NEW.message_id) BEGIN SELECT RAISE(ABORT,'terminal identity exists'); END;
CREATE TABLE run_tree (
 root_run_id TEXT PRIMARY KEY REFERENCES run(run_id),
 descendants INTEGER NOT NULL DEFAULT 0 CHECK(descendants>=0),
 tool_calls INTEGER NOT NULL DEFAULT 0 CHECK(tool_calls>=0),
 max_depth INTEGER NOT NULL CHECK(max_depth BETWEEN 1 AND 16),
 max_descendants INTEGER NOT NULL CHECK(max_descendants BETWEEN 1 AND 10000),
 max_tool_calls INTEGER NOT NULL CHECK(max_tool_calls BETWEEN 1 AND 50000),
 version INTEGER NOT NULL CHECK(version>=1)
, max_turns INTEGER NOT NULL DEFAULT 256 CHECK(max_turns BETWEEN 1 AND 512)) STRICT;
CREATE TRIGGER tree_version BEFORE UPDATE ON run_tree WHEN NEW.version!=OLD.version+1 OR NEW.root_run_id!=OLD.root_run_id
 OR NEW.max_depth!=OLD.max_depth OR NEW.max_descendants!=OLD.max_descendants OR NEW.max_tool_calls!=OLD.max_tool_calls
 OR NEW.descendants<OLD.descendants OR NEW.descendants>OLD.descendants+1 OR NEW.tool_calls<OLD.tool_calls OR NEW.tool_calls>OLD.tool_calls+1
BEGIN SELECT RAISE(ABORT,'invalid tree counters'); END;
CREATE TRIGGER tree_no_delete BEFORE DELETE ON run_tree BEGIN SELECT RAISE(ABORT,'tree audit retained'); END;
CREATE TRIGGER tree_no_replace BEFORE INSERT ON run_tree WHEN EXISTS(SELECT 1 FROM run_tree WHERE root_run_id=NEW.root_run_id) BEGIN SELECT RAISE(ABORT,'tree identity exists'); END;
CREATE TABLE agent_invocation (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 child_run_id TEXT NOT NULL UNIQUE REFERENCES run(run_id),
 request_hash TEXT NOT NULL
) STRICT;
CREATE TRIGGER agent_invocation_no_update BEFORE UPDATE ON agent_invocation BEGIN SELECT RAISE(ABORT,'immutable child admission'); END;
CREATE TRIGGER agent_invocation_no_delete BEFORE DELETE ON agent_invocation BEGIN SELECT RAISE(ABORT,'child audit retained'); END;
CREATE TRIGGER agent_invocation_no_replace BEFORE INSERT ON agent_invocation WHEN EXISTS(SELECT 1 FROM agent_invocation WHERE invocation_id=NEW.invocation_id OR child_run_id=NEW.child_run_id) BEGIN SELECT RAISE(ABORT,'child admission exists'); END;
CREATE TRIGGER tree_turns_frozen BEFORE UPDATE ON run_tree WHEN NEW.max_turns!=OLD.max_turns
BEGIN SELECT RAISE(ABORT,'immutable tree turn ceiling'); END;
CREATE TABLE scheduler_tree (
 root_run_id TEXT PRIMARY KEY REFERENCES run_tree(root_run_id),
 last_served INTEGER NOT NULL DEFAULT 0 CHECK(last_served>=0)
) STRICT;
CREATE TRIGGER scheduler_tree_create AFTER INSERT ON run_tree BEGIN
 INSERT INTO scheduler_tree(root_run_id,last_served) VALUES(NEW.root_run_id,(SELECT coalesce(max(last_served),0) FROM scheduler_tree));
END;
CREATE TRIGGER scheduler_tree_monotonic BEFORE UPDATE ON scheduler_tree WHEN NEW.root_run_id!=OLD.root_run_id OR NEW.last_served<=OLD.last_served
BEGIN SELECT RAISE(ABORT,'invalid scheduler turn'); END;
CREATE TRIGGER scheduler_tree_no_delete BEFORE DELETE ON scheduler_tree BEGIN SELECT RAISE(ABORT,'scheduler audit retained'); END;
CREATE TABLE scheduler_provider (
 provider_key TEXT PRIMARY KEY,
 consecutive_errors INTEGER NOT NULL DEFAULT 0 CHECK(consecutive_errors>=0),
 blocked_until INTEGER NOT NULL DEFAULT 0 CHECK(blocked_until>=0)
) STRICT;
CREATE INDEX run_root_position_status ON run(root_run_id,worker_position,status);
CREATE INDEX provider_usage_run ON provider_usage(run_id);
CREATE VIEW run_tree_usage AS SELECT r.root_run_id,
 count(u.generation_id) AS model_calls,
 sum(u.input_tokens) AS input_tokens,sum(u.output_tokens) AS output_tokens,
 sum(u.cache_read_tokens) AS cache_read_tokens,sum(u.cache_write_tokens) AS cache_write_tokens,
 sum(CASE WHEN u.generation_id IS NOT NULL AND (u.input_tokens IS NULL OR u.output_tokens IS NULL) THEN 1 ELSE 0 END) AS missing_token_usage
 FROM run r LEFT JOIN provider_usage u USING(run_id) WHERE r.kind='worker' GROUP BY r.root_run_id;
CREATE VIEW task_usage AS SELECT r.task_id,count(u.generation_id) AS model_calls,
 sum(u.input_tokens) AS input_tokens,sum(u.output_tokens) AS output_tokens,
 sum(CASE WHEN u.generation_id IS NOT NULL AND (u.input_tokens IS NULL OR u.output_tokens IS NULL) THEN 1 ELSE 0 END) AS missing_token_usage
 FROM run r LEFT JOIN provider_usage u USING(run_id) WHERE r.kind='worker' GROUP BY r.task_id;
CREATE VIEW account_usage AS SELECT s.provider_kind||':'||coalesce(s.auth_connection_id,s.endpoint_hash,'local') AS provider_key,
 count(*) AS model_calls,sum(u.input_tokens) AS input_tokens,sum(u.output_tokens) AS output_tokens,
 sum(CASE WHEN u.input_tokens IS NULL OR u.output_tokens IS NULL THEN 1 ELSE 0 END) AS missing_token_usage
 FROM provider_usage u JOIN run r USING(run_id) JOIN model_snapshot s ON s.snapshot_id=r.model_snapshot_id
 GROUP BY provider_key;
CREATE TABLE spend_snapshot (
 snapshot_id TEXT PRIMARY KEY REFERENCES model_snapshot(snapshot_id),
 account_key TEXT NOT NULL,
 currency TEXT NOT NULL,
 boundary_micros INTEGER NOT NULL CHECK(boundary_micros>=0),
 price_json TEXT NOT NULL CHECK(json_valid(price_json))
) STRICT;
CREATE TRIGGER spend_snapshot_no_update BEFORE UPDATE ON spend_snapshot BEGIN SELECT RAISE(ABORT,'immutable spend snapshot'); END;
CREATE TRIGGER spend_snapshot_no_delete BEFORE DELETE ON spend_snapshot BEGIN SELECT RAISE(ABORT,'immutable spend snapshot'); END;
CREATE TRIGGER spend_snapshot_no_replace BEFORE INSERT ON spend_snapshot WHEN EXISTS(SELECT 1 FROM spend_snapshot WHERE snapshot_id=NEW.snapshot_id) BEGIN SELECT RAISE(ABORT,'immutable spend snapshot'); END;
CREATE TABLE spend_reservation (
 generation_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id),
 account_key TEXT NOT NULL,
 currency TEXT NOT NULL,
 reserved_micros INTEGER NOT NULL CHECK(reserved_micros>=0),
 actual_micros INTEGER CHECK(actual_micros>=0),
 status TEXT NOT NULL CHECK(status IN ('reserved','priced','usage_missing')),
 CHECK ((status='priced')=(actual_micros IS NOT NULL))
) STRICT;
CREATE INDEX spend_account ON spend_reservation(account_key,currency,status);
CREATE TRIGGER spend_reservation_initial BEFORE INSERT ON spend_reservation WHEN NEW.status!='reserved' OR NEW.actual_micros IS NOT NULL BEGIN SELECT RAISE(ABORT,'spend reservation starts unspent'); END;
CREATE TRIGGER spend_reservation_frozen BEFORE UPDATE ON spend_reservation WHEN NEW.generation_id!=OLD.generation_id OR NEW.account_key!=OLD.account_key OR NEW.currency!=OLD.currency OR NEW.reserved_micros!=OLD.reserved_micros OR OLD.status!='reserved' OR NEW.status NOT IN ('priced','usage_missing') OR (NEW.status='priced')!=(NEW.actual_micros IS NOT NULL)
BEGIN SELECT RAISE(ABORT,'invalid spend settlement'); END;
CREATE TRIGGER spend_reservation_no_delete BEFORE DELETE ON spend_reservation BEGIN SELECT RAISE(ABORT,'spend ledger retained'); END;
CREATE TRIGGER spend_reservation_no_replace BEFORE INSERT ON spend_reservation WHEN EXISTS(SELECT 1 FROM spend_reservation WHERE generation_id=NEW.generation_id) BEGIN SELECT RAISE(ABORT,'spend ledger retained'); END;
CREATE TABLE spend_approval (
 approval_id TEXT PRIMARY KEY,
 root_run_id TEXT NOT NULL UNIQUE REFERENCES run(run_id),
 scope TEXT NOT NULL,
 task_epoch INTEGER,
 arguments_json TEXT NOT NULL CHECK(json_valid(arguments_json)),
 frozen_hash TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('pending','approved','denied','invalidated')),
 created_at INTEGER NOT NULL,
 decided_at INTEGER
) STRICT;
CREATE TRIGGER spend_approval_initial BEFORE INSERT ON spend_approval WHEN NEW.status!='pending' OR NEW.decided_at IS NOT NULL OR json_extract(NEW.arguments_json,'$.batch_run_id') IS NOT NEW.root_run_id OR NOT EXISTS(SELECT 1 FROM run r WHERE r.run_id=NEW.root_run_id AND r.agent_id=NEW.scope AND r.task_epoch IS NEW.task_epoch AND r.desired_state='running' AND r.status IN ('queued','running','waiting') AND (r.kind='main' OR r.worker_position='root'))
BEGIN SELECT RAISE(ABORT,'spend approval requires live batch owner'); END;
CREATE TRIGGER spend_approval_no_replace BEFORE INSERT ON spend_approval WHEN EXISTS(SELECT 1 FROM spend_approval WHERE approval_id=NEW.approval_id OR root_run_id=NEW.root_run_id) BEGIN SELECT RAISE(ABORT,'spend approval retained'); END;
CREATE TRIGGER spend_approval_frozen BEFORE UPDATE ON spend_approval WHEN NEW.approval_id!=OLD.approval_id OR NEW.root_run_id!=OLD.root_run_id OR NEW.scope!=OLD.scope OR NEW.task_epoch IS NOT OLD.task_epoch OR NEW.arguments_json!=OLD.arguments_json OR NEW.frozen_hash!=OLD.frozen_hash OR NEW.created_at!=OLD.created_at OR OLD.status!='pending' OR NEW.status='pending'
BEGIN SELECT RAISE(ABORT,'invalid spend approval transition'); END;
CREATE TRIGGER spend_approval_no_delete BEFORE DELETE ON spend_approval BEGIN SELECT RAISE(ABORT,'spend approval retained'); END;
CREATE VIEW spend_unpriced_usage AS SELECT u.generation_id,u.snapshot_id,
 json_extract(u.snapshot_json,'$.provider_kind')||':'||coalesce(nullif(json_extract(u.snapshot_json,'$.auth_connection_id'),''),json_extract(u.snapshot_json,'$.endpoint_hash'),'') AS account_key
 FROM provider_usage u LEFT JOIN spend_snapshot s USING(snapshot_id)
 WHERE s.snapshot_id IS NULL OR s.price_json='null';
CREATE TABLE code_execution (
 execution_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 source_hash TEXT NOT NULL, runtime_version TEXT NOT NULL, prelude_version TEXT NOT NULL,
 created_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER code_execution_immutable BEFORE UPDATE ON code_execution BEGIN SELECT RAISE(ABORT,'immutable code execution'); END;
CREATE TRIGGER code_execution_retained BEFORE DELETE ON code_execution BEGIN SELECT RAISE(ABORT,'code execution retained'); END;
CREATE TABLE code_store (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 key TEXT NOT NULL CHECK(length(key) BETWEEN 1 AND 256),
 value_json TEXT NOT NULL CHECK(json_valid(value_json) AND length(CAST(value_json AS BLOB))<=262144),
 version INTEGER NOT NULL CHECK(version>=1), value_hash TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(execution_id,key)
) STRICT;
CREATE TRIGGER code_store_version BEFORE UPDATE ON code_store WHEN NEW.version!=OLD.version+1 OR NEW.execution_id!=OLD.execution_id OR NEW.key!=OLD.key BEGIN SELECT RAISE(ABORT,'invalid code store update'); END;
CREATE TABLE code_event (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 attempt_id TEXT NOT NULL, sequence INTEGER NOT NULL CHECK(sequence>0),
 message_json TEXT NOT NULL CHECK(json_valid(message_json)),
 PRIMARY KEY(execution_id,attempt_id,sequence)
) STRICT;
CREATE TRIGGER code_event_immutable BEFORE UPDATE ON code_event BEGIN SELECT RAISE(ABORT,'immutable code event'); END;
CREATE TRIGGER code_event_retained BEFORE DELETE ON code_event BEGIN SELECT RAISE(ABORT,'code event retained'); END;
CREATE TABLE code_call (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 call_id TEXT NOT NULL,
 invocation_id TEXT NOT NULL UNIQUE REFERENCES tool_invocation(invocation_id),
 request_hash TEXT NOT NULL, call_key TEXT GENERATED ALWAYS AS (substr(call_id,length(execution_id)+2)) VIRTUAL,
 PRIMARY KEY(execution_id,call_id)
) STRICT;
CREATE TRIGGER code_call_immutable BEFORE UPDATE ON code_call BEGIN SELECT RAISE(ABORT,'immutable code call'); END;
CREATE TRIGGER code_call_retained BEFORE DELETE ON code_call BEGIN SELECT RAISE(ABORT,'code call retained'); END;
CREATE TABLE code_outcome (
 execution_id TEXT PRIMARY KEY REFERENCES code_execution(execution_id),
 outcome_json TEXT NOT NULL CHECK(json_valid(outcome_json)),
 created_at INTEGER NOT NULL
) STRICT;
CREATE TRIGGER code_outcome_immutable BEFORE UPDATE ON code_outcome BEGIN SELECT RAISE(ABORT,'immutable cell outcome'); END;
CREATE TRIGGER code_outcome_retained BEFORE DELETE ON code_outcome BEGIN SELECT RAISE(ABORT,'cell outcome retained'); END;
CREATE TABLE code_manifest (
 execution_id TEXT PRIMARY KEY REFERENCES code_execution(execution_id),
 source TEXT NOT NULL, input_json TEXT NOT NULL CHECK(json_valid(input_json)),
 input_hash TEXT NOT NULL, snapshot_hash TEXT NOT NULL, manifest_hash TEXT NOT NULL,
 request_json TEXT NOT NULL CHECK(json_valid(request_json))
) STRICT;
CREATE TRIGGER code_manifest_immutable BEFORE UPDATE ON code_manifest BEGIN SELECT RAISE(ABORT,'immutable code manifest'); END;
CREATE TRIGGER code_manifest_retained BEFORE DELETE ON code_manifest BEGIN SELECT RAISE(ABORT,'code manifest retained'); END;
CREATE TRIGGER code_manifest_replace BEFORE INSERT ON code_manifest WHEN EXISTS(SELECT 1 FROM code_manifest WHERE execution_id=NEW.execution_id) BEGIN SELECT RAISE(ABORT,'code manifest exists'); END;
CREATE TABLE code_execution_state (
 execution_id TEXT PRIMARY KEY REFERENCES code_execution(execution_id),
 state TEXT NOT NULL DEFAULT 'suspended' CHECK(state IN ('running','suspended','completed','failed','cancelled')),
 desired_state TEXT NOT NULL DEFAULT 'running' CHECK(desired_state IN ('running','paused','cancelled')),
 wake_seq INTEGER NOT NULL DEFAULT 0, processed_wake_seq INTEGER NOT NULL DEFAULT 0,
 execution_epoch INTEGER NOT NULL DEFAULT 0, claim_token TEXT, owner_run_token TEXT,
 claim_expires_at INTEGER NOT NULL DEFAULT 0, result_ref TEXT, error_json TEXT,
 replay_starts INTEGER NOT NULL DEFAULT 0, replay_hits INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, version INTEGER NOT NULL DEFAULT 1,
 CHECK(wake_seq>=processed_wake_seq AND processed_wake_seq>=0)
) STRICT;
CREATE INDEX code_recovery ON code_execution_state(state,claim_expires_at,wake_seq,processed_wake_seq);
CREATE TRIGGER code_state_version BEFORE UPDATE ON code_execution_state WHEN NEW.version!=OLD.version+1 OR NEW.execution_id!=OLD.execution_id OR NEW.created_at!=OLD.created_at OR NEW.wake_seq<OLD.wake_seq OR NEW.processed_wake_seq<OLD.processed_wake_seq OR NEW.execution_epoch<OLD.execution_epoch BEGIN SELECT RAISE(ABORT,'invalid code state update'); END;
CREATE VIEW code_call_state AS SELECT c.*,i.tool_name,i.status,i.result_ref,i.error_json,i.attempt_count,i.created_at,i.updated_at,a.child_run_id FROM code_call c JOIN tool_invocation i USING(invocation_id) LEFT JOIN agent_invocation a USING(invocation_id);
CREATE TABLE code_delivery (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id), call_id TEXT NOT NULL,
 sequence INTEGER NOT NULL CHECK(sequence>0), reply_json TEXT NOT NULL CHECK(json_valid(reply_json)),
 PRIMARY KEY(execution_id,call_id), UNIQUE(execution_id,sequence)
) STRICT;
CREATE TRIGGER code_delivery_immutable BEFORE UPDATE ON code_delivery BEGIN SELECT RAISE(ABORT,'immutable code delivery'); END;
CREATE TRIGGER code_delivery_retained BEFORE DELETE ON code_delivery BEGIN SELECT RAISE(ABORT,'code delivery retained'); END;
CREATE TRIGGER code_tool_wake AFTER UPDATE OF status ON tool_invocation WHEN NEW.parent_invocation_id IS NOT NULL AND NEW.status!=OLD.status BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,updated_at=NEW.updated_at,version=version+1 WHERE execution_id=NEW.parent_invocation_id;
END;
CREATE TRIGGER code_approval_wake AFTER UPDATE OF status ON approval BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,version=version+1 WHERE execution_id=(SELECT parent_invocation_id FROM tool_invocation WHERE invocation_id=NEW.invocation_id);
END;
CREATE TRIGGER code_child_wake AFTER UPDATE OF status ON run WHEN NEW.status!=OLD.status BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,updated_at=NEW.updated_at,version=version+1 WHERE execution_id IN (SELECT i.parent_invocation_id FROM agent_invocation a JOIN tool_invocation i USING(invocation_id) WHERE a.child_run_id=NEW.run_id);
END;
CREATE TRIGGER code_stop_intent AFTER UPDATE OF desired_state ON run WHEN NEW.desired_state!=OLD.desired_state BEGIN
 UPDATE code_execution_state SET desired_state=CASE WHEN NEW.desired_state='running' THEN 'running' WHEN NEW.desired_state='task_paused' THEN 'paused' ELSE 'cancelled' END,wake_seq=wake_seq+1,claim_token=NULL,owner_run_token=NULL,claim_expires_at=0,version=version+1 WHERE execution_id IN (SELECT invocation_id FROM tool_invocation WHERE run_id=NEW.run_id) AND state IN ('running','suspended');
END;
CREATE UNIQUE INDEX code_call_key ON code_call(execution_id,call_key);
CREATE TRIGGER code_instruction_wake AFTER INSERT ON task_instruction BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,version=version+1 WHERE execution_id IN (SELECT i.invocation_id FROM tool_invocation i JOIN run r USING(run_id) WHERE r.task_id=NEW.task_id AND r.task_epoch=NEW.task_epoch) AND state IN ('running','suspended');
END;
CREATE TRIGGER code_input_wake AFTER INSERT ON main_input BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,version=version+1 WHERE execution_id IN (SELECT invocation_id FROM tool_invocation WHERE run_id=NEW.run_id) AND state IN ('running','suspended');
END;
CREATE TRIGGER code_spend_wake AFTER UPDATE OF status ON spend_approval BEGIN
 UPDATE code_execution_state SET wake_seq=wake_seq+1,version=version+1 WHERE execution_id IN (SELECT i.invocation_id FROM tool_invocation i JOIN run r USING(run_id) WHERE coalesce(r.root_run_id,r.run_id)=NEW.root_run_id) AND state IN ('running','suspended');
END;
CREATE TABLE code_store_call (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id), call_key TEXT NOT NULL,
 request_hash TEXT NOT NULL, reply_json TEXT NOT NULL CHECK(json_valid(reply_json)),
 PRIMARY KEY(execution_id,call_key)
) STRICT;
CREATE TRIGGER code_store_call_immutable BEFORE UPDATE ON code_store_call BEGIN SELECT RAISE(ABORT,'immutable store call'); END;
CREATE TRIGGER code_store_call_retained BEFORE DELETE ON code_store_call BEGIN SELECT RAISE(ABORT,'store call retained'); END;
CREATE TABLE run_recall (
 run_id TEXT NOT NULL REFERENCES run(run_id), step_index INTEGER NOT NULL,
 embedding_id TEXT NOT NULL, query TEXT NOT NULL, hits_json TEXT NOT NULL CHECK(json_valid(hits_json)),
 created_at INTEGER NOT NULL, PRIMARY KEY(run_id,step_index)
) STRICT;
CREATE TRIGGER run_recall_immutable BEFORE UPDATE ON run_recall BEGIN SELECT RAISE(ABORT,'immutable recall'); END;
CREATE TRIGGER run_recall_no_delete BEFORE DELETE ON run_recall BEGIN SELECT RAISE(ABORT,'immutable recall'); END;
CREATE TRIGGER run_recall_no_replace BEFORE INSERT ON run_recall WHEN EXISTS(SELECT 1 FROM run_recall WHERE run_id=new.run_id AND step_index=new.step_index) BEGIN SELECT RAISE(ABORT,'immutable recall'); END;
CREATE TABLE memory_mutation (
 sequence INTEGER PRIMARY KEY, event_id TEXT NOT NULL UNIQUE,
 agent_id TEXT NOT NULL, operation TEXT NOT NULL CHECK(operation IN('observe','remember','forget')),
 source_type TEXT NOT NULL, source_ref TEXT NOT NULL, payload TEXT NOT NULL,
 accepted_at INTEGER NOT NULL, applied_at INTEGER, failed_at INTEGER, last_error TEXT, attempts INTEGER NOT NULL DEFAULT 0,
 UNIQUE(operation,source_type,source_ref)
) STRICT;
CREATE INDEX memory_pending ON memory_mutation(sequence) WHERE applied_at IS NULL AND failed_at IS NULL;
CREATE TRIGGER memory_mutation_identity BEFORE UPDATE ON memory_mutation WHEN
 NEW.event_id!=OLD.event_id OR NEW.agent_id!=OLD.agent_id OR NEW.operation!=OLD.operation OR
 NEW.source_type!=OLD.source_type OR NEW.source_ref!=OLD.source_ref OR NEW.payload!=OLD.payload OR NEW.accepted_at!=OLD.accepted_at
 BEGIN SELECT RAISE(ABORT,'immutable memory event'); END;
CREATE TABLE memory_privacy (
 agent_id TEXT PRIMARY KEY, epoch INTEGER NOT NULL DEFAULT 0,
 history_floor INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE run_memory_epoch(run_id TEXT PRIMARY KEY REFERENCES run(run_id),epoch INTEGER NOT NULL) STRICT;
CREATE TRIGGER run_memory_epoch AFTER INSERT ON run BEGIN
 INSERT INTO run_memory_epoch VALUES(NEW.run_id,coalesce((SELECT epoch FROM memory_privacy WHERE agent_id=NEW.agent_id),0));
END;
CREATE TABLE context_compaction (
 run_id TEXT NOT NULL REFERENCES run(run_id), step_index INTEGER NOT NULL,
 policy_hash TEXT NOT NULL, input_hash TEXT NOT NULL, messages_json TEXT NOT NULL CHECK(json_valid(messages_json)),
 provenance_json TEXT NOT NULL CHECK(json_valid(provenance_json)), created_at INTEGER NOT NULL,
 PRIMARY KEY(run_id,step_index)
) STRICT;
CREATE TABLE run_context_policy(run_id TEXT PRIMARY KEY REFERENCES run(run_id),policy_json TEXT NOT NULL CHECK(json_valid(policy_json))) STRICT;
CREATE TABLE legacy_context_generation(generation_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id)) STRICT;
CREATE TRIGGER context_policy_immutable BEFORE UPDATE ON run_context_policy BEGIN SELECT RAISE(ABORT,'immutable context policy'); END;
CREATE TABLE skill_candidate (
 candidate_id TEXT PRIMARY KEY,agent_id TEXT NOT NULL,name TEXT NOT NULL,description TEXT NOT NULL,procedure TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN('correction','recovered_failure','success')),
 source_refs TEXT NOT NULL CHECK(json_valid(source_refs)),method_hash TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN('candidate','verified','promoted','rejected','retired')),
 created_at INTEGER NOT NULL,updated_at INTEGER NOT NULL,version INTEGER NOT NULL DEFAULT 1,
 UNIQUE(agent_id,name,method_hash)
) STRICT;
CREATE TABLE skill_verification (
 candidate_id TEXT NOT NULL REFERENCES skill_candidate(candidate_id),invocation_id TEXT NOT NULL REFERENCES tool_invocation(invocation_id),
 run_id TEXT NOT NULL REFERENCES run(run_id),method_hash TEXT NOT NULL,created_at INTEGER NOT NULL,
 PRIMARY KEY(candidate_id,invocation_id),UNIQUE(candidate_id,run_id)
) STRICT;
CREATE TRIGGER skill_candidate_transition BEFORE UPDATE ON skill_candidate WHEN
 NEW.version!=OLD.version+1 OR NEW.candidate_id!=OLD.candidate_id OR NEW.agent_id!=OLD.agent_id OR NEW.name!=OLD.name
 OR NEW.description!=OLD.description OR NEW.procedure!=OLD.procedure OR NEW.reason!=OLD.reason OR NEW.source_refs!=OLD.source_refs
 OR NEW.method_hash!=OLD.method_hash OR NEW.created_at!=OLD.created_at
 OR NOT ((OLD.status='candidate' AND NEW.status IN('candidate','verified','rejected')) OR (OLD.status='verified' AND NEW.status IN('verified','promoted','rejected')) OR (OLD.status='promoted' AND NEW.status='retired'))
 BEGIN SELECT RAISE(ABORT,'invalid skill lifecycle'); END;
CREATE TRIGGER compaction_immutable BEFORE UPDATE ON context_compaction BEGIN SELECT RAISE(ABORT,'immutable compaction'); END;
CREATE TRIGGER compaction_audit BEFORE DELETE ON context_compaction BEGIN SELECT RAISE(ABORT,'retain compaction'); END;
CREATE TRIGGER run_privacy_immutable BEFORE UPDATE ON run_memory_epoch BEGIN SELECT RAISE(ABORT,'immutable privacy epoch'); END;
CREATE TRIGGER run_privacy_audit BEFORE DELETE ON run_memory_epoch BEGIN SELECT RAISE(ABORT,'retain privacy epoch'); END;
CREATE TRIGGER memory_privacy_transition BEFORE UPDATE ON memory_privacy WHEN NEW.agent_id!=OLD.agent_id OR NEW.epoch!=OLD.epoch+1 OR NEW.history_floor<OLD.history_floor OR NEW.updated_at<OLD.updated_at BEGIN SELECT RAISE(ABORT,'invalid privacy transition'); END;
CREATE TRIGGER compaction_no_replace BEFORE INSERT ON context_compaction WHEN EXISTS(SELECT 1 FROM context_compaction WHERE run_id=NEW.run_id AND step_index=NEW.step_index) BEGIN SELECT RAISE(ABORT,'compaction exists'); END;
CREATE TRIGGER skill_candidate_audit BEFORE DELETE ON skill_candidate BEGIN SELECT RAISE(ABORT,'retain skill candidate'); END;
CREATE TRIGGER skill_verification_immutable BEFORE UPDATE ON skill_verification BEGIN SELECT RAISE(ABORT,'immutable skill verification'); END;
CREATE TRIGGER skill_verification_audit BEFORE DELETE ON skill_verification BEGIN SELECT RAISE(ABORT,'retain skill verification'); END;
CREATE UNIQUE INDEX one_main ON run(agent_id)
 WHERE kind='main' AND desired_state='running' AND status IN ('queued','running','waiting');
CREATE TABLE computer (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 computer_id TEXT NOT NULL UNIQUE,
 instance_epoch INTEGER NOT NULL CHECK(instance_epoch>=1),
 instance_json TEXT NOT NULL CHECK(json_valid(instance_json)),
 compatibility_json TEXT NOT NULL CHECK(json_valid(compatibility_json)),
 manifest_json TEXT NOT NULL CHECK(json_valid(manifest_json)),
 checkpoint_json TEXT CHECK(checkpoint_json IS NULL OR json_valid(checkpoint_json)),
 phase TEXT NOT NULL CHECK(phase IN ('restoring','ready','checkpointing','checkpointed')),
 execution_id TEXT REFERENCES code_execution(execution_id),
 execution_epoch INTEGER NOT NULL CHECK(execution_epoch>=1),
 version INTEGER NOT NULL CHECK(version>=1),
 CHECK(json_extract(instance_json,'$.computer_id')=computer_id AND json_extract(instance_json,'$.instance_epoch')=instance_epoch),
 CHECK((phase='checkpointed' AND execution_id IS NULL AND checkpoint_json IS NOT NULL) OR (phase!='checkpointed' AND execution_id IS NOT NULL))
) STRICT;
CREATE TRIGGER computer_version BEFORE UPDATE ON computer WHEN NEW.version!=OLD.version+1 OR NEW.computer_id!=OLD.computer_id OR NEW.instance_epoch<OLD.instance_epoch OR NEW.compatibility_json!=OLD.compatibility_json OR NEW.manifest_json!=OLD.manifest_json OR NOT(NEW.phase=OLD.phase OR (OLD.phase='restoring' AND NEW.phase IN ('ready','checkpointing')) OR (OLD.phase='ready' AND NEW.phase IN ('restoring','checkpointing')) OR (OLD.phase='checkpointing' AND NEW.phase IN ('checkpointed','restoring')) OR (OLD.phase='checkpointed' AND NEW.phase='restoring')) BEGIN SELECT RAISE(ABORT,'invalid Computer transition'); END;
CREATE TABLE computer_operation (
 operation_id TEXT PRIMARY KEY,
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 execution_epoch INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('ensure','idle')),
 request_json TEXT NOT NULL CHECK(json_valid(request_json)),
 previous_json TEXT CHECK(previous_json IS NULL OR json_valid(previous_json)),
 checkpoint_json TEXT CHECK(checkpoint_json IS NULL OR json_valid(checkpoint_json)),
 status TEXT NOT NULL CHECK(status IN ('accepted','completed','superseded')),
 UNIQUE(execution_id,execution_epoch,kind)
) STRICT;
CREATE TRIGGER computer_operation_frozen BEFORE UPDATE ON computer_operation WHEN NEW.operation_id!=OLD.operation_id OR NEW.execution_id!=OLD.execution_id OR NEW.execution_epoch!=OLD.execution_epoch OR NEW.kind!=OLD.kind OR NEW.request_json!=OLD.request_json OR NEW.previous_json IS NOT OLD.previous_json OR OLD.status!='accepted' BEGIN SELECT RAISE(ABORT,'frozen Computer operation'); END;
CREATE TRIGGER computer_operation_retained BEFORE DELETE ON computer_operation BEGIN SELECT RAISE(ABORT,'Computer operation retained'); END;
CREATE TABLE computer_use (
 execution_id TEXT PRIMARY KEY REFERENCES code_execution(execution_id),
 state_json TEXT NOT NULL CHECK(json_valid(state_json)),
 version INTEGER NOT NULL CHECK(version>=1)
) STRICT;
CREATE TRIGGER computer_use_version BEFORE UPDATE ON computer_use
 WHEN NEW.execution_id!=OLD.execution_id OR NEW.version!=OLD.version+1
 BEGIN SELECT RAISE(ABORT,'invalid Computer Use version'); END;
CREATE TABLE computer_lease_resume (
 execution_id TEXT PRIMARY KEY REFERENCES code_execution(execution_id),
 execution_epoch INTEGER NOT NULL CHECK(execution_epoch>=1)
) STRICT;
CREATE TABLE computer_file (
 computer_id TEXT NOT NULL REFERENCES computer(computer_id),
 path TEXT NOT NULL,
 agent_id TEXT NOT NULL,
 task_id TEXT,
 run_id TEXT NOT NULL REFERENCES run(run_id),
 PRIMARY KEY(computer_id,path)
) STRICT;
CREATE TABLE automation (
 automation_id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, instruction TEXT NOT NULL,
 trigger_type TEXT NOT NULL CHECK(trigger_type IN ('at','cron')), trigger_spec TEXT NOT NULL, timezone TEXT NOT NULL,
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)), next_fire_at INTEGER,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, version INTEGER NOT NULL CHECK(version>=1),
 schedule_version INTEGER NOT NULL DEFAULT 1, task_id TEXT UNIQUE REFERENCES task(task_id), below_value INTEGER, is_below INTEGER NOT NULL DEFAULT 0 CHECK(is_below IN (0,1)),
 last_observed_fire INTEGER NOT NULL DEFAULT 0
, intent_privacy_epoch INTEGER NOT NULL DEFAULT 0 CHECK(intent_privacy_epoch>=0), method_graph TEXT REFERENCES rsi_graph(revision), owner_frequency_json TEXT CHECK(owner_frequency_json IS NULL OR json_valid(owner_frequency_json)), owner_local_json TEXT CHECK(owner_local_json IS NULL OR json_valid(owner_local_json)), presentation_json TEXT CHECK(presentation_json IS NULL OR json_valid(presentation_json))) STRICT;
CREATE INDEX automation_due ON automation(next_fire_at) WHERE enabled=1 AND next_fire_at IS NOT NULL;
CREATE TRIGGER automation_version BEFORE UPDATE ON automation WHEN NEW.version!=OLD.version+1 OR NEW.automation_id!=OLD.automation_id OR NEW.agent_id!=OLD.agent_id OR NEW.created_at!=OLD.created_at
BEGIN SELECT RAISE(ABORT,'invalid automation version'); END;
CREATE TABLE automation_fire (
 event_id TEXT PRIMARY KEY, automation_id TEXT NOT NULL REFERENCES automation(automation_id), schedule_version INTEGER NOT NULL,
 fire_at INTEGER NOT NULL, instruction TEXT NOT NULL, below_value INTEGER, state TEXT NOT NULL CHECK(state IN ('pending','admitted','skipped')),
 root_run_id TEXT UNIQUE REFERENCES run(run_id), observed_value INTEGER, notify INTEGER NOT NULL DEFAULT 0 CHECK(notify IN (0,1)), method_graph TEXT REFERENCES rsi_graph(revision), task_label_managed INTEGER CHECK(task_label_managed IS NULL OR task_label_managed IN (0,1)), task_label_graph TEXT REFERENCES rsi_graph(revision), task_title TEXT,
 UNIQUE(automation_id,schedule_version,fire_at)
) STRICT;
CREATE INDEX automation_pending ON automation_fire(fire_at) WHERE state='pending';
CREATE TABLE automation_request (
 agent_id TEXT NOT NULL, request_key TEXT NOT NULL, request_hash TEXT NOT NULL, result_json TEXT NOT NULL CHECK(json_valid(result_json)),
 PRIMARY KEY(agent_id,request_key)
) STRICT;
CREATE TRIGGER automation_request_immutable BEFORE UPDATE ON automation_request BEGIN SELECT RAISE(ABORT,'immutable automation receipt'); END;
CREATE TRIGGER automation_no_delete BEFORE DELETE ON automation BEGIN SELECT RAISE(ABORT,'automation audit retained'); END;
CREATE TRIGGER automation_fire_transition BEFORE UPDATE ON automation_fire WHEN
 NEW.event_id!=OLD.event_id OR NEW.automation_id!=OLD.automation_id OR NEW.schedule_version!=OLD.schedule_version
 OR NEW.fire_at!=OLD.fire_at OR NEW.instruction!=OLD.instruction OR NEW.below_value IS NOT OLD.below_value
 OR (OLD.state!='pending' AND NEW.state!=OLD.state) OR (OLD.root_run_id IS NOT NULL AND NEW.root_run_id IS NOT OLD.root_run_id)
 OR (OLD.observed_value IS NOT NULL AND (NEW.observed_value IS NOT OLD.observed_value OR NEW.notify!=OLD.notify))
 BEGIN SELECT RAISE(ABORT,'invalid automation fire transition'); END;
CREATE TRIGGER automation_fire_no_delete BEFORE DELETE ON automation_fire BEGIN SELECT RAISE(ABORT,'automation fire audit retained'); END;
CREATE TRIGGER automation_intent_privacy_immutable BEFORE UPDATE ON automation
 WHEN NEW.intent_privacy_epoch!=OLD.intent_privacy_epoch
 BEGIN SELECT RAISE(ABORT,'immutable automation intent privacy'); END;
CREATE TABLE channel_binding (
 binding_id TEXT PRIMARY KEY, channel TEXT NOT NULL CHECK(channel IN ('web','feishu')),
 subject TEXT NOT NULL, destination TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 version INTEGER NOT NULL CHECK(version>=1), UNIQUE(channel,subject,destination)
) STRICT;
CREATE TRIGGER channel_binding_transition BEFORE UPDATE ON channel_binding WHEN
 NEW.version!=OLD.version+1 OR NEW.binding_id!=OLD.binding_id OR NEW.channel!=OLD.channel OR NEW.subject!=OLD.subject OR NEW.destination!=OLD.destination
 BEGIN SELECT RAISE(ABORT,'invalid binding change'); END;
CREATE TRIGGER channel_binding_retained BEFORE DELETE ON channel_binding BEGIN SELECT RAISE(ABORT,'binding retained'); END;
CREATE TABLE channel_source (
 binding_id TEXT NOT NULL REFERENCES channel_binding(binding_id), source_id TEXT NOT NULL,
 request_key TEXT NOT NULL UNIQUE, content_hash TEXT NOT NULL,
 PRIMARY KEY(binding_id,source_id)
) STRICT;
CREATE TABLE channel_callback (
 channel TEXT NOT NULL, event_id TEXT NOT NULL, binding_id TEXT NOT NULL REFERENCES channel_binding(binding_id),
 source_id TEXT NOT NULL, content_hash TEXT NOT NULL, PRIMARY KEY(channel,event_id),
 FOREIGN KEY(binding_id,source_id) REFERENCES channel_source(binding_id,source_id)
) STRICT;
CREATE TABLE message_route (
 message_id TEXT PRIMARY KEY REFERENCES conversation_intent(message_id), binding_id TEXT NOT NULL REFERENCES channel_binding(binding_id)
, reply_source_id TEXT NOT NULL DEFAULT '' CHECK(length(reply_source_id)<=256)) STRICT;
CREATE TABLE channel_preference (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), channel TEXT NOT NULL CHECK(channel IN ('auto','tui','web','feishu')),
 binding_id TEXT REFERENCES channel_binding(binding_id), version INTEGER NOT NULL CHECK(version>=1)
) STRICT;
CREATE TRIGGER channel_preference_version BEFORE UPDATE ON channel_preference WHEN NEW.version!=OLD.version+1 BEGIN SELECT RAISE(ABORT,'preference CAS required'); END;
CREATE TABLE delivery_projection (
 delivery_id TEXT PRIMARY KEY REFERENCES delivery_request(delivery_id), envelope_hash TEXT NOT NULL,
 schema_version INTEGER NOT NULL, spec_json TEXT NOT NULL CHECK(json_valid(spec_json))
) STRICT;
CREATE TABLE channel_receipt (
 delivery_id TEXT NOT NULL REFERENCES delivery_request(delivery_id), part INTEGER NOT NULL,
 payload_hash TEXT NOT NULL, remote_id TEXT NOT NULL, PRIMARY KEY(delivery_id,part)
) STRICT;
CREATE TRIGGER channel_source_immutable BEFORE UPDATE ON channel_source BEGIN SELECT RAISE(ABORT,'immutable source'); END;
CREATE TRIGGER channel_source_retained BEFORE DELETE ON channel_source BEGIN SELECT RAISE(ABORT,'source retained'); END;
CREATE TRIGGER channel_callback_immutable BEFORE UPDATE ON channel_callback BEGIN SELECT RAISE(ABORT,'immutable callback'); END;
CREATE TRIGGER channel_callback_retained BEFORE DELETE ON channel_callback BEGIN SELECT RAISE(ABORT,'callback retained'); END;
CREATE TRIGGER message_route_immutable BEFORE UPDATE ON message_route BEGIN SELECT RAISE(ABORT,'immutable route'); END;
CREATE TRIGGER message_route_retained BEFORE DELETE ON message_route BEGIN SELECT RAISE(ABORT,'route retained'); END;
CREATE TRIGGER delivery_projection_immutable BEFORE UPDATE ON delivery_projection BEGIN SELECT RAISE(ABORT,'immutable projection'); END;
CREATE TRIGGER delivery_projection_retained BEFORE DELETE ON delivery_projection BEGIN SELECT RAISE(ABORT,'projection retained'); END;
CREATE TRIGGER channel_receipt_immutable BEFORE UPDATE ON channel_receipt BEGIN SELECT RAISE(ABORT,'immutable receipt'); END;
CREATE TRIGGER channel_receipt_retained BEFORE DELETE ON channel_receipt BEGIN SELECT RAISE(ABORT,'receipt retained'); END;
CREATE TABLE channel_resource (
 binding_id TEXT NOT NULL REFERENCES channel_binding(binding_id), source_id TEXT NOT NULL,
 resource_key TEXT NOT NULL, artifact_ref TEXT NOT NULL, PRIMARY KEY(binding_id,source_id,resource_key)
) STRICT;
CREATE TRIGGER channel_resource_immutable BEFORE UPDATE ON channel_resource BEGIN SELECT RAISE(ABORT,'immutable resource'); END;
CREATE TRIGGER channel_resource_retained BEFORE DELETE ON channel_resource BEGIN SELECT RAISE(ABORT,'resource retained'); END;
CREATE TRIGGER channel_binding_no_replace BEFORE INSERT ON channel_binding WHEN EXISTS(SELECT 1 FROM channel_binding WHERE binding_id=NEW.binding_id OR (channel=NEW.channel AND subject=NEW.subject AND destination=NEW.destination)) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_source_no_replace BEFORE INSERT ON channel_source WHEN EXISTS(SELECT 1 FROM channel_source WHERE request_key=NEW.request_key OR (binding_id=NEW.binding_id AND source_id=NEW.source_id)) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_callback_no_replace BEFORE INSERT ON channel_callback WHEN EXISTS(SELECT 1 FROM channel_callback WHERE channel=NEW.channel AND event_id=NEW.event_id) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER message_route_no_replace BEFORE INSERT ON message_route WHEN EXISTS(SELECT 1 FROM message_route WHERE message_id=NEW.message_id) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER delivery_projection_no_replace BEFORE INSERT ON delivery_projection WHEN EXISTS(SELECT 1 FROM delivery_projection WHERE delivery_id=NEW.delivery_id) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_receipt_no_replace BEFORE INSERT ON channel_receipt WHEN EXISTS(SELECT 1 FROM channel_receipt WHERE delivery_id=NEW.delivery_id AND part=NEW.part) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_resource_no_replace BEFORE INSERT ON channel_resource WHEN EXISTS(SELECT 1 FROM channel_resource WHERE binding_id=NEW.binding_id AND source_id=NEW.source_id AND resource_key=NEW.resource_key) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_preference_no_replace BEFORE INSERT ON channel_preference WHEN EXISTS(SELECT 1 FROM channel_preference WHERE singleton=NEW.singleton) BEGIN SELECT RAISE(ABORT,'channel identity retained'); END;
CREATE TRIGGER channel_preference_retained BEFORE DELETE ON channel_preference BEGIN SELECT RAISE(ABORT,'preference retained'); END;
CREATE INDEX event_outbox_live ON event_outbox(attempt_count,outbox_id) WHERE published_at IS NULL AND dead_at IS NULL;
CREATE TRIGGER run_context_initial BEFORE INSERT ON run WHEN
 coalesce(json_extract(NEW.checkpoint_json,'$.context_version'),0) NOT IN (0,2)
 OR json_type(NEW.checkpoint_json,'$.working_state') NOT IN ('null')
 BEGIN SELECT RAISE(ABORT,'invalid initial context'); END;
CREATE TRIGGER run_context_version BEFORE UPDATE ON run WHEN
 coalesce(json_extract(NEW.checkpoint_json,'$.context_version'),0) != coalesce(json_extract(OLD.checkpoint_json,'$.context_version'),0)
 BEGIN SELECT RAISE(ABORT,'immutable context version'); END;
CREATE TRIGGER run_working_state BEFORE UPDATE ON run WHEN
 json_type(NEW.checkpoint_json,'$.working_state') IS NOT NULL
 AND json_type(NEW.checkpoint_json,'$.working_state') != 'null'
 AND (
  coalesce(json_extract(NEW.checkpoint_json,'$.context_version'),0) != 2
  OR json_type(NEW.checkpoint_json,'$.working_state') != 'object'
  OR coalesce(json_type(NEW.checkpoint_json,'$.working_state.through'),'') != 'integer'
  OR json_extract(NEW.checkpoint_json,'$.working_state.through') <= 0
  OR json_extract(NEW.checkpoint_json,'$.working_state.through') > json_array_length(NEW.checkpoint_json,'$.messages')
  OR json_extract(NEW.checkpoint_json,'$.working_state.through') < coalesce(json_extract(OLD.checkpoint_json,'$.working_state.through'),0)
  OR length(coalesce(json_extract(NEW.checkpoint_json,'$.working_state.text'),'')) = 0
  OR coalesce(json_type(NEW.checkpoint_json,'$.working_state.source_refs'),'') != 'array'
  OR NOT EXISTS(SELECT 1 FROM artifact a WHERE a.artifact_ref=json_extract(NEW.checkpoint_json,'$.working_state.archive_ref') AND a.run_id=NEW.run_id AND a.visibility='run')
 )
 BEGIN SELECT RAISE(ABORT,'invalid working state'); END;
CREATE TRIGGER code_wrapper_terminal AFTER UPDATE OF status ON tool_invocation WHEN NEW.tool_name IN ('builtin__codemode__execute','builtin__codemode_execute','builtin__read','builtin__bash','builtin__edit','builtin__write') AND NEW.status IN ('succeeded','failed','cancelled','unknown') BEGIN
 UPDATE code_execution_state SET state=CASE WHEN NEW.status='succeeded' THEN 'completed' WHEN NEW.status='cancelled' THEN 'cancelled' ELSE 'failed' END,processed_wake_seq=wake_seq,result_ref=NEW.result_ref,error_json=NEW.error_json,claim_token=NULL,owner_run_token=NULL,claim_expires_at=0,updated_at=NEW.updated_at,version=version+1 WHERE execution_id=NEW.invocation_id;
END;
CREATE INDEX run_inspection_created ON run(agent_id,created_at DESC,run_id DESC);
CREATE INDEX run_inspection_status ON run(agent_id,status,created_at DESC,run_id DESC);
CREATE INDEX run_inspection_task ON run(task_id,created_at,run_id);
CREATE INDEX task_request_reference ON task_request(json_extract(receipt_json,'$.taskRef'),invocation_id);
CREATE INDEX run_observation_root ON run(root_run_id,created_at,run_id);
CREATE TABLE main_tool_protocol (
 run_id TEXT PRIMARY KEY REFERENCES run(run_id),
 version INTEGER NOT NULL DEFAULT 1 CHECK (version=1)
);
CREATE TRIGGER main_tool_protocol_initial BEFORE INSERT ON main_tool_protocol
 WHEN NOT EXISTS(SELECT 1 FROM run WHERE run_id=NEW.run_id AND kind='main' AND status='queued')
 BEGIN SELECT RAISE(ABORT,'invalid main tool protocol'); END;
CREATE TRIGGER main_tool_protocol_immutable BEFORE UPDATE ON main_tool_protocol
 BEGIN SELECT RAISE(ABORT,'immutable tool delivery protocol'); END;
CREATE TRIGGER main_tool_protocol_retained BEFORE DELETE ON main_tool_protocol
 BEGIN SELECT RAISE(ABORT,'immutable tool delivery protocol'); END;
CREATE TABLE github_watch (
 scope TEXT PRIMARY KEY, repository TEXT NOT NULL, pull_number INTEGER NOT NULL CHECK(pull_number>0),
 repository_id INTEGER, enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 intent_privacy_epoch INTEGER NOT NULL CHECK(intent_privacy_epoch>=0),
 state TEXT NOT NULL, failure_code TEXT NOT NULL DEFAULT '', head_sha TEXT NOT NULL DEFAULT '',
 last_attempt_at INTEGER, last_success_at INTEGER, version INTEGER NOT NULL CHECK(version>=1)
, selected_interval_seconds INTEGER
 CHECK(selected_interval_seconds IS NULL OR selected_interval_seconds BETWEEN 5 AND 3600)) STRICT;
CREATE TRIGGER github_watch_version BEFORE UPDATE ON github_watch WHEN
 NEW.version!=OLD.version+1 OR NEW.scope!=OLD.scope OR NEW.repository!=OLD.repository OR NEW.pull_number!=OLD.pull_number
 BEGIN SELECT RAISE(ABORT,'invalid GitHub watch change'); END;
CREATE TRIGGER github_watch_retained BEFORE DELETE ON github_watch BEGIN SELECT RAISE(ABORT,'GitHub watch retained'); END;
CREATE TABLE github_observation (
 sequence INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL REFERENCES github_watch(scope),
 event_key TEXT NOT NULL, kind TEXT NOT NULL, source_id INTEGER NOT NULL,
 content_json TEXT NOT NULL CHECK(json_valid(content_json)), received_at INTEGER NOT NULL,
 intent_privacy_epoch INTEGER NOT NULL CHECK(intent_privacy_epoch>=0), binding_generation INTEGER CHECK(binding_generation>=0), source_method_json TEXT
 CHECK(source_method_json IS NULL OR (json_valid(source_method_json)
 AND json_type(source_method_json,'$.graph_revision')='text'
 AND json_type(source_method_json,'$.recipe')='object')), UNIQUE(scope,event_key)
) STRICT;
CREATE INDEX github_observation_scope ON github_observation(scope,sequence);
CREATE TRIGGER github_observation_immutable BEFORE UPDATE ON github_observation BEGIN SELECT RAISE(ABORT,'immutable GitHub observation'); END;
CREATE TRIGGER github_observation_retained BEFORE DELETE ON github_observation BEGIN SELECT RAISE(ABORT,'GitHub observation retained'); END;
CREATE TABLE task_feedback (
 feedback_ref TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES task(task_id),
 task_epoch INTEGER NOT NULL CHECK(task_epoch>=1),
 privacy_epoch INTEGER NOT NULL CHECK(privacy_epoch>=0),
 kind TEXT NOT NULL CHECK(kind IN ('input','review')),
 prompt TEXT NOT NULL,
 source_message_id TEXT NOT NULL,
 artifact_refs TEXT NOT NULL CHECK(json_valid(artifact_refs)),
 status TEXT NOT NULL CHECK(status IN ('pending','superseded','answered')),
 created_at INTEGER NOT NULL,
 expires_at INTEGER NOT NULL CHECK(expires_at>created_at),
 response_message_id TEXT REFERENCES main_input(message_id), separate_kinds INTEGER NOT NULL DEFAULT 0 CHECK(separate_kinds IN (0,1)),
 CHECK((status='answered')=(response_message_id IS NOT NULL))
) STRICT;
CREATE INDEX task_feedback_task ON task_feedback(task_id);
CREATE UNIQUE INDEX task_feedback_response ON task_feedback(response_message_id) WHERE response_message_id IS NOT NULL;
CREATE TRIGGER task_feedback_identity BEFORE UPDATE ON task_feedback WHEN
 NEW.rowid!=OLD.rowid OR NEW.feedback_ref!=OLD.feedback_ref OR NEW.task_id!=OLD.task_id OR
 NEW.task_epoch!=OLD.task_epoch OR NEW.privacy_epoch!=OLD.privacy_epoch OR
 NEW.kind!=OLD.kind OR NEW.prompt!=OLD.prompt OR NEW.source_message_id!=OLD.source_message_id OR
 NEW.artifact_refs!=OLD.artifact_refs OR NEW.created_at!=OLD.created_at OR NEW.expires_at!=OLD.expires_at OR
 OLD.status!='pending' OR NEW.status NOT IN ('superseded','answered')
 BEGIN SELECT RAISE(ABORT,'immutable task feedback'); END;
CREATE TRIGGER task_feedback_no_delete BEFORE DELETE ON task_feedback
 BEGIN SELECT RAISE(ABORT,'task feedback audit retained'); END;
CREATE TRIGGER message_reply_source BEFORE INSERT ON message_route
 WHEN NEW.reply_source_id!='' AND NOT EXISTS(
  SELECT 1 FROM channel_source s JOIN channel_binding b USING(binding_id)
  WHERE s.binding_id=NEW.binding_id AND s.source_id=NEW.reply_source_id AND b.channel='feishu'
 ) BEGIN SELECT RAISE(ABORT,'reply source is not bound'); END;
CREATE TRIGGER run_desired_state BEFORE UPDATE ON run WHEN NEW.desired_state NOT IN
 ('running','task_paused','task_cancelled','memory_forgotten','github_revoked','github_user_superseded')
 OR (OLD.desired_state!='running' AND NEW.desired_state='running')
 BEGIN SELECT RAISE(ABORT,'invalid desired state'); END;
CREATE TABLE github_task_binding (
 scope TEXT PRIMARY KEY REFERENCES github_watch(scope), task_id TEXT NOT NULL REFERENCES task(task_id),
 task_epoch INTEGER NOT NULL, privacy_epoch INTEGER NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
 generation INTEGER NOT NULL CHECK(generation>=1), last_sequence INTEGER NOT NULL,
 version INTEGER NOT NULL CHECK(version>=1)
, rule_mode TEXT NOT NULL DEFAULT 'automatic'
 CHECK(rule_mode IN ('observe','automatic')), rule_event_kind TEXT NOT NULL DEFAULT ''
 CHECK(rule_event_kind IN ('','review_comment','review','check_run','issue_comment') AND (rule_mode='automatic' OR rule_event_kind!='')), rule_check_conclusion TEXT NOT NULL DEFAULT ''
 CHECK(rule_check_conclusion='' OR (rule_event_kind='check_run' AND rule_check_conclusion='failure'))) STRICT;
CREATE TRIGGER github_task_binding_retained BEFORE DELETE ON github_task_binding BEGIN SELECT RAISE(ABORT,'binding retained'); END;
CREATE TABLE github_task_followup (
 run_id TEXT PRIMARY KEY REFERENCES run(run_id), request_id TEXT NOT NULL UNIQUE,
 observation_sequence INTEGER NOT NULL UNIQUE REFERENCES github_observation(sequence),
 scope TEXT NOT NULL REFERENCES github_task_binding(scope), generation INTEGER NOT NULL,
 task_id TEXT NOT NULL REFERENCES task(task_id), task_epoch INTEGER NOT NULL, privacy_epoch INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN('assigned','continued','ignored')),
 continued_epoch INTEGER, created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX github_task_followup_scope ON github_task_followup(scope,state);
CREATE TRIGGER github_task_followup_identity BEFORE UPDATE ON github_task_followup WHEN
 NEW.run_id!=OLD.run_id OR NEW.request_id!=OLD.request_id OR NEW.observation_sequence!=OLD.observation_sequence OR NEW.scope!=OLD.scope OR
 NEW.generation!=OLD.generation OR NEW.task_id!=OLD.task_id OR NEW.task_epoch!=OLD.task_epoch OR NEW.privacy_epoch!=OLD.privacy_epoch OR NEW.created_at!=OLD.created_at OR
 OLD.state='ignored' OR (OLD.state='continued' AND NEW.state!='ignored')
 BEGIN SELECT RAISE(ABORT,'immutable GitHub followup identity'); END;
CREATE TRIGGER github_task_followup_retained BEFORE DELETE ON github_task_followup BEGIN SELECT RAISE(ABORT,'followup retained'); END;
CREATE TABLE task_code_environment (
 task_id TEXT PRIMARY KEY REFERENCES task(task_id), scope_hash TEXT NOT NULL, source_path TEXT NOT NULL,
 directory TEXT NOT NULL, baseline_path TEXT NOT NULL, baseline_hash TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL CHECK(status IN ('pending','ready','failed')), error_code TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE TRIGGER task_code_environment_identity BEFORE UPDATE ON task_code_environment
 WHEN NEW.task_id!=OLD.task_id OR NEW.scope_hash!=OLD.scope_hash OR NEW.source_path!=OLD.source_path
 OR NEW.directory!=OLD.directory OR NEW.baseline_path!=OLD.baseline_path
 OR (OLD.status='ready' AND (NEW.status!='ready' OR NEW.baseline_hash!=OLD.baseline_hash))
 BEGIN SELECT RAISE(ABORT,'immutable code workspace'); END;
CREATE TRIGGER task_code_environment_retained BEFORE DELETE ON task_code_environment BEGIN SELECT RAISE(ABORT,'code workspace retained'); END;
CREATE TABLE feishu_task_question (
 feedback_ref TEXT PRIMARY KEY REFERENCES task_feedback(feedback_ref),
 message_id TEXT NOT NULL UNIQUE REFERENCES message_route(message_id),
 binding_version INTEGER NOT NULL CHECK(binding_version>=1)
, review_url TEXT NOT NULL DEFAULT '') STRICT;
CREATE TRIGGER feishu_task_question_immutable BEFORE UPDATE ON feishu_task_question
 BEGIN SELECT RAISE(ABORT,'immutable Feishu Task question'); END;
CREATE TRIGGER feishu_task_question_retained BEFORE DELETE ON feishu_task_question
 BEGIN SELECT RAISE(ABORT,'Feishu Task question retained'); END;
CREATE TRIGGER feishu_task_question_no_replace BEFORE INSERT ON feishu_task_question
 WHEN EXISTS(SELECT 1 FROM feishu_task_question WHERE feedback_ref=NEW.feedback_ref OR message_id=NEW.message_id)
 BEGIN SELECT RAISE(ABORT,'Feishu Task question identity exists'); END;
CREATE TABLE dispatch_observation (
 generation_id TEXT NOT NULL REFERENCES model_generation(generation_id),
 attempt TEXT NOT NULL, phase TEXT NOT NULL CHECK(phase IN (
  'started','headers','error','first_body','first_text','first_tool_call','stream_terminal',
  'header_timeout','stream_idle_timeout','generation_deadline'
 )),
 occurred_at INTEGER NOT NULL, format TEXT NOT NULL, body_json TEXT CHECK(body_json IS NULL OR json_valid(body_json)),
 body_hash TEXT NOT NULL, omitted TEXT NOT NULL, http_status INTEGER NOT NULL, error_code TEXT NOT NULL,
 PRIMARY KEY(generation_id,attempt,phase)
) STRICT;
CREATE INDEX dispatch_observation_time ON dispatch_observation(generation_id,occurred_at,attempt);
CREATE TABLE ui_widget (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 run_id TEXT NOT NULL REFERENCES run(run_id),
 ui_ref TEXT NOT NULL UNIQUE,
 document_json TEXT NOT NULL CHECK(json_valid(document_json)),
 message_id TEXT REFERENCES conversation_intent(message_id) DEFERRABLE INITIALLY DEFERRED,
 created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX ui_widget_message ON ui_widget(message_id,created_at,invocation_id);
CREATE TRIGGER ui_widget_immutable BEFORE UPDATE ON ui_widget
WHEN NEW.invocation_id!=OLD.invocation_id OR NEW.run_id!=OLD.run_id OR NEW.ui_ref!=OLD.ui_ref OR NEW.document_json!=OLD.document_json OR NEW.created_at!=OLD.created_at OR OLD.message_id IS NOT NULL
BEGIN SELECT RAISE(ABORT,'UI artifact is immutable'); END;
CREATE TRIGGER agent_config_select_ready BEFORE UPDATE OF active_model_profile_id,setup_status ON agent_config
WHEN NEW.setup_status = 'ready' AND NOT EXISTS (
    SELECT 1 FROM model_profile p
    WHERE p.profile_id=NEW.active_model_profile_id AND p.status='ready' AND p.verified_at IS NOT NULL
      AND ((p.provider_kind='openai_account' AND EXISTS (
          SELECT 1 FROM auth_connection a JOIN account_registration r ON r.connection_id=a.connection_id
          WHERE a.connection_id=p.auth_connection_id AND a.auth_kind='chatgpt_oauth' AND a.status='connected'))
        OR (p.provider_kind!='openai_account' AND EXISTS (
          SELECT 1 FROM model_probe v WHERE v.profile_id=p.profile_id AND v.profile_version=p.version
            AND (p.auth_connection_id IS NULL OR EXISTS (
              SELECT 1 FROM auth_connection a WHERE a.connection_id=p.auth_connection_id
                AND a.status='connected' AND a.version=v.auth_version))))))
BEGIN SELECT RAISE(ABORT, 'active profile requires current authorization'); END;
CREATE TABLE ui_view_state (
 component_ref TEXT PRIMARY KEY,
 state_json TEXT NOT NULL CHECK(json_valid(state_json)),
 model_context_json TEXT NOT NULL CHECK(json_valid(model_context_json)),
 version INTEGER NOT NULL CHECK(version>0),
 updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE main_ui_context (
 message_id TEXT PRIMARY KEY REFERENCES main_input(message_id),
 context_json TEXT NOT NULL CHECK(json_valid(context_json))
) STRICT;
CREATE TABLE ui_action_request (
 message_id TEXT PRIMARY KEY REFERENCES main_input(message_id),
 component_ref TEXT NOT NULL,
 source_id TEXT NOT NULL UNIQUE,
 definition_hash TEXT NOT NULL CHECK(length(definition_hash)=64),
 tool_name TEXT NOT NULL,
 arguments_json TEXT NOT NULL CHECK(json_valid(arguments_json)),
 step_floor INTEGER,
 step_ceiling INTEGER,
 reply_message_id TEXT REFERENCES conversation_intent(message_id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE TRIGGER ui_view_state_version BEFORE UPDATE ON ui_view_state
WHEN NEW.component_ref!=OLD.component_ref OR NEW.version!=OLD.version+1
BEGIN SELECT RAISE(ABORT,'invalid UI state version'); END;
CREATE TRIGGER main_ui_context_immutable BEFORE UPDATE ON main_ui_context BEGIN SELECT RAISE(ABORT,'immutable UI input snapshot'); END;
CREATE TRIGGER main_ui_context_no_delete BEFORE DELETE ON main_ui_context BEGIN SELECT RAISE(ABORT,'UI input audit retained'); END;
CREATE TRIGGER ui_action_request_immutable BEFORE UPDATE ON ui_action_request
WHEN NEW.message_id!=OLD.message_id OR NEW.component_ref!=OLD.component_ref OR NEW.source_id!=OLD.source_id OR NEW.definition_hash!=OLD.definition_hash OR NEW.tool_name!=OLD.tool_name OR NEW.arguments_json!=OLD.arguments_json OR (OLD.step_floor IS NOT NULL AND NEW.step_floor IS NOT OLD.step_floor) OR (OLD.step_ceiling IS NOT NULL AND NEW.step_ceiling IS NOT OLD.step_ceiling) OR (OLD.reply_message_id IS NOT NULL AND NEW.reply_message_id IS NOT OLD.reply_message_id)
BEGIN SELECT RAISE(ABORT,'immutable UI action request'); END;
CREATE TRIGGER ui_action_request_no_delete BEFORE DELETE ON ui_action_request BEGIN SELECT RAISE(ABORT,'UI action audit retained'); END;
CREATE TABLE connected_apps (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 revision INTEGER NOT NULL CHECK(revision>0),
 document_json TEXT NOT NULL CHECK(json_valid(document_json))
) STRICT;
CREATE TABLE generation_cost_estimate (
 generation_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id),
 currency TEXT NOT NULL CHECK(length(currency)=3),
 estimated_micros INTEGER NOT NULL CHECK(estimated_micros>=0),
 price_json TEXT NOT NULL CHECK(json_valid(price_json)),
 source TEXT NOT NULL CHECK(length(source)>0)
) STRICT;
CREATE TRIGGER generation_cost_estimate_no_replace BEFORE INSERT ON generation_cost_estimate WHEN EXISTS(SELECT 1 FROM generation_cost_estimate WHERE generation_id=NEW.generation_id) BEGIN SELECT RAISE(ABORT,'estimate retained'); END;
CREATE TRIGGER generation_cost_estimate_no_update BEFORE UPDATE ON generation_cost_estimate BEGIN SELECT RAISE(ABORT,'immutable estimate'); END;
CREATE TRIGGER generation_cost_estimate_no_delete BEFORE DELETE ON generation_cost_estimate BEGIN SELECT RAISE(ABORT,'estimate retained'); END;
CREATE TABLE memory_generation (
 generation_id TEXT PRIMARY KEY,event_id TEXT NOT NULL REFERENCES memory_mutation(event_id),
 agent_id TEXT NOT NULL,privacy_epoch INTEGER NOT NULL,model_snapshot_id TEXT NOT NULL REFERENCES model_snapshot(snapshot_id),
 input_hash TEXT NOT NULL,request_sealed TEXT NOT NULL,result_sealed TEXT,
 status TEXT NOT NULL CHECK(status IN('pending','completed','failed')),
 owner_token TEXT NOT NULL,lease_until INTEGER NOT NULL,created_at INTEGER NOT NULL
, purpose TEXT NOT NULL DEFAULT 'facts' CHECK(purpose IN('facts','dream')), pass_index INTEGER NOT NULL DEFAULT 0) STRICT;
CREATE INDEX memory_generation_event ON memory_generation(event_id,created_at);
CREATE TABLE memory_semantic_receipt(event_id TEXT PRIMARY KEY REFERENCES memory_mutation(event_id),completed_at INTEGER NOT NULL) STRICT;
CREATE TABLE memory_cost_reservation (
 generation_id TEXT PRIMARY KEY REFERENCES memory_generation(generation_id),account_key TEXT NOT NULL,currency TEXT NOT NULL,
 reserved_micros INTEGER NOT NULL,actual_micros INTEGER,status TEXT NOT NULL CHECK(status IN('reserved','priced','usage_missing'))
) STRICT;
CREATE TABLE run_injected_memory(run_id TEXT PRIMARY KEY REFERENCES run(run_id),privacy_epoch INTEGER NOT NULL,content_sealed TEXT NOT NULL,created_at INTEGER NOT NULL) STRICT;
CREATE TRIGGER run_injected_memory_immutable BEFORE UPDATE ON run_injected_memory BEGIN SELECT RAISE(ABORT,'immutable injected memory'); END;
CREATE TRIGGER run_injected_memory_audit BEFORE DELETE ON run_injected_memory BEGIN SELECT RAISE(ABORT,'retain injected memory'); END;
CREATE TABLE memory_dream_step(event_id TEXT NOT NULL REFERENCES memory_mutation(event_id),pass_index INTEGER NOT NULL,status TEXT NOT NULL CHECK(status IN('pending','completed','failed')),finished INTEGER NOT NULL DEFAULT 0 CHECK(finished IN(0,1)),PRIMARY KEY(event_id,pass_index)) STRICT;
CREATE TABLE memory_dream_coverage(agent_id TEXT PRIMARY KEY,through_sequence INTEGER NOT NULL CHECK(through_sequence>=0),next_offset INTEGER NOT NULL DEFAULT 0 CHECK(next_offset>=0), worker_sequence INTEGER NOT NULL DEFAULT 0 CHECK(worker_sequence>=0), worker_offset INTEGER NOT NULL DEFAULT 0 CHECK(worker_offset>=0)) STRICT;
CREATE TABLE runtime_owner(singleton INTEGER PRIMARY KEY CHECK(singleton=1),user_id TEXT NOT NULL CHECK(length(user_id) BETWEEN 1 AND 128)) STRICT;
CREATE TRIGGER runtime_owner_immutable BEFORE UPDATE ON runtime_owner BEGIN SELECT RAISE(ABORT,'immutable runtime owner'); END;
CREATE TRIGGER runtime_owner_audit BEFORE DELETE ON runtime_owner BEGIN SELECT RAISE(ABORT,'retain runtime owner'); END;
CREATE TABLE memory_access(invocation_id TEXT NOT NULL REFERENCES tool_invocation(invocation_id),agent_id TEXT NOT NULL,source_ref TEXT NOT NULL,operation TEXT NOT NULL CHECK(operation IN('search','read')),created_at INTEGER NOT NULL,PRIMARY KEY(invocation_id,source_ref)) STRICT;
CREATE INDEX memory_access_ref ON memory_access(agent_id,source_ref,created_at);
CREATE TABLE memory_injection_access(run_id TEXT PRIMARY KEY REFERENCES run(run_id),memory_ref TEXT NOT NULL,created_at INTEGER NOT NULL) STRICT;
CREATE TABLE memory_dream_change(event_id TEXT NOT NULL REFERENCES memory_mutation(event_id),pass_index INTEGER NOT NULL,proposal_index INTEGER NOT NULL,memory_ref TEXT NOT NULL,layer TEXT NOT NULL,operation TEXT NOT NULL CHECK(operation IN('write','retire','unchanged')),PRIMARY KEY(event_id,pass_index,proposal_index)) STRICT;
CREATE TRIGGER memory_dream_change_immutable BEFORE UPDATE ON memory_dream_change BEGIN SELECT RAISE(ABORT,'immutable dream effect'); END;
CREATE TRIGGER memory_dream_change_audit BEFORE DELETE ON memory_dream_change BEGIN SELECT RAISE(ABORT,'retain dream effect'); END;
CREATE TRIGGER memory_access_immutable BEFORE UPDATE ON memory_access BEGIN SELECT RAISE(ABORT,'immutable memory access'); END;
CREATE TRIGGER memory_access_audit BEFORE DELETE ON memory_access BEGIN SELECT RAISE(ABORT,'retain memory access'); END;
CREATE TRIGGER memory_injection_access_immutable BEFORE UPDATE ON memory_injection_access BEGIN SELECT RAISE(ABORT,'immutable memory injection access'); END;
CREATE TRIGGER memory_injection_access_audit BEFORE DELETE ON memory_injection_access BEGIN SELECT RAISE(ABORT,'retain memory injection access'); END;
CREATE INDEX conversation_memory_page ON conversation_intent(json_extract(message_json,'$.conversation_id'),memory_created_at DESC,message_id DESC);
CREATE TRIGGER conversation_memory_time AFTER INSERT ON conversation_intent BEGIN UPDATE conversation_intent SET memory_created_at=coalesce(CAST(strftime('%s',substr(json_extract(NEW.message_json,'$.created_at'),1,19)||CASE WHEN substr(json_extract(NEW.message_json,'$.created_at'),-6,1) IN ('+','-') THEN substr(json_extract(NEW.message_json,'$.created_at'),-6) ELSE 'Z' END) AS INTEGER)*1000000 + CASE WHEN substr(json_extract(NEW.message_json,'$.created_at'),20,1)='.' THEN CAST(round(CAST(substr(json_extract(NEW.message_json,'$.created_at'),20) AS REAL)*1000000) AS INTEGER) ELSE 0 END,0) WHERE sequence=NEW.sequence; END;
CREATE TRIGGER conversation_memory_time_immutable BEFORE UPDATE OF memory_created_at ON conversation_intent WHEN OLD.memory_created_at<>0 AND NEW.memory_created_at<>OLD.memory_created_at BEGIN SELECT RAISE(ABORT,'immutable message time projection'); END;
CREATE TABLE rsi_package (
  digest TEXT PRIMARY KEY, plugin_id TEXT NOT NULL, version TEXT NOT NULL,
  manifest_json TEXT NOT NULL CHECK(json_valid(manifest_json)),
  UNIQUE(plugin_id,version)
);
CREATE TABLE rsi_graph (
  revision TEXT PRIMARY KEY, graph_json TEXT NOT NULL CHECK(json_valid(graph_json)),
  order_json TEXT NOT NULL CHECK(json_valid(order_json))
);
CREATE TABLE rsi_control (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1), active_graph TEXT REFERENCES rsi_graph(revision),
  epoch INTEGER NOT NULL, stopped INTEGER NOT NULL CHECK(stopped IN (0,1))
);
CREATE TABLE rsi_run (
  run_id TEXT PRIMARY KEY REFERENCES run(run_id), graph_revision TEXT REFERENCES rsi_graph(revision)
, managed_services_json TEXT NOT NULL DEFAULT '[]'
  CHECK(json_valid(managed_services_json) AND json_type(managed_services_json)='array'));
CREATE TABLE rsi_policy (policy_id TEXT PRIMARY KEY, policy_json TEXT NOT NULL CHECK(json_valid(policy_json)));
CREATE TABLE rsi_candidate (
  candidate_id TEXT PRIMARY KEY, candidate_json TEXT NOT NULL CHECK(json_valid(candidate_json)),
  target TEXT NOT NULL REFERENCES rsi_graph(revision), policy_id TEXT NOT NULL REFERENCES rsi_policy(policy_id)
);
CREATE TABLE rsi_decision (
  decision_id TEXT PRIMARY KEY, candidate_id TEXT NOT NULL REFERENCES rsi_candidate(candidate_id),
  target TEXT NOT NULL REFERENCES rsi_graph(revision), passed INTEGER NOT NULL CHECK(passed IN (0,1)),
  evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json))
);
CREATE TABLE rsi_activation (
  operation_id TEXT PRIMARY KEY, request_hash TEXT NOT NULL, receipt_json TEXT NOT NULL CHECK(json_valid(receipt_json))
);
CREATE TABLE rsi_quarantine (revision TEXT PRIMARY KEY REFERENCES rsi_graph(revision));
CREATE TABLE rsi_retired (digest TEXT PRIMARY KEY REFERENCES rsi_package(digest));
CREATE TABLE rsi_audit (
  sequence INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, reference TEXT NOT NULL,
  detail_json TEXT NOT NULL CHECK(json_valid(detail_json))
);
CREATE TABLE rsi_state (
  namespace TEXT PRIMARY KEY, plugin_id TEXT NOT NULL, format_version INTEGER NOT NULL,
  schema_hash TEXT NOT NULL, version INTEGER NOT NULL, value_json TEXT NOT NULL CHECK(json_valid(value_json))
);
CREATE TABLE rsi_call (
  run_id TEXT NOT NULL REFERENCES rsi_run(run_id), instance_id TEXT NOT NULL, operation_id TEXT NOT NULL,
  request_hash TEXT NOT NULL, state_version INTEGER NOT NULL,
  result_json TEXT CHECK(result_json IS NULL OR json_valid(result_json)),
  PRIMARY KEY(run_id,instance_id,operation_id)
);
CREATE TABLE rsi_event (
  event_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES rsi_run(run_id),
  stage TEXT NOT NULL, step INTEGER NOT NULL, reference TEXT NOT NULL,
  source_status TEXT NOT NULL, reason TEXT NOT NULL,
  input_json TEXT CHECK(input_json IS NULL OR json_valid(input_json)),
  status TEXT NOT NULL CHECK(status IN('pending','running','completed','failed')),
  token TEXT, lease_until INTEGER NOT NULL DEFAULT 0, error_code TEXT NOT NULL DEFAULT ''
);
CREATE INDEX rsi_event_pending ON rsi_event(status,lease_until);
CREATE TRIGGER rsi_run_immutable_delete BEFORE DELETE ON rsi_run BEGIN SELECT RAISE(ABORT,'immutable plugin binding'); END;
CREATE TRIGGER rsi_package_immutable_update BEFORE UPDATE ON rsi_package BEGIN SELECT RAISE(ABORT,'immutable plugin package'); END;
CREATE TRIGGER rsi_package_immutable_delete BEFORE DELETE ON rsi_package BEGIN SELECT RAISE(ABORT,'retained plugin package'); END;
CREATE TRIGGER rsi_graph_immutable_update BEFORE UPDATE ON rsi_graph BEGIN SELECT RAISE(ABORT,'immutable plugin graph'); END;
CREATE TRIGGER rsi_policy_immutable_update BEFORE UPDATE ON rsi_policy BEGIN SELECT RAISE(ABORT,'immutable plugin policy'); END;
CREATE TRIGGER rsi_policy_immutable_delete BEFORE DELETE ON rsi_policy BEGIN SELECT RAISE(ABORT,'retained plugin policy'); END;
CREATE TRIGGER rsi_candidate_immutable_update BEFORE UPDATE ON rsi_candidate BEGIN SELECT RAISE(ABORT,'immutable plugin candidate'); END;
CREATE TRIGGER rsi_decision_immutable_update BEFORE UPDATE ON rsi_decision BEGIN SELECT RAISE(ABORT,'immutable plugin decision'); END;
CREATE TRIGGER rsi_audit_immutable_update BEFORE UPDATE ON rsi_audit BEGIN SELECT RAISE(ABORT,'immutable plugin audit'); END;
CREATE TRIGGER rsi_audit_immutable_delete BEFORE DELETE ON rsi_audit BEGIN SELECT RAISE(ABORT,'immutable plugin audit'); END;
CREATE TRIGGER rsi_run_immutable_update BEFORE UPDATE ON rsi_run BEGIN SELECT RAISE(ABORT,'immutable plugin binding'); END;
CREATE TABLE recall_candidate_snapshot (
 run_id TEXT NOT NULL REFERENCES run(run_id), operation_id TEXT NOT NULL,
 request_hash TEXT NOT NULL, privacy_epoch INTEGER NOT NULL,
 sealed INTEGER NOT NULL CHECK(sealed IN(0,1)), key_ref TEXT NOT NULL,
 payload TEXT,
 created_at INTEGER NOT NULL,
 CHECK((sealed=0 AND key_ref='') OR (sealed=1 AND length(key_ref)>0)), PRIMARY KEY(run_id,operation_id)
) STRICT;
CREATE TRIGGER recall_candidate_identity BEFORE UPDATE ON recall_candidate_snapshot
 WHEN NEW.run_id!=OLD.run_id OR NEW.operation_id!=OLD.operation_id
 OR NEW.request_hash!=OLD.request_hash OR NEW.privacy_epoch!=OLD.privacy_epoch
 OR NEW.key_ref!=OLD.key_ref OR NEW.sealed!=OLD.sealed OR NEW.created_at!=OLD.created_at
 OR NEW.payload IS NOT NULL OR OLD.payload IS NULL
 BEGIN SELECT RAISE(ABORT,'immutable recall candidate snapshot'); END;
CREATE TRIGGER recall_candidate_no_delete BEFORE DELETE ON recall_candidate_snapshot
 BEGIN SELECT RAISE(ABORT,'retained recall candidate identity'); END;
CREATE TRIGGER recall_candidate_no_replace BEFORE INSERT ON recall_candidate_snapshot
 WHEN EXISTS(SELECT 1 FROM recall_candidate_snapshot WHERE run_id=NEW.run_id AND operation_id=NEW.operation_id)
 BEGIN SELECT RAISE(ABORT,'recall candidate identity exists'); END;
CREATE TABLE memory_policy_binding (
 event_id TEXT PRIMARY KEY REFERENCES memory_mutation(event_id),
 managed INTEGER NOT NULL CHECK(managed IN(0,1)),
 graph_revision TEXT REFERENCES rsi_graph(revision),
 CHECK(managed=1 OR graph_revision IS NULL)
) STRICT;
CREATE TRIGGER memory_policy_binding_once BEFORE UPDATE ON memory_policy_binding
 WHEN NEW.event_id!=OLD.event_id OR NEW.managed!=OLD.managed OR OLD.managed!=1
 OR OLD.graph_revision IS NOT NULL OR NEW.graph_revision IS NULL
 BEGIN SELECT RAISE(ABORT,'immutable memory policy selection'); END;
CREATE TRIGGER memory_policy_binding_no_delete BEFORE DELETE ON memory_policy_binding
 BEGIN SELECT RAISE(ABORT,'retained memory policy selection'); END;
CREATE TRIGGER memory_policy_binding_no_replace BEFORE INSERT ON memory_policy_binding
 WHEN EXISTS(SELECT 1 FROM memory_policy_binding WHERE event_id=NEW.event_id)
 BEGIN SELECT RAISE(ABORT,'memory policy selection exists'); END;
CREATE TABLE experience_policy_binding (
 candidate_id TEXT PRIMARY KEY REFERENCES skill_candidate(candidate_id),
 managed INTEGER NOT NULL CHECK(managed IN(0,1)),
 graph_revision TEXT REFERENCES rsi_graph(revision),
 required_runs INTEGER NOT NULL CHECK(required_runs BETWEEN 1 AND 128),
 introduction TEXT NOT NULL,
 original_procedure TEXT NOT NULL,
 CHECK((managed=0 AND graph_revision IS NULL) OR (managed=1 AND graph_revision IS NOT NULL))
) STRICT;
CREATE TRIGGER experience_policy_immutable BEFORE UPDATE ON experience_policy_binding BEGIN SELECT RAISE(ABORT,'immutable experience policy'); END;
CREATE TRIGGER experience_policy_retained BEFORE DELETE ON experience_policy_binding BEGIN SELECT RAISE(ABORT,'retain experience policy'); END;
CREATE TRIGGER experience_policy_no_replace BEFORE INSERT ON experience_policy_binding WHEN EXISTS(SELECT 1 FROM experience_policy_binding WHERE candidate_id=NEW.candidate_id) BEGIN SELECT RAISE(ABORT,'experience policy exists'); END;
CREATE TABLE task_feedback_policy_binding (
 feedback_ref TEXT PRIMARY KEY REFERENCES task_feedback(feedback_ref),
 graph_revision TEXT REFERENCES rsi_graph(revision),
 response_guidance TEXT NOT NULL
) STRICT;
CREATE TRIGGER task_feedback_policy_immutable BEFORE UPDATE ON task_feedback_policy_binding BEGIN SELECT RAISE(ABORT,'immutable feedback policy'); END;
CREATE TRIGGER task_feedback_policy_retained BEFORE DELETE ON task_feedback_policy_binding BEGIN SELECT RAISE(ABORT,'retain feedback policy'); END;
CREATE TRIGGER task_feedback_policy_no_replace BEFORE INSERT ON task_feedback_policy_binding WHEN EXISTS(SELECT 1 FROM task_feedback_policy_binding WHERE feedback_ref=NEW.feedback_ref) BEGIN SELECT RAISE(ABORT,'feedback policy exists'); END;
CREATE TABLE delegation_policy_binding (
 root_run_id TEXT PRIMARY KEY REFERENCES run_tree(root_run_id),
 graph_revision TEXT REFERENCES rsi_graph(revision),
 available INTEGER NOT NULL CHECK(available IN(0,1)),
 depth INTEGER NOT NULL CHECK(depth BETWEEN 0 AND 16),
 descendants INTEGER NOT NULL CHECK(descendants BETWEEN 0 AND 10000),
 instructions TEXT NOT NULL,
 CHECK((available=1 AND graph_revision IS NOT NULL) OR (available=0 AND graph_revision IS NULL AND depth=0 AND descendants=0))
) STRICT;
CREATE TRIGGER delegation_policy_immutable BEFORE UPDATE ON delegation_policy_binding BEGIN SELECT RAISE(ABORT,'immutable delegation policy'); END;
CREATE TRIGGER delegation_policy_retained BEFORE DELETE ON delegation_policy_binding BEGIN SELECT RAISE(ABORT,'retain delegation policy'); END;
CREATE TRIGGER delegation_policy_no_replace BEFORE INSERT ON delegation_policy_binding WHEN EXISTS(SELECT 1 FROM delegation_policy_binding WHERE root_run_id=NEW.root_run_id) BEGIN SELECT RAISE(ABORT,'delegation policy exists'); END;
CREATE TABLE code_description_reply (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 request_hash TEXT NOT NULL,
 reply_json TEXT NOT NULL CHECK(json_valid(reply_json)),
 PRIMARY KEY(execution_id,request_hash)
) STRICT;
CREATE TRIGGER code_description_immutable BEFORE UPDATE ON code_description_reply BEGIN SELECT RAISE(ABORT,'immutable code description'); END;
CREATE TRIGGER code_description_retained BEFORE DELETE ON code_description_reply BEGIN SELECT RAISE(ABORT,'retain code description'); END;
CREATE TRIGGER code_description_no_replace BEFORE INSERT ON code_description_reply WHEN EXISTS(SELECT 1 FROM code_description_reply WHERE execution_id=NEW.execution_id AND request_hash=NEW.request_hash) BEGIN SELECT RAISE(ABORT,'code description exists'); END;
CREATE TABLE file_method_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 driver_hash TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 source_hash TEXT,
 span_start INTEGER CHECK(span_start IS NULL OR span_start>=0)
) STRICT;
CREATE TRIGGER file_method_plan_immutable BEFORE UPDATE ON file_method_plan BEGIN SELECT RAISE(ABORT,'immutable file method'); END;
CREATE TRIGGER file_method_plan_retained BEFORE DELETE ON file_method_plan BEGIN SELECT RAISE(ABORT,'retain file method'); END;
CREATE TRIGGER file_method_plan_no_replace BEFORE INSERT ON file_method_plan WHEN EXISTS(SELECT 1 FROM file_method_plan WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'file method exists'); END;
CREATE TABLE shell_method_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 driver_hash TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 timeout_seconds INTEGER NOT NULL CHECK(timeout_seconds BETWEEN 1 AND 120),
 output_bytes INTEGER NOT NULL CHECK(output_bytes BETWEEN 1 AND 48000)
) STRICT;
CREATE TRIGGER shell_method_plan_immutable BEFORE UPDATE ON shell_method_plan BEGIN SELECT RAISE(ABORT,'immutable shell method'); END;
CREATE TRIGGER shell_method_plan_retained BEFORE DELETE ON shell_method_plan BEGIN SELECT RAISE(ABORT,'retain shell method'); END;
CREATE TRIGGER shell_method_plan_no_replace BEFORE INSERT ON shell_method_plan WHEN EXISTS(SELECT 1 FROM shell_method_plan WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'shell method exists'); END;
CREATE TABLE code_import_policy_binding (
 task_id TEXT PRIMARY KEY REFERENCES task_code_environment(task_id),
 managed INTEGER NOT NULL CHECK(managed IN (0,1)),
 scope_hash TEXT NOT NULL,
 graph_revision TEXT REFERENCES rsi_graph(revision),
 driver_hash TEXT,
 limits_json TEXT CHECK(limits_json IS NULL OR json_valid(limits_json)),
 CHECK((managed=0 AND graph_revision IS NULL AND driver_hash IS NULL AND limits_json IS NULL) OR (managed=1 AND ((graph_revision IS NULL AND driver_hash IS NULL AND limits_json IS NULL) OR (graph_revision IS NOT NULL AND driver_hash IS NOT NULL AND limits_json IS NOT NULL))))
) STRICT;
CREATE TRIGGER code_import_policy_immutable BEFORE UPDATE ON code_import_policy_binding WHEN NEW.task_id IS NOT OLD.task_id OR NEW.managed IS NOT OLD.managed OR NEW.scope_hash IS NOT OLD.scope_hash OR OLD.graph_revision IS NOT NULL OR OLD.managed=0 OR NEW.graph_revision IS NULL BEGIN SELECT RAISE(ABORT,'immutable import method'); END;
CREATE TRIGGER code_import_policy_retained BEFORE DELETE ON code_import_policy_binding BEGIN SELECT RAISE(ABORT,'retain import method'); END;
CREATE TRIGGER code_import_policy_no_replace BEFORE INSERT ON code_import_policy_binding WHEN EXISTS(SELECT 1 FROM code_import_policy_binding WHERE task_id=NEW.task_id) BEGIN SELECT RAISE(ABORT,'import method exists'); END;
CREATE TABLE code_report_method_binding (
 artifact_ref TEXT PRIMARY KEY REFERENCES artifact(artifact_ref),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 driver_hash TEXT NOT NULL,
 recipe_json TEXT NOT NULL CHECK(json_valid(recipe_json))
) STRICT;
CREATE TRIGGER code_report_method_immutable BEFORE UPDATE ON code_report_method_binding BEGIN SELECT RAISE(ABORT,'immutable report method'); END;
CREATE TRIGGER code_report_method_retained BEFORE DELETE ON code_report_method_binding BEGIN SELECT RAISE(ABORT,'retain report method'); END;
CREATE TRIGGER code_report_method_no_replace BEFORE INSERT ON code_report_method_binding WHEN EXISTS(SELECT 1 FROM code_report_method_binding WHERE artifact_ref=NEW.artifact_ref) BEGIN SELECT RAISE(ABORT,'report method exists'); END;
CREATE TABLE task_label_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 request_hash TEXT NOT NULL,
 title TEXT CHECK(title IS NULL OR length(title) BETWEEN 1 AND 80)
) STRICT;
CREATE TRIGGER task_label_plan_immutable BEFORE UPDATE ON task_label_plan
 WHEN NEW.invocation_id IS NOT OLD.invocation_id OR NEW.graph_revision IS NOT OLD.graph_revision
 OR NEW.request_hash IS NOT OLD.request_hash OR OLD.title IS NULL OR NEW.title IS NOT NULL
 BEGIN SELECT RAISE(ABORT,'immutable task label'); END;
CREATE TRIGGER task_label_plan_retained BEFORE DELETE ON task_label_plan
 BEGIN SELECT RAISE(ABORT,'retain task label'); END;
CREATE TRIGGER task_label_plan_no_replace BEFORE INSERT ON task_label_plan
 WHEN EXISTS(SELECT 1 FROM task_label_plan WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'task label exists'); END;
CREATE TABLE computer_action_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 request_hash TEXT NOT NULL,
 method TEXT NOT NULL,
 surface_kind TEXT NOT NULL CHECK(surface_kind IN ('','native','tab')),
 plan_hash TEXT NOT NULL,
 plan_json TEXT CHECK(plan_json IS NULL OR json_valid(plan_json) AND length(plan_json)<=1048576)
) STRICT;
CREATE TRIGGER computer_action_plan_immutable BEFORE UPDATE ON computer_action_plan
 WHEN NEW.invocation_id IS NOT OLD.invocation_id OR NEW.graph_revision IS NOT OLD.graph_revision
 OR NEW.request_hash IS NOT OLD.request_hash OR NEW.method IS NOT OLD.method
 OR NEW.surface_kind IS NOT OLD.surface_kind OR NEW.plan_hash IS NOT OLD.plan_hash
 OR OLD.plan_json IS NULL OR NEW.plan_json IS NOT NULL
 BEGIN SELECT RAISE(ABORT,'immutable Computer action'); END;
CREATE TRIGGER computer_action_plan_retained BEFORE DELETE ON computer_action_plan
 BEGIN SELECT RAISE(ABORT,'retain Computer action'); END;
CREATE TRIGGER computer_action_plan_no_replace BEFORE INSERT ON computer_action_plan
 WHEN EXISTS(SELECT 1 FROM computer_action_plan WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'Computer action exists'); END;
CREATE TABLE code_search_reply (
 execution_id TEXT NOT NULL REFERENCES code_execution(execution_id),
 request_hash TEXT NOT NULL,
 reply_json TEXT NOT NULL CHECK(json_valid(reply_json)),
 PRIMARY KEY(execution_id,request_hash)
) STRICT;
CREATE TRIGGER code_search_immutable BEFORE UPDATE ON code_search_reply BEGIN SELECT RAISE(ABORT,'immutable code search'); END;
CREATE TRIGGER code_search_retained BEFORE DELETE ON code_search_reply BEGIN SELECT RAISE(ABORT,'retain code search'); END;
CREATE TRIGGER code_search_no_replace BEFORE INSERT ON code_search_reply WHEN EXISTS(SELECT 1 FROM code_search_reply WHERE execution_id=NEW.execution_id AND request_hash=NEW.request_hash) BEGIN SELECT RAISE(ABORT,'code search exists'); END;
CREATE TRIGGER child_initial BEFORE INSERT ON run WHEN NEW.worker_position='child' AND NOT EXISTS(
 SELECT 1 FROM run p JOIN capability_snapshot pc ON pc.snapshot_id=p.capability_snapshot_id
 JOIN capability_snapshot cc ON cc.snapshot_id=NEW.capability_snapshot_id
 WHERE p.run_id=NEW.parent_run_id AND p.kind='worker' AND p.status='running' AND p.desired_state='running'
 AND p.task_id=NEW.task_id AND p.root_run_id=NEW.root_run_id AND p.task_epoch=NEW.task_epoch
 AND p.agent_id=NEW.agent_id AND p.conversation_id=NEW.conversation_id AND NEW.depth=p.depth+1
 AND p.model_snapshot_id=NEW.model_snapshot_id AND pc.can_spawn_agents=1
 AND cc.role='worker' AND cc.data_scope=pc.data_scope AND cc.agent_config_version=pc.agent_config_version
 AND cc.can_spawn_agents<=pc.can_spawn_agents AND cc.format_version=pc.format_version
 AND NOT EXISTS(SELECT child.value FROM json_each(cc.tools_json) child EXCEPT SELECT parent.value FROM json_each(pc.tools_json) parent WHERE parent.value IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM json_each(cc.tools_json) child WHERE (json_extract(child.value,'$.permission') NOT IN ('read_only','external_effect','artifact_write','spawn_agents') AND NOT (json_extract(child.value,'$.name')='builtin__memory_manage' AND json_extract(child.value,'$.permission')='memory_control' AND json_extract(child.value,'$.version')>=2)) OR json_extract(child.value,'$.name') GLOB 'builtin__task_*')
) BEGIN SELECT RAISE(ABORT,'invalid child inheritance'); END;
CREATE TABLE legacy_artifact_owner (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 control_epoch INTEGER NOT NULL CHECK(control_epoch>=0),
 run_count INTEGER NOT NULL CHECK(run_count>=0),
 artifact_count INTEGER NOT NULL CHECK(artifact_count>=0),
 CHECK(control_epoch>0 OR run_count>0 OR artifact_count>0)
) STRICT;
CREATE TRIGGER legacy_artifact_owner_immutable BEFORE UPDATE ON legacy_artifact_owner
 BEGIN SELECT RAISE(ABORT,'immutable legacy artifact owner'); END;
CREATE TRIGGER legacy_artifact_owner_retained BEFORE DELETE ON legacy_artifact_owner
 BEGIN SELECT RAISE(ABORT,'retain legacy artifact owner'); END;
CREATE TRIGGER legacy_artifact_owner_no_replace BEFORE INSERT ON legacy_artifact_owner
 BEGIN SELECT RAISE(ABORT,'legacy artifact owner is migration-only'); END;
CREATE TRIGGER artifact_semantic_immutable BEFORE UPDATE ON artifact
 WHEN NEW.method_graph IS NOT OLD.method_graph OR NEW.semantic_kind IS NOT OLD.semantic_kind
 BEGIN SELECT RAISE(ABORT,'immutable artifact semantics'); END;
CREATE TABLE run_artifact_request (
 run_id TEXT PRIMARY KEY REFERENCES run(run_id),
 retention_days INTEGER NOT NULL CHECK(retention_days BETWEEN 0 AND 3650),
 UNIQUE(run_id,retention_days)
) STRICT;
CREATE TRIGGER run_artifact_request_immutable BEFORE UPDATE ON run_artifact_request
 BEGIN SELECT RAISE(ABORT,'immutable artifact request'); END;
CREATE TRIGGER run_artifact_request_retained BEFORE DELETE ON run_artifact_request
 BEGIN SELECT RAISE(ABORT,'retain artifact request'); END;
CREATE TRIGGER run_artifact_request_no_replace BEFORE INSERT ON run_artifact_request
 WHEN EXISTS(SELECT 1 FROM run_artifact_request WHERE run_id=NEW.run_id)
 BEGIN SELECT RAISE(ABORT,'artifact request exists'); END;
CREATE TABLE run_artifact_recipe (
 run_id TEXT PRIMARY KEY REFERENCES run(run_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 requested_retention_days INTEGER NOT NULL CHECK(requested_retention_days BETWEEN 0 AND 3650),
 retention_days INTEGER NOT NULL CHECK(retention_days BETWEEN 1 AND 3650
   AND (requested_retention_days=0 OR retention_days=requested_retention_days)),
 media_kinds_json TEXT NOT NULL CHECK(json_valid(media_kinds_json)
   AND json_type(media_kinds_json)='array' AND json_array_length(media_kinds_json)<=3),
 overflow_name TEXT NOT NULL CHECK(length(overflow_name) BETWEEN 1 AND 255),
 overflow_media TEXT NOT NULL CHECK(length(overflow_media) BETWEEN 1 AND 128),
 stored_text TEXT NOT NULL CHECK(length(stored_text) BETWEEN 1 AND 1024),
 publish_text TEXT NOT NULL CHECK(length(publish_text) BETWEEN 1 AND 1024),
 FOREIGN KEY(run_id,requested_retention_days) REFERENCES run_artifact_request(run_id,retention_days)
) STRICT;
CREATE TRIGGER run_artifact_recipe_immutable BEFORE UPDATE ON run_artifact_recipe
 BEGIN SELECT RAISE(ABORT,'immutable artifact recipe'); END;
CREATE TRIGGER run_artifact_recipe_retained BEFORE DELETE ON run_artifact_recipe
 BEGIN SELECT RAISE(ABORT,'retain artifact recipe'); END;
CREATE TRIGGER run_artifact_recipe_no_replace BEFORE INSERT ON run_artifact_recipe
 WHEN EXISTS(SELECT 1 FROM run_artifact_recipe WHERE run_id=NEW.run_id)
 BEGIN SELECT RAISE(ABORT,'artifact recipe exists'); END;
CREATE TABLE ui_form_answer (
 form_id TEXT PRIMARY KEY CHECK(length(form_id)=64),
 source_message_id TEXT NOT NULL REFERENCES conversation_intent(message_id),
 source_run_id TEXT NOT NULL REFERENCES run(run_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 input_hash TEXT NOT NULL CHECK(length(input_hash)=71 AND substr(input_hash,1,7)='sha256:'),
 accepted_message_id TEXT NOT NULL UNIQUE REFERENCES main_input(message_id),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_form_answer_immutable BEFORE UPDATE ON ui_form_answer
 BEGIN SELECT RAISE(ABORT,'immutable accepted form answer'); END;
CREATE TRIGGER ui_form_answer_retained BEFORE DELETE ON ui_form_answer
 BEGIN SELECT RAISE(ABORT,'retain accepted form answer'); END;
CREATE TRIGGER ui_form_answer_no_replace BEFORE INSERT ON ui_form_answer
 WHEN EXISTS(SELECT 1 FROM ui_form_answer WHERE form_id=NEW.form_id)
 BEGIN SELECT RAISE(ABORT,'form answer exists'); END;
CREATE TABLE ui_plan_view_snapshot (
 invocation_id TEXT PRIMARY KEY REFERENCES ui_widget(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_plan_view_snapshot_immutable BEFORE UPDATE ON ui_plan_view_snapshot
 BEGIN SELECT RAISE(ABORT,'immutable UI plan view'); END;
CREATE TRIGGER ui_plan_view_snapshot_retained BEFORE DELETE ON ui_plan_view_snapshot
 BEGIN SELECT RAISE(ABORT,'retain UI plan view'); END;
CREATE TRIGGER ui_plan_view_snapshot_no_replace BEFORE INSERT ON ui_plan_view_snapshot
 WHEN EXISTS(SELECT 1 FROM ui_plan_view_snapshot WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'UI plan view exists'); END;
CREATE TABLE ui_cards_view_snapshot (
 invocation_id TEXT PRIMARY KEY REFERENCES ui_widget(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_cards_view_snapshot_immutable BEFORE UPDATE ON ui_cards_view_snapshot
 BEGIN SELECT RAISE(ABORT,'immutable UI cards view'); END;
CREATE TRIGGER ui_cards_view_snapshot_retained BEFORE DELETE ON ui_cards_view_snapshot
 BEGIN SELECT RAISE(ABORT,'retain UI cards view'); END;
CREATE TRIGGER ui_cards_view_snapshot_no_replace BEFORE INSERT ON ui_cards_view_snapshot
 WHEN EXISTS(SELECT 1 FROM ui_cards_view_snapshot WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'UI cards view exists'); END;
CREATE TABLE ui_table_view_snapshot (
 invocation_id TEXT PRIMARY KEY REFERENCES ui_widget(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_table_view_snapshot_immutable BEFORE UPDATE ON ui_table_view_snapshot
 BEGIN SELECT RAISE(ABORT,'immutable UI table view'); END;
CREATE TRIGGER ui_table_view_snapshot_retained BEFORE DELETE ON ui_table_view_snapshot
 BEGIN SELECT RAISE(ABORT,'retain UI table view'); END;
CREATE TRIGGER ui_table_view_snapshot_no_replace BEFORE INSERT ON ui_table_view_snapshot
 WHEN EXISTS(SELECT 1 FROM ui_table_view_snapshot WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'UI table view exists'); END;
CREATE TRIGGER automation_method_graph_version BEFORE UPDATE ON automation
 WHEN NEW.method_graph IS NOT OLD.method_graph
  AND NEW.schedule_version<=OLD.schedule_version
 BEGIN SELECT RAISE(ABORT,'schedule graph requires a new schedule version'); END;
CREATE TRIGGER automation_fire_method_immutable BEFORE UPDATE ON automation_fire
 WHEN NEW.method_graph IS NOT OLD.method_graph
 BEGIN SELECT RAISE(ABORT,'immutable fire policy binding'); END;
CREATE TRIGGER automation_owner_frequency_version BEFORE UPDATE ON automation
 WHEN NEW.owner_frequency_json IS NOT OLD.owner_frequency_json
  AND NEW.schedule_version<=OLD.schedule_version
 BEGIN SELECT RAISE(ABORT,'frequency facts require a new schedule version'); END;
CREATE TRIGGER automation_owner_local_version BEFORE UPDATE ON automation
 WHEN NEW.owner_local_json IS NOT OLD.owner_local_json
  AND NEW.schedule_version<=OLD.schedule_version
 BEGIN SELECT RAISE(ABORT,'local editor facts require a new schedule version'); END;
CREATE TRIGGER automation_presentation_version BEFORE UPDATE ON automation
 WHEN NEW.presentation_json IS NOT OLD.presentation_json
  AND NEW.schedule_version<=OLD.schedule_version
 BEGIN SELECT RAISE(ABORT,'presentation requires a new schedule version'); END;
CREATE TRIGGER automation_task_label_immutable BEFORE UPDATE ON automation_fire
 WHEN OLD.task_title IS NOT NULL AND (NEW.task_title IS NOT OLD.task_title OR NEW.task_label_graph IS NOT OLD.task_label_graph OR NEW.task_label_managed IS NOT OLD.task_label_managed)
 BEGIN SELECT RAISE(ABORT,'immutable accepted automation task title'); END;
CREATE TABLE ui_chart_view_snapshot (
 invocation_id TEXT PRIMARY KEY REFERENCES ui_widget(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_chart_view_snapshot_immutable BEFORE UPDATE ON ui_chart_view_snapshot
 BEGIN SELECT RAISE(ABORT,'immutable UI chart view'); END;
CREATE TRIGGER ui_chart_view_snapshot_retained BEFORE DELETE ON ui_chart_view_snapshot
 BEGIN SELECT RAISE(ABORT,'retain UI chart view'); END;
CREATE TRIGGER ui_chart_view_snapshot_no_replace BEFORE INSERT ON ui_chart_view_snapshot
 WHEN EXISTS(SELECT 1 FROM ui_chart_view_snapshot WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'UI chart view exists'); END;
CREATE TABLE ui_form_view_snapshot (
 invocation_id TEXT PRIMARY KEY REFERENCES ui_widget(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 result_json TEXT NOT NULL CHECK(json_valid(result_json))
) STRICT;
CREATE TRIGGER ui_form_view_snapshot_immutable BEFORE UPDATE ON ui_form_view_snapshot
 BEGIN SELECT RAISE(ABORT,'immutable UI form view'); END;
CREATE TRIGGER ui_form_view_snapshot_retained BEFORE DELETE ON ui_form_view_snapshot
 BEGIN SELECT RAISE(ABORT,'retain UI form view'); END;
CREATE TRIGGER ui_form_view_snapshot_no_replace BEFORE INSERT ON ui_form_view_snapshot
 WHEN EXISTS(SELECT 1 FROM ui_form_view_snapshot WHERE invocation_id=NEW.invocation_id)
 BEGIN SELECT RAISE(ABORT,'UI form view exists'); END;
CREATE TABLE generation_reference_rates (
 generation_id TEXT PRIMARY KEY REFERENCES model_generation(generation_id),
 graph_revision TEXT REFERENCES rsi_graph(revision),
 outcome TEXT NOT NULL CHECK(outcome IN ('known','unknown','unavailable')),
 rates_json TEXT NOT NULL CHECK(json_valid(rates_json)),
 CHECK((outcome='known')=(rates_json!='null'))
) STRICT;
CREATE TRIGGER generation_reference_rates_immutable BEFORE UPDATE ON generation_reference_rates
 BEGIN SELECT RAISE(ABORT,'immutable reference rates'); END;
CREATE TRIGGER generation_reference_rates_retained BEFORE DELETE ON generation_reference_rates
 BEGIN SELECT RAISE(ABORT,'retain reference rates'); END;
CREATE TRIGGER generation_reference_rates_no_replace BEFORE INSERT ON generation_reference_rates
 WHEN EXISTS(SELECT 1 FROM generation_reference_rates WHERE generation_id=NEW.generation_id)
 BEGIN SELECT RAISE(ABORT,'reference rates exist'); END;
CREATE TRIGGER model_generation_reference_rates_marker_immutable BEFORE UPDATE OF reference_rates_managed ON model_generation
 WHEN NEW.reference_rates_managed!=OLD.reference_rates_managed
 BEGIN SELECT RAISE(ABORT,'immutable reference rates marker'); END;
CREATE TABLE coding_check_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 candidate_sha256 TEXT NOT NULL CHECK(length(candidate_sha256)=64),
 environment_scope TEXT NOT NULL,
 driver_hash TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 timeout_seconds INTEGER NOT NULL CHECK(timeout_seconds BETWEEN 1 AND 120),
 output_bytes INTEGER NOT NULL CHECK(output_bytes BETWEEN 1 AND 48000)
) STRICT;
CREATE TRIGGER coding_check_plan_immutable BEFORE UPDATE ON coding_check_plan BEGIN SELECT RAISE(ABORT,'immutable check plan'); END;
CREATE TRIGGER coding_check_plan_retained BEFORE DELETE ON coding_check_plan BEGIN SELECT RAISE(ABORT,'retain check plan'); END;
CREATE TRIGGER coding_check_plan_no_replace BEFORE INSERT ON coding_check_plan WHEN EXISTS(SELECT 1 FROM coding_check_plan WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'check plan exists'); END;
CREATE TABLE coding_task_environment (
 task_id TEXT PRIMARY KEY REFERENCES task_code_environment(task_id),
 image_id TEXT NOT NULL,
 environment_sha256 TEXT NOT NULL CHECK(length(environment_sha256)=64),
 basis_json TEXT NOT NULL CHECK(json_valid(basis_json))
) STRICT;
CREATE TRIGGER coding_task_environment_immutable BEFORE UPDATE ON coding_task_environment BEGIN SELECT RAISE(ABORT,'immutable Task environment'); END;
CREATE TRIGGER coding_task_environment_retained BEFORE DELETE ON coding_task_environment BEGIN SELECT RAISE(ABORT,'retain Task environment'); END;
CREATE TRIGGER coding_task_environment_no_replace BEFORE INSERT ON coding_task_environment WHEN EXISTS(SELECT 1 FROM coding_task_environment WHERE task_id=NEW.task_id) BEGIN SELECT RAISE(ABORT,'Task environment exists'); END;
CREATE TABLE coding_project_plan (
 invocation_id TEXT PRIMARY KEY REFERENCES tool_invocation(invocation_id),
 graph_revision TEXT NOT NULL REFERENCES rsi_graph(revision),
 candidate_sha256 TEXT NOT NULL CHECK(length(candidate_sha256)=64),
 environment_scope TEXT NOT NULL,
 environment_sha256 TEXT NOT NULL CHECK(length(environment_sha256)=64),
 image_id TEXT NOT NULL,
 driver_hash TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 project_sha256 TEXT NOT NULL CHECK(length(project_sha256)=64),
 plan_json TEXT NOT NULL CHECK(json_valid(plan_json))
) STRICT;
CREATE TRIGGER coding_project_plan_immutable BEFORE UPDATE ON coding_project_plan BEGIN SELECT RAISE(ABORT,'immutable project plan'); END;
CREATE TRIGGER coding_project_plan_retained BEFORE DELETE ON coding_project_plan BEGIN SELECT RAISE(ABORT,'retain project plan'); END;
CREATE TRIGGER coding_project_plan_no_replace BEFORE INSERT ON coding_project_plan WHEN EXISTS(SELECT 1 FROM coding_project_plan WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'project plan exists'); END;
CREATE TABLE coding_project_resource (
 invocation_id TEXT PRIMARY KEY REFERENCES coding_project_plan(invocation_id),
 socket_path TEXT NOT NULL,
 directory TEXT NOT NULL,
 create_started INTEGER NOT NULL DEFAULT 0 CHECK(create_started IN (0,1)),
 creation_observed INTEGER NOT NULL DEFAULT 0 CHECK(creation_observed IN (0,1)),
 released INTEGER NOT NULL DEFAULT 0 CHECK(released IN (0,1)),
 next_cleanup_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TRIGGER coding_project_resource_identity BEFORE UPDATE ON coding_project_resource
 WHEN NEW.invocation_id!=OLD.invocation_id OR NEW.socket_path!=OLD.socket_path OR NEW.directory!=OLD.directory OR NEW.create_started<OLD.create_started OR NEW.creation_observed<OLD.creation_observed OR NEW.released<OLD.released
 BEGIN SELECT RAISE(ABORT,'immutable project resource identity'); END;
CREATE TRIGGER coding_project_resource_retained BEFORE DELETE ON coding_project_resource BEGIN SELECT RAISE(ABORT,'retain project resource'); END;
CREATE TRIGGER coding_project_resource_no_replace BEFORE INSERT ON coding_project_resource WHEN EXISTS(SELECT 1 FROM coding_project_resource WHERE invocation_id=NEW.invocation_id) BEGIN SELECT RAISE(ABORT,'project resource exists'); END;
CREATE UNIQUE INDEX task_feedback_pending ON task_feedback(task_id,kind) WHERE status='pending';
CREATE TRIGGER task_feedback_scope_immutable BEFORE UPDATE OF separate_kinds ON task_feedback
 WHEN NEW.separate_kinds!=OLD.separate_kinds
 BEGIN SELECT RAISE(ABORT,'immutable feedback scope'); END;
CREATE TRIGGER task_feedback_no_replace BEFORE INSERT ON task_feedback WHEN EXISTS(
 SELECT 1 FROM task_feedback WHERE feedback_ref=NEW.feedback_ref OR
 (task_id=NEW.task_id AND status='pending' AND NEW.status='pending'
  AND (kind=NEW.kind OR separate_kinds=0 OR NEW.separate_kinds=0)))
 BEGIN SELECT RAISE(ABORT,'task feedback identity exists'); END;
CREATE TABLE task_mailbox (
 address TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES task(task_id), task_epoch INTEGER NOT NULL,
 privacy_epoch INTEGER NOT NULL, closed_at INTEGER, created_at INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX task_mailbox_open ON task_mailbox(task_id) WHERE closed_at IS NULL;
CREATE TRIGGER task_mailbox_close_only BEFORE UPDATE ON task_mailbox WHEN
 OLD.closed_at IS NOT NULL OR NEW.closed_at IS NULL OR NEW.address!=OLD.address OR NEW.task_id!=OLD.task_id OR
 NEW.task_epoch!=OLD.task_epoch OR NEW.privacy_epoch!=OLD.privacy_epoch OR NEW.created_at!=OLD.created_at
 BEGIN SELECT RAISE(ABORT,'mailbox close only'); END;
CREATE TABLE task_mail_receipt (
 address TEXT NOT NULL REFERENCES task_mailbox(address), message_key TEXT NOT NULL, content_hash TEXT NOT NULL,
 artifact_ref TEXT NOT NULL UNIQUE REFERENCES artifact(artifact_ref), method_graph TEXT NOT NULL REFERENCES rsi_graph(revision), received_at INTEGER NOT NULL,
 PRIMARY KEY(address,message_key)
) STRICT;
CREATE TRIGGER task_mail_receipt_immutable BEFORE UPDATE ON task_mail_receipt BEGIN SELECT RAISE(ABORT,'immutable mail receipt'); END;
CREATE TRIGGER task_mail_receipt_no_delete BEFORE DELETE ON task_mail_receipt BEGIN SELECT RAISE(ABORT,'retain mail receipt'); END;
CREATE TRIGGER task_mail_receipt_no_replace BEFORE INSERT ON task_mail_receipt WHEN EXISTS(
 SELECT 1 FROM task_mail_receipt WHERE (address=NEW.address AND message_key=NEW.message_key) OR artifact_ref=NEW.artifact_ref
) BEGIN SELECT RAISE(ABORT,'mail receipt exists'); END;
CREATE TRIGGER github_task_binding_version BEFORE UPDATE ON github_task_binding WHEN
 NEW.version!=OLD.version+1 OR NEW.scope!=OLD.scope OR NEW.generation<OLD.generation
 BEGIN SELECT RAISE(ABORT,'invalid GitHub task binding'); END;
CREATE TABLE "github_rule_decision" (
 observation_sequence INTEGER PRIMARY KEY REFERENCES github_observation(sequence),
 task_id TEXT NOT NULL REFERENCES task(task_id),
 mode TEXT NOT NULL CHECK(mode IN('observe','automatic')),
 event_kind TEXT NOT NULL CHECK(event_kind IN('review_comment','review','check_run','issue_comment')),
 matched INTEGER NOT NULL CHECK(matched IN(0,1)),
 expected_check_conclusion TEXT NOT NULL DEFAULT '' CHECK(expected_check_conclusion='' OR (event_kind='check_run' AND expected_check_conclusion='failure')),
 actual_check_conclusion TEXT NOT NULL DEFAULT '' CHECK(actual_check_conclusion IN('','action_required','cancelled','failure','neutral','success','skipped','stale','timed_out','startup_failure','unknown'))
) STRICT;
CREATE TRIGGER github_rule_decision_immutable BEFORE UPDATE ON github_rule_decision
 BEGIN SELECT RAISE(ABORT,'immutable GitHub rule decision'); END;
CREATE TRIGGER github_rule_decision_retained BEFORE DELETE ON github_rule_decision
 BEGIN SELECT RAISE(ABORT,'GitHub rule decision retained'); END;
CREATE TABLE coding_draft_publication (
 approval TEXT PRIMARY KEY CHECK(length(approval)=64),
 task_id TEXT NOT NULL REFERENCES task(task_id),
 plan_json TEXT NOT NULL CHECK(json_valid(plan_json)),
 status TEXT NOT NULL CHECK(status IN ('planned','started','unknown','published')),
 head TEXT NOT NULL DEFAULT '', number INTEGER NOT NULL DEFAULT 0, url TEXT NOT NULL DEFAULT '',
 CHECK((status='published' AND length(head)=40 AND number>0 AND url!='') OR (status!='published' AND number=0 AND url=''))
) STRICT;
CREATE TRIGGER coding_draft_plan_immutable BEFORE UPDATE ON coding_draft_publication
WHEN NEW.approval!=OLD.approval OR NEW.task_id!=OLD.task_id OR NEW.plan_json!=OLD.plan_json OR (OLD.head!='' AND NEW.head!=OLD.head)
 OR OLD.status='published' OR (NEW.status!=OLD.status AND NOT ((OLD.status='planned' AND NEW.status='started') OR (OLD.status='started' AND NEW.status IN ('unknown','published')) OR (OLD.status='unknown' AND NEW.status='published')))
BEGIN SELECT RAISE(ABORT,'invalid coding draft transition'); END;
CREATE TABLE experience_verification_task (
 task_id TEXT PRIMARY KEY REFERENCES task(task_id),
 candidate_id TEXT NOT NULL REFERENCES skill_candidate(candidate_id),
 method_hash TEXT NOT NULL,
 request_key TEXT NOT NULL,
 review_version INTEGER NOT NULL CHECK(review_version>0),
 UNIQUE(candidate_id,request_key)
) STRICT;
CREATE TRIGGER experience_verification_task_immutable BEFORE UPDATE ON experience_verification_task
 BEGIN SELECT RAISE(ABORT,'immutable experience verification task'); END;
CREATE TRIGGER experience_verification_task_retained BEFORE DELETE ON experience_verification_task
 BEGIN SELECT RAISE(ABORT,'retain experience verification task'); END;
CREATE UNIQUE INDEX rsi_graph_abandon_operation ON rsi_audit(json_extract(detail_json,'$.operation_id'))
 WHERE kind='graph.abandoned';
CREATE TABLE rsi_retention (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  graph_seconds INTEGER NOT NULL CHECK(graph_seconds>=0),
  candidate_seconds INTEGER NOT NULL CHECK(candidate_seconds>=0)
);
CREATE TABLE rsi_graph_expiry (
  revision TEXT PRIMARY KEY REFERENCES rsi_graph(revision) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL,
  next_attempt INTEGER NOT NULL
);
CREATE INDEX rsi_graph_expiry_due ON rsi_graph_expiry(next_attempt,revision);
CREATE TABLE rsi_candidate_expiry (
  candidate_id TEXT PRIMARY KEY REFERENCES rsi_candidate(candidate_id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL
);
CREATE INDEX rsi_candidate_expiry_due ON rsi_candidate_expiry(expires_at,candidate_id);
CREATE INDEX rsi_graph_lifecycle ON rsi_audit(reference,sequence)
 WHERE kind IN('graph.prepared','graph.abandoned','graph.expired');
CREATE UNIQUE INDEX rsi_candidate_expired ON rsi_audit(reference) WHERE kind='candidate.expired';
CREATE INDEX rsi_candidate_target ON rsi_candidate(target);
CREATE INDEX rsi_candidate_baseline ON rsi_candidate(json_extract(candidate_json,'$.baseline'));
CREATE INDEX rsi_decision_candidate ON rsi_decision(candidate_id);
CREATE INDEX rsi_activation_target ON rsi_activation(json_extract(receipt_json,'$.graph_revision'));
CREATE INDEX rsi_activation_previous ON rsi_activation(json_extract(receipt_json,'$.previous_graph_revision'));
CREATE TRIGGER rsi_graph_immutable_delete BEFORE DELETE ON rsi_graph
 WHEN coalesce((SELECT kind FROM rsi_audit WHERE reference=OLD.revision
                AND kind IN('graph.prepared','graph.abandoned','graph.expired') ORDER BY sequence DESC LIMIT 1),'')
      NOT IN('graph.abandoned','graph.expired')
   OR EXISTS(SELECT 1 FROM rsi_activation WHERE json_extract(receipt_json,'$.graph_revision')=OLD.revision
                                            OR json_extract(receipt_json,'$.previous_graph_revision')=OLD.revision)
   OR EXISTS(SELECT 1 FROM rsi_candidate WHERE json_extract(candidate_json,'$.baseline')=OLD.revision)
 BEGIN SELECT RAISE(ABORT,'retained plugin graph'); END;
CREATE TABLE rsi_promotion (
  candidate_id TEXT PRIMARY KEY REFERENCES rsi_candidate(candidate_id) ON DELETE CASCADE,
  decision_id TEXT NOT NULL REFERENCES rsi_decision(decision_id) ON DELETE CASCADE,
  next_attempt INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX rsi_promotion_due ON rsi_promotion(next_attempt,candidate_id);
INSERT INTO channel_preference VALUES(1,'auto',NULL,1);
INSERT INTO connected_apps VALUES(1,1,json_object(
 'key_ref','', 'user_id','steward_'||lower(hex(randomblob(16))),
 'connections',json('[]')));
INSERT INTO rsi_control VALUES(1,NULL,0,0);
INSERT INTO rsi_retention VALUES(1,0,0);
