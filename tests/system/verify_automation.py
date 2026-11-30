#!/usr/bin/env python3
"""Automation Launch/Doctor/Drive/Evidence/Cleanup over real CLI and Actor."""
import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
from contextlib import closing
import sqlite3
import tempfile

from verify_main import MainHarness, require

FIXTURE = Path(__file__).resolve().parents[2] / 'tests/fixtures/automation-v1.json'

class Harness(MainHarness):
    now = '2026-10-15T12:00:00+08:00'

    def args(self, *args):
        return super().args('-test-automation-now', self.now, *args)

    def manage(self, key, **q):
        result = self.command('automation', 'manage', key, text=json.dumps(q))
        require(not result.get('error'), 'Automation request failed: ' + repr(result))
        return json.loads(result['text'])

    def automations(self):
        return json.loads(self.command('automation', 'list')['text'])

    def evidence(self):
        value = self.state()
        with closing(sqlite3.connect(Path(self.env['STEWARD_DATA_ROOT']) / 'state.db')) as db, db:
            db.row_factory = sqlite3.Row
            for table in ('automation', 'automation_fire', 'task', 'task_update', 'task_instruction', 'tool_invocation', 'main_inbox', 'memory_privacy'):
                value[table] = [dict(row) for row in db.execute('SELECT * FROM ' + table)]
            value['automation_inbox'] = [dict(row) for row in db.execute("SELECT * FROM event_inbox WHERE consumer='automation_actor'")]
        return value


class MemoryHarness(Harness):
    def args(self, *args):
        return super().args('-config', str(self.root / 'config.yaml'), *args)

    def setup(self):
        (self.root / 'config.yaml').write_text('version: 1\nmemory:\n  encryption_key_ref: env:STEWARD_MEMORY_KEY\n')
        self.env['STEWARD_MEMORY_KEY'] = 'S' * 32  # Explicit disposable fixture key.
        return super().setup()


def first_fire_forget(h, *, persist_before_forget):
    """Drive Forget before first admission, with either ordering of fire persistence."""
    marker = 'FORGOTTEN_FIRST_FIRE_HEALTH_CONTEXT'
    h.command('memory', 'manage', 'remember-health', text=json.dumps(dict(operation='remember', content='My sleep health detail is ' + marker)))
    h.command('memory', 'work')
    q = dict(operation='create', instruction='Review my health context: ' + marker, triggerType='at', triggerSpec='2026-10-20T08:00:00+08:00', timezone='Asia/Shanghai')
    receipt = h.manage('old-intent', **q)
    h.now = '2026-10-20T08:00:00+08:00'
    if persist_before_forget:
        h.command('automation', 'tick')
    before = h.evidence()
    require(not before['task'] and not before['runs'] and before['automation'][0]['task_id'] is None, 'first Task already exists')
    forget = h.command('memory', 'manage', 'forget-health', text=json.dumps(dict(operation='forget', category='health')))
    require(forget.get('accepted') is True, 'Forget not accepted')
    h.command('memory', 'work')
    with closing(sqlite3.connect(Path(h.env['STEWARD_DATA_ROOT']) / 'memory.db')) as db, db:
        db.row_factory = sqlite3.Row
        tombstones = [dict(row) for row in db.execute('SELECT memory_id,created_at,deleted_at FROM memory_record')]
    require(tombstones and all(row['deleted_at'] is not None for row in tombstones), 'health Memory not tombstoned')
    require(receipt == h.manage('old-intent', **q), 'create retry renewed receipt')
    fresh = h.send('fresh-after-forget', 'Fresh chat must still work')
    h.command('chat', 'work')
    after = h.evidence()
    require(not after['task'] and not [r for r in after['runs'] if r['kind'] == 'worker'], 'revoked first intent created Task or Worker')
    require(len(after['automation_fire']) == 1 and after['automation_fire'][0]['state'] == 'skipped' and not after['automation_fire'][0]['root_run_id'] and len(after['automation_inbox']) == 1, 'first fire not durably skipped')
    require(next(r for r in after['runs'] if r['run_id'] == fresh['run_id'])['status'] == 'completed' and len(after['deliveries']) == 1 and after['deliveries'][0]['status'] == 'sent', 'fresh Main blocked')
    require(after['automation'][0]['intent_privacy_epoch'] < after['memory_privacy'][0]['epoch'], 'old provenance renewed')
    h.command('chat', 'work')
    require(after == h.evidence(), 'restart retried revoked first fire')
    row = h.automations()[0]
    h.manage('edit-old', operation='update', automationRef=row['automationRef'], version=row['version'], instruction=q['instruction'], triggerType='at', triggerSpec='2026-10-22T08:00:00+08:00', timezone='Asia/Shanghai')
    h.manage('new-intent', operation='create', instruction='Fresh scheduled intent', triggerType='at', triggerSpec='2026-10-22T08:00:00+08:00', timezone='Asia/Shanghai')
    h.now = '2026-10-22T08:00:00+08:00'
    h.command('chat', 'work')
    final = h.evidence()
    old = next(a for a in final['automation'] if a['automation_id'] == before['automation'][0]['automation_id'])
    require(old['task_id'] is None and old['created_at'] == before['automation'][0]['created_at'] and old['intent_privacy_epoch'] == before['automation'][0]['intent_privacy_epoch'], 'audit/provenance changed or old intent renewed')
    require(len(final['task']) == 1 and len([r for r in final['runs'] if r['kind'] == 'worker' and r['status'] == 'completed']) == 1 and len(final['deliveries']) == 2 and all(d['status'] == 'sent' for d in final['deliveries']), 'new Automation blocked or old context revived')
    require(len(final['automation_inbox']) == 3 and len([f for f in final['automation_fire'] if f['state'] == 'skipped']) == 2 and not [f for f in final['automation_fire'] if f['state'] == 'pending'], 'fire disposition not durable')
    require(final['generations'] and all(marker not in g['request_json'] for g in final['generations']), 'forgotten marker reached model')
    h.command('chat', 'work')
    require(final == h.evidence(), 'restart repeated new intent')
    return dict(fire_persisted_before_forget=persist_before_forget, before_forget=before, memory_tombstones=tombstones, forget_receipt=forget, fresh_main_completed=after, fresh_automation_completed=final)


def list_after_forget(h):
    """Drive a fresh Main list Tool call without re-supplying revoked intent."""
    marker = 'FORGOTTEN_AUTOMATION_LIST_HEALTH_CONTEXT'
    h.command('memory', 'manage', 'remember-health', text=json.dumps(dict(operation='remember', content='My sleep health detail is ' + marker)))
    h.command('memory', 'work')
    q = dict(operation='create', instruction='Review my health context: ' + marker, triggerType='at', triggerSpec='2026-12-01T08:00:00+08:00', timezone='Asia/Shanghai', below=1800)
    receipt = h.manage('old-intent', **q)
    before = h.evidence()
    forget = h.command('memory', 'manage', 'forget-health', text=json.dumps(dict(operation='forget', category='health')))
    require(forget.get('accepted') is True, 'Forget not accepted')
    h.command('memory', 'work')
    with closing(sqlite3.connect(Path(h.env['STEWARD_DATA_ROOT']) / 'memory.db')) as db, db:
        db.row_factory = sqlite3.Row
        tombstones = [dict(row) for row in db.execute('SELECT memory_id,deleted_at FROM memory_record')]
    require(tombstones and all(row['deleted_at'] is not None for row in tombstones), 'health Memory not tombstoned')

    def list_main(key):
        fresh = h.send(key, 'Automation: ' + json.dumps(dict(operation='list')))
        h.command('chat', 'work')
        value = h.evidence()
        calls = [t for t in value['tool_invocation'] if t['run_id'] == fresh['run_id'] and t['tool_name'] == 'builtin__automation_manage']
        require(len(calls) == 1 and calls[0]['status'] == 'succeeded', 'real Main list Tool call missing')
        views = json.loads(json.loads(calls[0]['result_json'])['text'])
        old = next(v for v in views if v['automationRef'] == receipt['automationRef'])
        require(old['instruction'] == old['triggerType'] == old['triggerSpec'] == old['timezone'] == '' and 'nextFire' not in old and 'below' not in old, 'revoked intent fields exposed')
        require(old['enabled'] and old['version'] > 0, 'safe cancellation controls lost')
        require(all(marker not in g['request_json'] for g in value['generations']) and all(marker not in t['result_json'] for t in value['tool_invocation']), 'forgotten marker reached Tool/model')
        require(not value['task'] and not value['automation_fire'], 'list test reached admission')
        h.command('chat', 'work')
        require(value == h.evidence(), 'repeat drain changed state')
        return value, views

    first, views = list_main('list-after-forget')
    require(len(first['generations']) == 2 and len(views) == 1 and before['automation'] == first['automation'], 'list changed audit or Main call sequence')
    require(receipt == h.manage('old-intent', **q), 'receipt retry drift')
    row = views[0]
    h.manage('edit-old', operation='update', automationRef=row['automationRef'], version=row['version'], instruction=q['instruction'], triggerType='at', triggerSpec='2026-12-02T08:00:00+08:00', timezone='Asia/Shanghai', below=1700)
    h.manage('new-intent', operation='create', instruction='Fresh independent scheduled intent', triggerType='at', triggerSpec='2026-12-03T08:00:00+08:00', timezone='Asia/Shanghai', below=1600)
    second, views = list_main('list-fresh-and-revoked')
    new = next(v for v in views if v['automationRef'] != receipt['automationRef'])
    require(new['instruction'] == 'Fresh independent scheduled intent' and new['triggerType'] == 'at' and new['triggerSpec'] == '2026-12-03T08:00:00+08:00' and new['timezone'] == 'Asia/Shanghai' and new['below'] == 1600 and new.get('nextFire'), 'fresh Automation visibility changed')
    old = next(v for v in views if v['automationRef'] == receipt['automationRef'])
    h.send('cancel-revoked', 'Automation: ' + json.dumps(dict(operation='cancel', automationRef=old['automationRef'], version=old['version'])))
    h.command('chat', 'work')
    final = h.evidence()
    audit = next(a for a in final['automation'] if a['automation_id'] == receipt['automationRef'])
    require(not audit['enabled'] and audit['instruction'] == q['instruction'] and audit['intent_privacy_epoch'] == before['automation'][0]['intent_privacy_epoch'] and audit['created_at'] == before['automation'][0]['created_at'], 'safe cancellation failed or audit/provenance changed')
    require(not final['task'] and not final['automation_fire'] and all(marker not in g['request_json'] for g in final['generations']) and all(marker not in t['result_json'] for t in final['tool_invocation']), 'old context reentered execution')
    h.command('chat', 'work')
    require(final == h.evidence(), 'cancel restart changed state')
    return dict(before_forget=before, forget_receipt=forget, memory_tombstones=tombstones, first_list=first, edited_and_fresh_list=second, cancelled=final)


def run(binary):
    fixture = json.loads(FIXTURE.read_text())
    report = dict(version=1, fixture=fixture, scenarios={}, scope='Deterministic scheduling and notification fragments of GC-02/08/14, SC-05/12; no full M7 or model-quality score')
    with tempfile.TemporaryDirectory(prefix='steward-automation-') as folder:
        def scenario(name, action, harness=Harness):
            root = Path(folder) / name
            root.mkdir()
            h = harness(binary, root, fixture='automation')
            try:
                h.setup()
                report['scenarios'][name] = action(h)
            finally:
                h.cleanup()

        def goals(h):
            h.now = fixture['GC-02']['clock']
            q = dict(operation='create', instruction='Monthly goals review', triggerType='cron', triggerSpec=fixture['GC-02']['cron'], timezone='Asia/Shanghai')
            h.send('goals', 'Automation: ' + json.dumps(q))
            h.command('chat', 'work')
            rows = h.automations()
            require(len(rows) == 1 and rows[0]['nextFire'] == '2026-11-29T12:00:00Z', 'GC-02 first fire wrong')
            require(h.send('goals', 'Automation: ' + json.dumps(q)), 'duplicate ingress failed')
            h.command('chat', 'work')
            require(len(h.automations()) == 1, 'duplicate Automation')
            return h.evidence()
        scenario('GC-02', goals)

        def prices(h):
            q = dict(operation='create', instruction='Check HKG-CDG 2026-12-01 daily price; notify only a new entry below threshold.', triggerType='cron', triggerSpec='0 8 * * *', timezone='Asia/Shanghai', below=1800)
            receipt = h.manage('prices', **q)
            require(receipt == h.manage('prices', **q), 'create retry changed receipt')
            require(h.automations()[0]['nextFire'] == '2026-10-16T00:00:00Z', 'first price fire')
            states = []
            for day in fixture['GC-14']['prices']:
                h.now = day + 'T08:00:00+08:00'
                h.command('automation', 'tick')
                h.command('automation', 'tick')
                before = h.evidence()
                require(len(before['automation_fire']) == len(states)+1, 'duplicate day')
                h.command('chat', 'work')
                value = h.evidence()
                roots = [r for r in value['runs'] if r['kind']=='worker']
                require(len(roots) == len(states)+1, 'wrong Root count')
                previous_roots = {r['run_id'] for r in before['runs']}
                root_id = next(r['run_id'] for r in roots if r['run_id'] not in previous_roots)
                observations = [call for call in value['tool_invocation'] if call['run_id'] == root_id]
                require(len(observations) == 2 and all(
                    call['tool_name'] == 'builtin__automation_observe' and call['status'] == 'succeeded'
                    and json.loads(call['arguments_json']) == {'value': fixture['GC-14']['prices'][day]}
                    for call in observations), day + ' must record two successful observations')
                require(value['task'][0]['status']=='active' and value['task'][0]['completion_policy']=='ongoing', 'monitor Task completed')
                h.command('chat', 'work')
                require(value == h.evidence(), 'repeat drain changed state')
                states.append(value)
            final = states[-1]
            notices = [f['fire_at'] for f in final['automation_fire'] if f['notify']]
            expected = [f['fire_at'] for f in final['automation_fire'] if any(d in datetime.fromtimestamp(f['fire_at']/1e6, timezone.utc).isoformat() for d in fixture['GC-14']['notify_dates'])]
            require(notices == expected and len(notices)==2 and len(final['task_update'])==2, 'GC-14 must notify only Oct18/Oct21')
            row = h.automations()[0]
            h.manage('cancel', operation='cancel', automationRef=row['automationRef'], version=row['version'])
            h.now = '2026-11-01T08:00:00+08:00'
            h.command('chat', 'work')
            after = h.evidence()
            require(len(after['runs'])==len(final['runs']), 'Run created after cancel')
            return dict(daily_states=states, after_cancel=after)
        scenario('GC-14', prices)

        def delayed_cancel(h):
            h.manage('one', operation='create', instruction='Wedding guest-count reminder', triggerType='at', triggerSpec='2026-10-20T08:00:00+08:00', timezone='Asia/Shanghai')
            h.now='2026-10-22T08:00:00+08:00'
            h.command('automation','tick')
            row=h.automations()[0]
            h.manage('stop',operation='cancel',automationRef=row['automationRef'],version=row['version'])
            h.command('chat','work')
            value=h.evidence()
            require(not value['runs'] and value['automation_fire'][0]['state']=='skipped','delayed fire survived cancellation')
            return value
        scenario('GC-08-delayed-cancel', delayed_cancel)

        def forget_next_fire(h):
            marker = 'REVOKED_AUTOMATION_CONTEXT_MARKER'
            h.manage('old', operation='create', instruction=marker, triggerType='cron', triggerSpec='0 8 * * *', timezone='Asia/Shanghai')
            h.now = '2026-10-16T08:00:00+08:00'
            h.command('chat', 'work')
            before = h.evidence()
            old_task = before['task'][0]['task_id']
            require(len(before['automation_fire']) == 1 and len([r for r in before['runs'] if r['kind'] == 'worker']) == 1, 'first recurring occurrence not completed')
            receipt = h.command('memory', 'manage', 'forget', text=json.dumps(dict(operation='forget', category='health')))
            require(receipt.get('accepted') is True, 'Forget not accepted')
            fresh = h.send('fresh-after-forget', 'Fresh chat must still work')
            prior_generations = {g['generation_id'] for g in before['generations']}
            h.now = '2026-10-17T08:00:00+08:00'
            h.command('chat', 'work')
            after = h.evidence()
            require(next(r for r in after['runs'] if r['run_id'] == fresh['run_id'])['status'] == 'completed' and len(after['deliveries']) == len(before['deliveries']) + 1 and all(d['status'] == 'sent' for d in after['deliveries']), 'revoked fire stranded fresh Main')
            require(len(after['automation_fire']) == 2 and after['automation_fire'][1]['state'] == 'skipped' and not after['automation_fire'][1]['root_run_id'], 'revoked fire did not retire')
            require(len(after['automation_inbox']) == 2 and len([r for r in after['runs'] if r['task_id'] == old_task]) == 1, 'revoked Task executed again or skip not acknowledged')
            require(after['task'][0]['created_at'] <= after['memory_privacy'][0]['updated_at'], 'privacy barrier did not cover linked Task')
            h.command('chat', 'work')
            require(after == h.evidence(), 'restart retried revoked fire')
            # Fresh scheduled intent must also progress alongside future revoked fires.
            h.manage('new', operation='create', instruction='Fresh scheduled intent', triggerType='at', triggerSpec='2026-10-18T08:00:00+08:00', timezone='Asia/Shanghai')
            h.now = '2026-10-18T08:00:00+08:00'
            h.command('chat', 'work')
            final = h.evidence()
            require(len([r for r in final['runs'] if r['kind'] == 'worker' and r['status'] == 'completed']) == 2 and len([r for r in final['runs'] if r['task_id'] == old_task]) == 1 and len(final['deliveries']) == len(after['deliveries']) + 1, 'fresh Automation blocked or old context revived')
            require(len(final['automation_inbox']) == 4 and not [f for f in final['automation_fire'] if f['state'] == 'pending'], 'fire disposition not durable')
            requests = [g['request_json'] for g in final['generations'] if g['generation_id'] not in prior_generations]
            require(requests and all(marker not in q for q in requests), 'revoked context entered a fresh model request')
            h.command('chat', 'work')
            require(final == h.evidence(), 'fresh Automation repeated after restart')
            return dict(before_forget=before, forget_receipt=receipt, fresh_main_completed=after, fresh_automation_completed=final)
        scenario('forget-next-fire-fresh-chat', forget_next_fire, MemoryHarness)

        for pending in (False, True):
            scenario('first-fire-forget-' + ('pending' if pending else 'not-persisted'), lambda h, pending=pending: first_fire_forget(h, persist_before_forget=pending), MemoryHarness)

        scenario('list-after-forget', list_after_forget, MemoryHarness)

        for boundary in ('after_result_commit', 'after_report_commit'):
            def edit_committed_result(h, boundary=boundary):
                h.manage('old', operation='create', instruction='OLD reminder intent', triggerType='at', triggerSpec='2026-10-20T08:00:00+08:00', timezone='Asia/Shanghai')
                h.now = '2026-10-20T08:00:00+08:00'
                child = h.hold(boundary)
                child.kill()
                child.communicate(timeout=10)
                before = h.evidence()
                require(len(before['task_update']) == 1, 'result was not committed before edit')
                require(len(before['main_inbox']) == int(boundary == 'after_report_commit'), 'wrong report boundary')
                row = h.automations()[0]
                h.manage('edit', operation='update', automationRef=row['automationRef'], version=row['version'], instruction='NEW reminder intent', triggerType='at', triggerSpec='2026-10-22T08:00:00+08:00', timezone='Asia/Shanghai')
                h.command('chat', 'work')
                stale = h.evidence()
                require(stale['automation'][0]['schedule_version'] == 2 and stale['automation_fire'][0]['schedule_version'] == 1, 'edit did not change lineage')
                require(not [r for r in stale['runs'] if r['kind'] == 'main'] and not stale['deliveries'], 'obsolete result produced Main or delivery')
                h.command('chat', 'work')
                require(stale == h.evidence(), 'obsolete inbox did not drain idempotently')
                h.now = '2026-10-22T08:00:00+08:00'
                h.command('chat', 'work')
                current = h.evidence()
                require(len(current['automation_fire']) == 2 and current['automation_fire'][1]['schedule_version'] == 2 and current['automation_fire'][1]['instruction'] == 'NEW reminder intent', 'edited intent did not fire')
                require(len([r for r in current['runs'] if r['kind'] == 'main' and r['status'] == 'completed']) == 1 and len(current['deliveries']) == 1 and current['deliveries'][0]['status'] == 'sent', 'edited intent did not deliver once')
                h.command('chat', 'work')
                require(current == h.evidence(), 'edited intent repeated delivery')
                return dict(before_edit=before, obsolete_suppressed=stale, edited_intent_delivered=current)
            scenario('schedule-edit-' + boundary, edit_committed_result)

        for boundary in ('before_automation_fire_commit','after_automation_fire_commit','before_automation_admit_commit','after_automation_admit_commit'):
            def crash(h, boundary=boundary):
                h.manage('one', operation='create', instruction='Wedding reminder', triggerType='at', triggerSpec='2026-10-20T08:00:00+08:00', timezone='Asia/Shanghai')
                h.now='2026-10-20T08:00:00+08:00'
                command=('automation','tick') if 'fire_commit' in boundary else ('automation','work')
                if 'admit' in boundary:
                    h.command('automation','tick')
                child=h.hold(boundary,command=command)
                child.kill();child.communicate(timeout=10)
                before=h.evidence()
                h.command('chat','work')
                after=h.evidence()
                require(len(after['automation_fire'])==1 and len(after['task'])==1 and len(after['automation_inbox'])==1,'restart duplicated trigger/admission')
                require(len([r for r in after['runs'] if r['kind']=='worker'])==1 and len(after['task_update'])==1,'restart lost or duplicated Root/result')
                h.command('chat','work')
                require(after==h.evidence(),'repeated restart changed final state')
                return dict(before_kill=before,recovered=after)
            scenario(boundary,crash)
    report['cleanup']='All owned processes joined; disposable state removed'
    return report


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--binary',type=Path,required=True)
    parser.add_argument('--evidence',type=Path,required=True)
    args=parser.parse_args();args.evidence.unlink(missing_ok=True)
    value=run(args.binary.resolve())
    args.evidence.parent.mkdir(parents=True,exist_ok=True)
    args.evidence.write_text(json.dumps(value,indent=2)+'\n')
    print(json.dumps(dict(result='PASS',evidence=str(args.evidence),scenarios=len(value['scenarios']),cleanup=value['cleanup'])))

if __name__=='__main__':main()
