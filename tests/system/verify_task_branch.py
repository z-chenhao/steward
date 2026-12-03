#!/usr/bin/env python3
"""Real Web Task branching with deterministic model, approvals and effect ledger."""
import argparse
from contextlib import closing
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
from urllib.parse import urlencode

from feishu_sandbox import Sandbox
from verify_channels import ChannelHarness, ROOT, require
from verify_recall import Embeddings
from verify_tools import decide


BRANCH = 'steward.task-branch/1'
WORKBENCH = 'steward.web-workbench/1'
INSTRUCTION = 'F078_BRANCH_CONTINUE'


def rows(h, diagnostics=False):
    with closing(sqlite3.connect(h.root / 'data/state.db')) as db, db:
        db.row_factory = sqlite3.Row
        db.execute('BEGIN')
        queries = dict(
            tasks='SELECT * FROM task ORDER BY created_at',
            branches='SELECT * FROM task_branch ORDER BY task_id',
            instructions='SELECT * FROM task_instruction ORDER BY sequence',
            runs='SELECT run_id,task_id,status,task_epoch FROM run WHERE worker_position=\'root\' ORDER BY created_at',
            approvals='SELECT * FROM approval ORDER BY created_at',
            replies='SELECT DISTINCT task_ref,sequence,message_id,message_json,d.channel FROM task_branch_delivery JOIN delivery_request d USING(message_id) ORDER BY sequence',
            requests="SELECT g.run_id,g.step_index,g.request_json FROM model_generation g JOIN run r USING(run_id) WHERE r.worker_position='root' ORDER BY g.created_at",
            effects="SELECT i.invocation_id,r.task_id,i.status,i.attempt_count FROM tool_invocation i JOIN run r USING(run_id) WHERE i.tool_name='mcp__fixture__send' ORDER BY i.created_at",
        )
        if diagnostics:
            queries.update(
                generations="SELECT g.run_id,g.step_index,r.kind,g.request_json,g.result_json,g.error_code FROM model_generation g JOIN run r USING(run_id) ORDER BY g.created_at",
                receipts="SELECT tool_name,status,arguments_json,result_json,error_json FROM tool_invocation ORDER BY created_at",
            )
        return {key: [dict(row) for row in db.execute(query)] for key, query in queries.items()}


def ledger(h):
    with closing(sqlite3.connect(h.root / 'data/effect-ledger.db')) as db:
        return [row[0] for row in db.execute('SELECT result FROM effects ORDER BY result')]


def graph(h, revision, basis, include=True, variant=None):
    fixtures = ROOT / 'tests/fixtures/plugins'
    policy = json.loads((fixtures / 'task-control-policy.json').read_text())
    policy['id'] = revision
    policy['allowed_contracts'].append(WORKBENCH)
    policy['cases'].append(json.loads((ROOT / 'internal/rsi/builtin/web-workbench-owner-v1.0.10.json').read_text()))
    names = ['task-control', 'web-workbench']
    if include:
        names.append('task-branch')
        policy['allowed_contracts'].append(BRANCH)
        policy['cases'].append(dict(instance_id='task-branch', contract=BRANCH, input=dict(text_bytes=32),
                                    expected=dict(title='Alternate branch' if variant else 'Branched task', seed_bytes=24 if variant else 32)))
    bindings = []
    for name in names:
        source = variant if name == 'task-branch' and variant else h.binary.parent / 'plugins' / name
        installed = h.command('plugin', 'install', str(source))
        bindings.append(dict(instance_id=name, package_digest=installed['digest'], config={}, state_namespace=name, state_version=1))
    accepted = h.command('plugin', 'prepare', text=json.dumps(dict(protocol='steward-rsi-plugins/0.1', bindings=bindings)))['revision']
    h.command('plugin', 'policy', text=json.dumps(policy))
    h.command('plugin', 'propose', text=json.dumps(dict(candidate_id=revision, baseline=basis, target=accepted, policy_id=revision,
                                                       goal='Verify an independent Task branch method and the owner Workbench.')))
    decision = h.command('plugin', 'verify', revision, timeout=90)
    h.command('plugin', 'activate', text=json.dumps(dict(operation_id=revision, expected_graph_revision=basis,
                                                        target_graph_revision=accepted, decision_ref=decision['decision_ref'])))
    return accepted


def variant_package(h):
    source = h.root / 'alternate-branch-plugin'
    source.mkdir()
    original = ROOT / 'internal/plugin/taskbranch/plugin.go'
    alternate = source / 'alternate.go'
    alternate.write_text(original.read_text().replace('"1.0.0"', '"1.0.1"').replace('"Branched task"', '"Alternate branch"').replace('4096', '24'))
    overlay = source / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {str(original): str(alternate)}}))
    subprocess.run(['go', 'build', '-overlay', str(overlay), '-o', str(source / 'plugin'), './cmd/plugins/task-branch'],
                   cwd=ROOT, check=True, timeout=90)
    manifest = json.loads((ROOT / 'plugins/task-branch/steward.plugin.json').read_text())
    manifest['version'] = '1.0.1'
    (source / 'steward.plugin.json').write_text(json.dumps(manifest))
    h.command('plugin', 'seal', str(source))
    return source


def browser(h, target, original, sequence, original_root):
    env = h.env.copy()
    chrome = Path('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome')
    if chrome.exists():
        env['STEWARD_BROWSER_EXECUTABLE'] = str(chrome)
    result = subprocess.run(['node', str(ROOT / 'tests/system/task_branch_browser.mjs'), h.url, str(target),
                             original, str(sequence), INSTRUCTION, original_root], env=env, capture_output=True, text=True, timeout=65)
    require(result.returncode == 0, 'Actual browser branch flow: ' + result.stderr)
    return json.loads((target / 'browser.json').read_text())


def run(binary, evidence):
    evidence.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='steward-f078-') as tmp, Sandbox() as platform, closing(Embeddings()) as embeddings:
        h = ChannelHarness(binary, Path(tmp), platform, fixture='task-branch')
        try:
            h.env['STEWARD_MEMORY_KEY'] = 'S' * 32
            with h.config.open('a') as config:
                config.write('memory:\n  encryption_key_ref: env:STEWARD_MEMORY_KEY\n'
                             f'embedding:\n  provider: openai_compatible\n  endpoint: http://127.0.0.1:{embeddings.server.server_port}/v1\n'
                             '  model: semantic-fixture-v1\n  dimensions: 5\n')
            h.setup()
            baseline = graph(h, 'branch-v1', '')
            h.start()

            def message(key, text):
                h.http('/api/message', dict(source_id=key, content=[dict(type='text', text=text)]))

            def append(key, text, ref=None):
                args = json.dumps(dict(target='test@example.test', text=text))
                message(key, 'F078 append ' + ref + '\n' + args if ref else 'Delegate effect: ' + args)
                round_number = int(key.removeprefix('round-'))
                value = h.wait_state(lambda state: len(state['effects']) == round_number
                                     and len(state['approvals']) == round_number
                                     and state['approvals'][-1]['status'] == 'pending',
                                     'pending effect for ' + text, reader=lambda _: rows(h), timeout=30)
                return value['tasks'][0]['task_ref'], value['approvals'][-1]

            def result(marker):
                value = h.wait_state(lambda state: any(marker in reply['message_json'] for reply in state['replies']),
                                     'delivered Root report ' + marker, reader=lambda _: rows(h), timeout=30)
                return next(reply for reply in value['replies'] if marker in reply['message_json'])

            original, pending = append('round-1', 'F078_FIRST')
            decide(h, pending)
            result('F078_FIRST')
            _, pending = append('round-2', 'F078_SECOND', original)
            decide(h, pending)
            source = result('F078_SECOND')
            _, pending = append('round-3', 'F078_LATER', original)
            decide(h, pending)
            result('F078_LATER')
            _, original_pending = append('round-4', 'F078_PENDING', original)
            before = rows(h)
            before_effects = ledger(h)

            browser_data = browser(h, evidence.parent / 'browser', original, source['sequence'], before['runs'][1]['run_id'])
            branch = browser_data['location'].rsplit('/', 1)[-1]
            branch_report = result('Branch work finished.')
            ran = rows(h)
            require(len(ran['branches']) == 1 and branch_report['task_ref'] == branch and branch_report['channel'] == 'web', 'Branch did not get a separate Task and delivery')
            branch_task = next(row for row in ran['tasks'] if row['task_ref'] == branch)
            branch_record = ran['branches'][0]
            require(branch_record['source_message_id'] == source['message_id'] and branch_record['source_task_id'] == before['tasks'][0]['task_id'],
                    'Fork did not pin the exact selected reply')
            require(ran['tasks'][0] == before['tasks'][0] and ran['approvals'] == before['approvals'] and ledger(h) == before_effects,
                    'Branch advanced the original Task, its approval or its external effect')
            require(ran['effects'] == before['effects'] and branch_task['anchor_artifact_refs'] == '[]',
                    'Branch inherited a tool invocation or Artifact grant')
            own_runs = [r for r in ran['runs'] if r['task_id'] == branch_task['task_id']]
            require(len(own_runs) == 1 and own_runs[0]['status'] == 'completed', 'Expected exactly one independent completed Root')
            request = json.loads(next(item['request_json'] for item in ran['requests'] if item['run_id'] == own_runs[0]['run_id']))
            messages = request['messages']
            seed = [m for m in messages if (m.get('source') or {}).get('kind') == 'task_branch_source']
            require(len(seed) == 1 and seed[0]['origin'] == 'runtime' and 'F078_SECOND' in seed[0]['text'],
                    'Selected reply did not enter the frozen Root request as scoped evidence')
            require(messages[0]['role'] == 'system' and INSTRUCTION in messages[-1]['text'] and
                    not any(marker in json.dumps(messages) for marker in ('F078_FIRST', 'F078_LATER', 'F078_PENDING', 'recall_memory')),
                    'Root request crossed the selected boundary or changed message order')

            headers = {'Content-Type': 'application/x-www-form-urlencoded'}
            def post(path, form, expected=200):
                return h.http(path, urlencode(form).encode(), headers=headers, expected=expected)

            post('/task/branch', browser_data['form'])
            post('/task/branch/continue', browser_data['continuation'])
            require(rows(h)['branches'] == ran['branches'] and rows(h)['instructions'] == ran['instructions'], 'POST retry repeated a Task or instruction')
            post('/task/branch', {**browser_data['form'], 'sequence': '1'}, 409)
            post('/task/branch', {**browser_data['form'], 'task_ref': branch, 'source_id': 'a' * 32}, 409)
            require(rows(h)['branches'] == ran['branches'], 'Forged non-delivery or Task pair was accepted')

            decide(h, original_pending)
            result('F078_PENDING')
            _, pending = append('round-5', 'F078_ORIGINAL_CONTINUE', original)
            decide(h, pending)
            result('F078_ORIGINAL_CONTINUE')
            require(rows(h)['tasks'][1] == branch_task and len(ledger(h)) == 5, 'Continuation changed the branch or replayed an effect')

            alternate = graph(h, 'branch-v2', baseline, variant=variant_package(h))
            require('Alternate branch' in post('/task/branch', {**browser_data['form'], 'source_id': 'b' * 32}),
                    'Independent plugin did not choose the new title')
            alternate_state = rows(h)
            alternate_task = alternate_state['tasks'][-1]
            method = next(item for item in alternate_state['branches'] if item['task_id'] == alternate_task['task_id'])
            require(method['graph_revision'] == alternate and method['seed_bytes'] == 24 and
                    not any(item['task_id'] == alternate_task['task_id'] for item in alternate_state['runs']),
                    'Branch creation started a Run or did not retain the new plan')
            restored = graph(h, 'branch-rollback', alternate)
            require(restored == baseline, 'Rollback did not restore the original exact graph')
            require('Branched task' in post('/task/branch', {**browser_data['form'], 'source_id': 'c' * 32}),
                    'Rollback did not restore the original branch policy')
            graph(h, 'branch-off', restored, include=False)
            require('action="/task/branch"' not in h.http('/tasks/' + original), 'Deactivated policy still offers new branches')
            post('/task/branch', {**browser_data['form'], 'source_id': 'd' * 32}, 409)
            active_branch = h.http('/tasks/' + branch)
            require(f'#task-delivery-{source["sequence"]}"' in active_branch, 'Deactivation lost an accepted source link')
            historical_key = '2' * 32
            post('/task/branch/continue', {**browser_data['continuation'], 'source_id': historical_key, 'instruction': 'Continue accepted branch'})
            h.wait_state(lambda state: len([item for item in state['runs'] if item['task_id'] == branch_task['task_id']
                                             and item['status'] == 'completed']) == 2,
                         'existing branch resumed after policy deactivation', reader=lambda _: rows(h), timeout=30)

            post('/task/branch/continue', {**browser_data['continuation'], 'source_id': '3' * 32, 'instruction': 'F078_HOLD_BRANCH'})
            active = h.wait_state(lambda state: any(r['task_id'] == branch_task['task_id'] and r['status'] == 'running'
                                  and any(g['run_id'] == r['run_id'] for g in state['requests']) for r in state['runs']),
                                  'in-flight Root with frozen source', reader=lambda _: rows(h), timeout=30)
            in_flight = active['runs'][-1]['run_id']
            # Rebinding the source channel cannot silently restore a revoked seed.
            channels = h.command('channel', 'manage', text=json.dumps(dict(op='list')))
            source_channel = next(value for value in channels if value['channel'] == source['channel'])
            for enabled in (False, True):
                source_channel = h.command('channel', 'manage', text=json.dumps(dict(op='bind', channel=source_channel['channel'],
                                           subject=source_channel['subject'], destination=source_channel['destination'], enabled=enabled,
                                           version=source_channel['version'])))
            h.wait_state(lambda state: any(r['run_id'] == in_flight and r['status'] == 'cancelled' for r in state['runs']),
                         'in-flight Root cancelled when its source was withdrawn', reader=lambda _: rows(h), timeout=30)
            require('>Source reply unavailable</p>' in h.http('/tasks/' + branch), 'Channel withdrawal did not revoke the branch')
            post('/task/branch/continue', {**browser_data['continuation'], 'source_id': 'e' * 32}, 409)

            # A fresh authorized fork proves the independent Forget fence as well.
            off = h.command('plugin', 'status')['graph_revision']
            graph(h, 'branch-return', off)
            post('/task/branch', {**browser_data['form'], 'source_id': 'f' * 32})
            forget_branch = rows(h)['tasks'][-1]['task_ref']
            h.command('memory', 'manage', 'f078-forget', text=json.dumps(dict(operation='forget', category='health')))
            require('>Source reply unavailable</p>' in h.http('/tasks/' + forget_branch), 'Forget left a live source link')
            post('/task/branch/continue', {**browser_data['continuation'], 'task_ref': forget_branch, 'source_id': '0' * 32}, 409)
            post('/task/branch', {**browser_data['form'], 'source_id': '1' * 32}, 409)
            report = dict(original=original, branch=branch, source_sequence=source['sequence'], root=own_runs[0]['run_id'],
                          effects_before=before_effects, effects_after=ledger(h), graph=baseline, independent_graph=alternate,
                          browser=browser_data, checks=['three historical results and exact source', 'fork does not change original task or pending approval',
                          'first Root request is frozen at the selected reply', 'request replay deduplication and forged identities refused',
                          'independent continuation and no effect replay', 'managed dispatch, independent change, rollback and deactivation',
                          'channel withdrawal and Forget revoke branch continuations'])
            evidence.write_text(json.dumps(report, indent=2, ensure_ascii=False) + '\n')
        except RuntimeError:
            (evidence.parent / 'failure.json').write_text(json.dumps(rows(h, diagnostics=True), indent=2) + '\n')
            raise
        finally:
            h.cleanup()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path)
    parser.add_argument('--evidence', required=True, type=Path)
    args = parser.parse_args()
    run(args.binary.resolve(), args.evidence.resolve())
