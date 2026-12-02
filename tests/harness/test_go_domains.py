"""Coverage and outcome proofs for the ordinary Go domain worker."""
from collections import Counter
import json
import os
from pathlib import Path
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

import go_domains


class GoDomainsTests(unittest.TestCase):
    def test_cold_go_downloads_do_not_enter_the_event_stream(self):
        notice = 'go: downloading github.com/google/uuid v1.6.0'
        lines = [json.dumps(dict(Action='output', Package='app', Output='TestAppsOwner\n')),
                 json.dumps(dict(Action='pass', Package='app'))]
        child = f'import sys; print({notice!r}, file=sys.stderr); print({chr(10).join(lines)!r})'
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / 'discovery.jsonl'
            diagnostics = Path(directory) / 'discovery.stderr.log'
            code = go_domains.run_command([sys.executable, '-c', child], os.environ.copy(), output,
                                          threading.Event(), stderr_path=diagnostics)
            self.assertEqual(code, 0)
            self.assertEqual(go_domains.discover(output, ['app']), {'app': ['TestAppsOwner']})
            self.assertIn(notice, diagnostics.read_text())

    def test_existing_evidence_is_not_reused(self):
        with tempfile.TemporaryDirectory() as directory:
            folder = Path(directory)
            log = folder / 'discovery.jsonl'
            log.write_text('older evidence\n')
            with self.assertRaisesRegex(SystemExit, 'choose a fresh'):
                go_domains.main('app', None, 1, folder)
            self.assertEqual(log.read_text(), 'older evidence\n')

    def test_domain_roots_have_exactly_one_shard_and_one_worker(self):
        inventory = ['TestAppsOne', 'TestAppsTwo', 'TestMCPFrame', 'TestMemoryThree', 'TestNativeFour']
        outcomes = Counter()
        for index in range(1, 4):
            isolated, workers = go_domains.root_groups(inventory, (index, 3), 2, {'TestMCPFrame'}, {'TestMCPFrame': 120})
            self.assertNotIn('TestMCPFrame', [name for worker in workers for name in worker])
            outcomes.update(isolated)
            for worker in workers:
                outcomes.update(worker)
        self.assertEqual(outcomes, Counter(inventory))

    def test_other_packages_delegate_only_roots_owned_by_the_required_web_race(self):
        owner = go_domains.web_bootstrap_race()
        rsi = next(pkg for pkg in owner if pkg.endswith('/rsi'))
        app = next(pkg for pkg in owner if pkg.endswith('/app'))
        late = 'TestVerificationBeyondFormerCaseLimitIncludesLateFailure'
        history = 'TestAppsBootstrapIndependentOwnerResourcesAndColdSelection'
        fallback = 'TestWebDefaultInvalidOptionalSourceKeepsOtherManagedMethodsAvailable'
        other = 'example.org/unrelated'
        selected = {rsi: [late, history], app: [fallback], other: [fallback]}
        retained, flags, delegated = go_domains.delegate_required_races(selected, ['-skip', '^TestMemory'], owner)
        self.assertEqual(delegated, [f'{rsi}/{late}'])
        self.assertEqual(retained, {rsi: [history], app: [fallback], other: [fallback]})
        self.assertFalse(go_domains.matches(late, flags))
        self.assertFalse(go_domains.matches('TestMemoryRecall', flags))
        self.assertTrue(go_domains.matches(history, flags))
        self.assertTrue(go_domains.matches(fallback, flags))

    def test_web_domains_delegate_only_roots_in_the_connected_apps_race(self):
        from ci import command, plan

        self.assertIn('connected-apps', {row['lane'] for row in plan('software')['include']})
        self.assertIn('--package web --exclude-required-races', command('go-domains'))
        apps = 'TestAppsLogoManagedOriginalHTTPBytesSourcesAndCache'
        ui = 'TestUIFormViewRouteRetainsAuthOriginalReferenceAndPlainData'
        self.assertEqual(go_domains.delegated_roots('web', [apps, ui]), {apps})
        labels = 'TestAppsLabelsProjectBeforeCatalogueOrder'
        filter_one_subtest = ['-run', '^TestApps', '-skip', f'^{labels}$/^empty$']
        with patch.object(go_domains, 'connected_apps_web_race', return_value=filter_one_subtest):
            self.assertEqual(go_domains.delegated_roots('web', [labels, ui]), set())

    def test_discovery_and_result_audit_cover_no_test_packages_and_skips(self):
        def event(action, package, **details):
            return dict(Action=action, Package=package, **details)

        def record(path, events):
            path.write_text('\n'.join(map(json.dumps, events)))

        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / 'go-test.jsonl'
            record(log, [event('output', 'app', Output='TestAppsOwner\nTestAppsBrowser\n'),
                         event('pass', 'app'), event('skip', 'tool')])
            expected = go_domains.discover(log, ['app', 'tool'])
            self.assertEqual(expected, {'app': ['TestAppsOwner', 'TestAppsBrowser'], 'tool': []})
            result = [event('pass', 'app', Test='TestAppsOwner/subtest'),
                      event('pass', 'app', Test='TestAppsOwner'),
                      event('skip', 'app', Test='TestAppsBrowser'),
                      event('pass', 'app'), event('skip', 'tool')]
            record(log, result)
            self.assertEqual(go_domains.results(log, expected)['app']['TestAppsBrowser']['outcome'], 'skip')
            for broken in (result[:2] + result[3:], result + [result[2]], result[:-1]):
                record(log, broken)
                with self.assertRaises(ValueError):
                    go_domains.results(log, expected)


if __name__ == '__main__':
    unittest.main()
