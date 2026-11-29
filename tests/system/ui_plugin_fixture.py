"""Build and activate a real Intelligent UI package for browser acceptance."""
from contextlib import closing
import json
from pathlib import Path
import shutil
import sqlite3

from fixture_pool import run
from verify_main import require


ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / 'internal/plugin/intelligentui'


def prepare_ui_variant(harness, binary, folder, version, overlays, *, contract=None):
    folder.mkdir(parents=True, exist_ok=True)
    package = folder / 'ui-package'
    shutil.copytree(binary.parent / 'plugins/intelligent-ui', package)
    original = (SOURCE / 'plugin.go').read_text()
    version_source = original.replace('Version: "1.27.0"', f'Version: "{version}"', 1)
    require(version_source != original, 'Intelligent UI variant version anchor missing')
    replacements = {}
    for name, source in {'plugin.go': version_source, **overlays}.items():
        replacement = folder / name
        replacement.write_text(source)
        replacements[str(SOURCE / name)] = str(replacement)
    overlay = folder / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': replacements}))
    run(['go', 'build', '-trimpath', '-overlay', str(overlay), '-o', str(package / 'plugin'),
         './cmd/plugins/intelligent-ui'], cwd=ROOT, check=True, capture_output=True, text=True, timeout=90)
    manifest_path = package / 'steward.plugin.json'
    manifest = json.loads(manifest_path.read_text())
    manifest['version'] = version
    if contract:
        require(any(service['contract'] == contract for service in manifest['provides']),
                f'default package missing {contract}')
    manifest_path.write_text(json.dumps(manifest))
    harness.command('plugin', 'seal', str(package))
    digest = harness.command('plugin', 'install', str(package))['digest']
    with closing(sqlite3.connect(harness.root / 'data/state.db')) as db, db:
        db.execute('BEGIN')
        baseline = db.execute('SELECT active_graph FROM rsi_control WHERE singleton=1').fetchone()[0]
        graph = json.loads(db.execute('SELECT graph_json FROM rsi_graph WHERE revision=?', (baseline,)).fetchone()[0])
        policy = json.loads(db.execute('SELECT policy_json FROM rsi_policy ORDER BY rowid DESC LIMIT 1').fetchone()[0])
    binding = next(entry for entry in graph['bindings'] if entry['instance_id'] == 'intelligent-ui')
    binding['package_digest'] = digest
    target = harness.command('plugin', 'prepare', text=json.dumps(graph))['revision']
    if contract:
        if contract not in policy['allowed_contracts']:
            policy['allowed_contracts'].append(contract)
        policy['cases'] = [case for case in policy['cases'] if case['contract'] != contract]
    return baseline, target, policy, digest


def activate_ui_variant(harness, baseline, target, policy, candidate, goal):
    harness.command('plugin', 'policy', text=json.dumps(policy))
    harness.command('plugin', 'propose', text=json.dumps(dict(candidate_id=candidate, baseline=baseline,
                                                            target=target, policy_id=policy['id'], goal=goal)))
    decision = harness.command('plugin', 'verify', candidate, timeout=90)
    harness.command('plugin', 'activate', text=json.dumps(dict(operation_id=candidate, expected_graph_revision=baseline,
                                                             target_graph_revision=target, decision_ref=decision['decision_ref'])), timeout=60)
