#!/usr/bin/env python3
"""Default bundle/cold CLI plus actual App/bridge/CodeMode account lifecycle.

Only model HTTP and in-process external Composio peers are synthetic. No
production endpoint override, real account or fixture-side recovery repair.
"""
import argparse
from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import tempfile

from fixture_pool import run as owned_run, run_cases
from owner_inventory import expected_inventory
from race import cpu_budget
from verify_capabilities import CapabilityHarness
from verify_main import require
from verify_web_plugins import model_peer

ROOT = Path(__file__).resolve().parents[2]
TEST = 'TestConnectedAppsDefaultProductionCompositionAndColdLifecycle'
MODES = ('managed33', 'managed32', 'prior30', 'prior29', 'prior28', 'prior24', 'prior23', 'prior22')
MODE_PAIRS = tuple(zip(MODES[:len(MODES) // 2], reversed(MODES[len(MODES) // 2:])))


class AppsHarness(CapabilityHarness):
    def args(self, *args):
        return [str(self.binary), '-config', str(self.root / 'config.yaml'), *args]


def verify_default_cli(binary, report):
    with tempfile.TemporaryDirectory(prefix='steward-apps-default-cli-') as tmp, model_peer() as (endpoint, _):
        root = Path(tmp).resolve()
        node = shutil.which('node')
        require(node, 'pinned Node is required for the production bridge and CodeMode')
        config = dict(version=1, llm=dict(provider_bridge_command=str(binary),
            provider_bridge_script='-model-bridge',
            provider_bridge_version='steward-go-v1'), javascript=dict(command=node,
            script=str(ROOT / 'runtime/javascript/src/sidecar.mjs')))
        (root / 'config.yaml').write_text(json.dumps(config))
        h = AppsHarness(binary, root, fixture='')
        h.env.pop('COMPOSIO_API_KEY', None)
        try:
            metadata = dict(name='Apps default workload', provider_kind='openai_compatible', endpoint=endpoint,
                wire_api='openai_completions', model_id='fixture-model', context_window=65536,
                max_output_tokens=4096, compatibility=dict(tool_result_format='openai'),
                capabilities=dict(text_input=True, tool_calls=True, streaming=True))
            h.setup(metadata=metadata)
            h.command('chat', 'work')
            selected = h.command('plugin', 'status')
            with closing(sqlite3.connect(Path(h.env['STEWARD_DATA_ROOT']) / 'state.db')) as db, db:
                db.execute('BEGIN')
                packages = {row[0] for row in db.execute("SELECT p.plugin_id FROM rsi_graph g,"
                    "json_each(g.graph_json,'$.bindings') b JOIN rsi_package p ON "
                    "p.digest=json_extract(b.value,'$.package_digest') WHERE g.revision=?",
                    (selected['graph_revision'],))}
                require(len(packages) == len(expected_inventory()['instances']) and
                    {'steward.connected-apps', 'steward.github-pr-followup', 'steward.artifact-workbench', 'steward.memory-inspector', 'steward.daily-brief'}.issubset(packages) and
                    selected['epoch'] == 1 and not selected['stopped'], 'actual CLI did not verify/select the default bundle')
                state = json.loads(db.execute('SELECT document_json FROM connected_apps').fetchone()[0])
                require(not state.get('connections') and not state.get('key_ref'),
                    'package installation created account or credential authority')
            report['default_packages'] = sorted(packages)
            report['checks'].append(dict(actual_cli_initial_default_bundle=True, no_account_authority=True))
            h.command('chat', 'work')
            require(h.command('plugin', 'status') == selected, 'cold CLI rewrote original plugin selection')
            report['checks'].append(dict(actual_cli_cold_preserves_selection=True))
        finally:
            h.cleanup()


def verify_meeting(evidence, environment, report):
    # App accepts the external protocol peer through its existing test-only
    # Client field. It uses the exact standard bundle just proven by the CLI.
    meeting_env = dict(environment, STEWARD_MEETING_BROWSER_EVIDENCE=str(evidence.resolve().parent / 'meeting-preparation'))
    meeting = owned_run(['go', 'test', '-race', '-json', './internal/app', '-run', '^TestMeetingPreparationProductionWebAndRevocation$',
                         '-count=1', '-timeout=10m'], cwd=ROOT, env=meeting_env, capture_output=True, text=True, timeout=660)
    meeting_events = [json.loads(line) for line in meeting.stdout.splitlines() if line.strip()]
    require(meeting.returncode == 0 and any(e.get('Test') == 'TestMeetingPreparationProductionWebAndRevocation' and e['Action'] == 'pass' for e in meeting_events),
            'meeting preparation did not pass against bundled Host and owned API peer: ' + meeting.stdout[-5000:] + meeting.stderr[-2000:])
    report['checks'].append(dict(readonly_next_day_meeting=True, both_source_links=True, revoked_between_reads=True))
    brief_test = 'TestDailyBriefProductionWorkbenchAndRevocation'
    brief_env = dict(environment, STEWARD_DAILY_BRIEF_EVIDENCE=str(evidence.resolve().parent / 'daily-brief'))
    brief = owned_run(['go', 'test', '-race', '-json', './internal/app', '-run', '^' + brief_test + '$',
                       '-count=1', '-timeout=10m'], cwd=ROOT, env=brief_env, capture_output=True, text=True, timeout=660)
    brief_log = evidence.with_name(evidence.stem + '-daily-brief-go.jsonl')
    brief_log.write_text(brief.stdout)
    brief_events = [json.loads(line) for line in brief.stdout.splitlines() if line.strip()]
    require(brief.returncode == 0 and any(e.get('Test') == brief_test and e['Action'] == 'pass' for e in brief_events),
            'owner daily brief did not pass against the shipped bundle and Google peer: ' + brief.stdout[-5000:] + brief.stderr[-2000:])
    report['checks'].append(dict(owner_daily_brief=True, cross_source_evidence=True, deduplicated_reads=True,
                                 partial_unavailable_and_empty=True, manual_only=True, log=str(brief_log)))


def verify_lifecycle(evidence, environment, modes, report):
    # Each composition owns its original 20-minute alarm; accumulated earlier
    # modes must not cancel later cold/version/unknown-effect verification.
    budget = cpu_budget()
    workers = 4 if budget >= 4 and len(modes) >= 4 else 2 if budget >= 2 else 1
    mode_environment = dict(environment, GOMAXPROCS=str(budget // workers))
    log = evidence.with_name(evidence.stem + '-app-go.jsonl')
    with tempfile.TemporaryDirectory(prefix='apps-lifecycle-', dir=evidence.parent) as scratch:
        mode_logs = {mode: Path(scratch) / (mode + '.jsonl') for mode in modes}

        def validate_mode(mode):
            path = mode_logs[mode]
            diagnostics = evidence.with_name(evidence.stem + '-' + mode + '-stderr.log')
            with path.open('w') as output, diagnostics.open('w') as errors:
                result = owned_run(['go', 'test', '-race', '-json', './internal/app', '-run', '^' + TEST + '$/^' + mode + '$',
                    '-count=1', '-timeout=20m'], cwd=ROOT, env=mode_environment, stdout=output, stderr=errors, text=True, timeout=1260)
            output = path.read_text()
            observed = [json.loads(line) for line in output.splitlines() if line.strip()]
            terminal = [event['Action'] for event in observed if event.get('Test') == TEST and
                        event['Action'] in ('pass', 'fail', 'skip')]
            require(result.returncode == 0 and terminal == ['pass'],
                'actual default App lifecycle failed or was skipped: ' + mode + output[-12000:] + diagnostics.read_text()[-2000:])
            return observed, terminal

        try:
            batches = run_cases(modes, validate_mode, workers)
        finally:
            with log.open('w') as output:
                for path in mode_logs.values():
                    if path.exists():
                        with path.open() as source:
                            shutil.copyfileobj(source, output)
    events = [event for observed, _ in batches for event in observed]
    terminal = [verdict for _, verdicts in batches for verdict in verdicts]
    scenarios = {suffix: [event['Action'] for event in events if event.get('Test') == TEST + '/' + suffix
        and event['Action'] in ('pass', 'fail', 'skip')] for suffix in modes}
    require(terminal == ['pass'] * len(modes) and all(value == ['pass'] for value in scenarios.values()),
        'default App composition coverage incomplete or duplicated')
    report['checks'].append(dict(actual_app_account_lifecycle=True,
        test=TEST, terminal=terminal, scenarios=scenarios, log=str(log), queued_scope=True, cold_read=True,
        exact_approval=True, unknown_non_replay=True, independent_disable_and_owner_control=True))


def run(binary, evidence, bootstrap_only=False, mode_pair=None):
    report = dict(checks=[], live_service='not_run', cleanup=False,
                  binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest())
    environment = dict(os.environ, STEWARD_TEST_APP_DEFAULT_BUNDLE=str(binary))
    if mode_pair is None:
        verify_default_cli(binary, report)
        verify_meeting(evidence, environment, report)
    if not bootstrap_only:
        modes = MODES if mode_pair is None else MODE_PAIRS[mode_pair - 1]
        verify_lifecycle(evidence, environment, modes, report)
    require(hashlib.sha256(binary.read_bytes()).hexdigest() == report['binary_sha256'],
        'built distribution changed during actual acceptance')
    report['cleanup'] = True
    return report


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, required=True)
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument('--bootstrap-only', action='store_true', help='Run the default CLI, meeting, and daily brief checks')
    selection.add_argument('--mode-pair', type=int, choices=range(1, len(MODE_PAIRS) + 1),
                           help='Run two production lifecycle modes')
    args = parser.parse_args()
    args.evidence.parent.mkdir(parents=True, exist_ok=True)
    report = run(args.binary.resolve(), args.evidence, args.bootstrap_only, args.mode_pair)
    args.evidence.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n')
    print(json.dumps(dict(checks=len(report['checks']), default_packages=len(report.get('default_packages', ())), cleanup=report['cleanup'])))
