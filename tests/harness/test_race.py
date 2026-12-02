from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from itertools import product
import json
import os
from pathlib import Path
import re
import tempfile
import threading
import sys
import time
import unittest
from unittest.mock import patch

import race as race
from runner import run_command


def events(names, package=race.SQLITE):
    rows = [dict(Action='pass', Package=package, Test=n, Elapsed=.01) for n in names]
    rows.append(dict(Action='pass', Package=package))
    return rows


class SQLiteRaceInventoryTests(unittest.TestCase):
    def test_tool_discovery_keeps_exact_package_trees_and_fails_on_missing_owner(self):
        module = 'github.com/z-chenhao/assistant'
        owned_paths = ('internal/plugin/tooldiscovery', 'internal/plugin/tooldiscovery/contract',
                       'internal/skill', 'internal/tool')
        owned = [f'{module}/{path}' for path in owned_paths]
        packages = [race.BRIDGE, race.RECORDER, race.SQLITE, *owned, f'{module}/internal/tool/mcp',
                    f'{module}/internal/plugin/skilllibrary']
        self.assertEqual(race.groups(packages, 'tool-discovery'),
                         [('remainder', [race.SQLITE]), ('tool-discovery-packages', owned)])
        with self.assertRaisesRegex(ValueError, 'missing tool-discovery race package inventory'):
            race.groups([package for package in packages if package != f'{module}/internal/tool'],
                        'tool-discovery')

    def test_tool_discovery_rejects_batches_over_the_original_package_timeout(self):
        isolated = 'TestToolDiscoveryActualFrozenMetadataBeyondOrdinaryInputLimit'
        names = set(race.SERIAL_SQLITE) | {'TestToolDiscoveryFirst', 'TestToolDiscoverySecond'}
        for elapsed, code in ((299, 0), (301, 1), (None, 1)):
            def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                metrics.update(owned_group_drained=True, cpu_seconds=.01)
                if '-list' in command:
                    output.write_text('\n'.join(sorted(names)) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                else:
                    selected = command[command.index('-run') + 1][2:-2].split('|')
                    rows = events(selected)
                    self.assertIn('-timeout=15m', command)
                    if elapsed is not None:
                        rows[-1]['Elapsed'] = elapsed
                    output.write_text('\n'.join(map(json.dumps, rows)))
                return 0
            with self.subTest(elapsed=elapsed), tempfile.TemporaryDirectory() as directory, \
                 patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4), patch.object(race.sys, 'stderr'):
                result = race.run_remainder([race.SQLITE], Path(directory), threading.Event(),
                                            pattern=race.TOOL_DISCOVERY_PATTERN)
                self.assertEqual(result['returncode'], code)
                self.assertEqual(result['isolated_tests'], [isolated])
                self.assertTrue(result['selection_complete'])

    def test_migration_shards_require_every_upgrade_to_pass_once(self):
        root = race.SQLITE_MIGRATION_HISTORY
        catalog = Path(race.__file__).resolve().parents[2] / 'internal/agent/sqlite/migrations'
        total_versions = len(list(catalog.glob('*.sql')))
        all_cases = Counter()
        for fault in (None, 'missing', 'duplicate', 'skip'):
            def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                self.assertEqual(command[:5], race.RACE)
                self.assertEqual(env['GOMAXPROCS'], '4')
                selector = command[command.index('-run') + 1]
                versions = [v for v in range(total_versions) if re.fullmatch(selector.split('/')[1], str(v))]
                rows = events([f'{root}/{v}' for v in versions], race.SQLITE)[:-1]
                if fault == 'missing':
                    rows.pop()
                elif fault == 'duplicate':
                    rows.append(rows[0])
                elif fault == 'skip':
                    rows[0]['Action'] = 'skip'
                output.write_text('\n'.join(map(json.dumps, [*rows, *events([root])])))
                metrics.update(owned_group_drained=True, cpu_seconds=.01)
                return 0
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory, \
                 patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4), \
                 patch.object(race.sys, 'stderr'):
                for index in (1, 2, 3):
                    result = race.run_migration_history(Path(directory), threading.Event(), (index, 3))
                    self.assertEqual(result['returncode'], 0 if fault is None else 125)
                    if fault is None:
                        all_cases.update(result['migration_versions'])
        self.assertEqual(all_cases, Counter(map(str, range(total_versions))))

    def test_memory_selection_admits_new_roots_and_rejects_lost_or_repeated_evidence(self):
        isolated = ['TestEvidencePluginLinksBoundedPagesAndOldCatalogSelection',
                    'TestUIFormViewSnapshotReceiptRecoveryRetainsOriginalGraphAndForgetFence']
        expected = {'TestFreshMemoryRegression', 'TestRecallEvidence', 'TestAutomationForget', 'TestObjectIDs', *isolated}
        names = sorted(set(race.SERIAL_SQLITE) | expected | {'TestUnrelated'})
        for fault in (None, 'missing', 'duplicate'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                commands = []
                def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                    commands.append(command)
                    metrics.update(owned_group_drained=True, cpu_seconds=.01)
                    if '-list' in command:
                        output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                    else:
                        selected = command[command.index('-run') + 1][2:-2].split('|')
                        self.assertEqual(env['GOMAXPROCS'], '4' if selected == isolated else '1')
                        if 'TestFreshMemoryRegression' in selected:
                            if fault == 'missing':
                                selected.remove('TestFreshMemoryRegression')
                            elif fault == 'duplicate':
                                selected.append('TestFreshMemoryRegression')
                        output.write_text('\n'.join(map(json.dumps, events(selected))))
                    return 0
                with patch.object(race, 'run_command', side_effect=execute), \
                     patch.object(race, 'cpu_budget', return_value=4):
                    result = race.run_remainder([race.SQLITE], Path(directory), threading.Event(), memory=True)
                self.assertEqual(set(result['expected_tests']), expected)
                self.assertLessEqual(len(result['workers']), 4)
                self.assertEqual(result['isolated_tests'], isolated)
                self.assertEqual(result['returncode'] == 0, fault is None)
                self.assertEqual(result['selection_complete'], fault is None)
                for command in commands:
                    for flag in ('-race', '-count=1', '-timeout=10m'):
                        self.assertIn(flag, command)

    def test_capabilities_can_delegate_every_overlapping_root_to_the_memory_shards(self):
        capabilities_only = {'TestMainQueuesSecondRequest', 'TestCodingEnvironmentRecovers',
                             'TestMainQueuesSecondRequestUntilFirstTaskHandoffReply'}
        memory_only = {'TestFreshMemoryRegression', 'TestObjectIDs',
                       'TestEvidencePluginLinksBoundedPagesAndOldCatalogSelection'}
        shared = {'TestRecallFrozenPerTurnAndFenced', 'TestCodingCheckLateForgetRejectsPlan',
                  'TestUIFormViewSnapshotReceiptRecoveryRetainsOriginalGraphAndForgetFence'}
        names = sorted(set(race.SERIAL_SQLITE) | {'TestUnrelated'} | capabilities_only | memory_only | shared)

        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            self.assertEqual(command[:5], ['go', 'test', '-race', '-count=1', '-timeout=10m'])
            self.assertEqual(command[-1], race.SQLITE)
            if '-list' in command:
                output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
            else:
                selected = command[command.index('-run') + 1][2:-2].split('|')
                self.assertEqual(env['GOMAXPROCS'], '4' if set(selected) <= set(race.SERIAL_SQLITE) else '1')
                output.write_text('\n'.join(map(json.dumps, events(selected))))
            return 0

        def run(part, evidence, shard=None, exclude_parts=()):
            self.assertEqual(race.main(part, shard, exclude_parts), 0)
            report = json.loads((evidence / 'inventory.json').read_text())
            self.assertTrue(report['passed'])
            stage = report['stages'][0]
            return Counter(name for worker in stage['workers'] for name in worker['tests']), stage

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            evidence = root / 'evidence'
            packages = '\n'.join([race.SQLITE, race.BRIDGE, race.RECORDER])
            with patch.object(race, 'Path', side_effect=lambda value: root / value), \
                 patch.object(race, 'source_state', return_value={'source': 'fixed'}), \
                 patch.object(race.subprocess, 'check_output', return_value=packages), \
                 patch.object(race.signal, 'signal'), \
                 patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4), \
                 patch.object(race, 'timing_hints', return_value={}):
                capabilities, _ = run('capabilities-sqlite', evidence / 'race')
                local_memory, _ = run('memory', evidence / 'race')
                deduplicated, stage = run('capabilities-sqlite', evidence / 'race', exclude_parts=('memory',))
                shards = Counter()
                capabilities_shards = Counter()
                for index in (1, 2):
                    roots, _ = run('memory', evidence / f'race-memory-shard-{index}-of-2',
                                   shard=f'{index}/2')
                    shards.update(roots)
                    roots, capability_stage = run(
                        'capabilities-sqlite', evidence / f'race-capabilities-sqlite-shard-{index}-of-2',
                        shard=f'{index}/2', exclude_parts=('memory',))
                    self.assertEqual(capability_stage['sqlite_workers'], 4)
                    capabilities_shards.update(roots)
        self.assertEqual(capabilities, Counter(capabilities_only | shared))
        self.assertEqual(local_memory, Counter(memory_only | shared))
        self.assertEqual(deduplicated, Counter(capabilities_only))
        self.assertEqual(Counter(stage['excluded_tests']), Counter(shared))
        self.assertEqual(shards, local_memory)
        self.assertEqual(capabilities_shards, deduplicated)
        self.assertEqual(deduplicated + shards, capabilities | local_memory)

    def test_apps_ci_delegates_each_shared_root_to_a_required_owner(self):
        shared_capabilities = 'TestConnectedAppsMigrationV45PreservesUIAndRollsBack'
        shared_memory = 'TestConnectedAppsLateForget'
        apps_only = 'TestConnectedAppsUnrelated'
        names = sorted(set(race.SERIAL_SQLITE) | {shared_capabilities, shared_memory, apps_only})
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            def execute(command, env, log, stopped, metrics, *, stderr_path=None):
                metrics.update(owned_group_drained=True, cpu_seconds=.01)
                self.assertEqual(command[-1], race.SQLITE)
                self.assertIn('-race', command)
                self.assertIn('-count=1', command)
                if '-list' in command:
                    log.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                else:
                    selected = command[command.index('-run') + 1][2:-2].split('|')
                    log.write_text('\n'.join(map(json.dumps, events(selected))))
                return 0

            with patch.object(race, 'run_command', side_effect=execute):
                public = race.run_remainder([race.SQLITE], output, threading.Event(),
                                            pattern=race.APPS_SQLITE_PATTERN)
                ci = race.run_remainder([race.SQLITE], output, threading.Event(),
                                       pattern=race.APPS_SQLITE_PATTERN,
                                       exclude_parts=('memory', 'capabilities-sqlite'))
                retained = race.run_remainder([race.SQLITE], output, threading.Event(),
                                             pattern=race.CAPABILITIES_SQLITE_PATTERN,
                                             exclude_parts=('memory',))
        for row in (public, ci, retained):
            self.assertTrue(row['selection_complete'])
            self.assertEqual(row['returncode'], 0)
        self.assertCountEqual(public['expected_tests'], [shared_capabilities, shared_memory, apps_only])
        self.assertCountEqual(ci['excluded_tests'], [shared_capabilities, shared_memory])
        self.assertEqual(ci['expected_tests'], [apps_only])
        self.assertCountEqual(retained['expected_tests'],
                              [shared_capabilities, 'TestMainQueuesSecondRequestUntilFirstTaskHandoffReply'])
        for row, deadline in ((public, '15m'), (ci, '15m'), (retained, '10m')):
            for worker in row['workers']:
                self.assertIn(f'-timeout={deadline}', worker['command'])

    def test_migration_catalog_has_one_required_owner(self):
        catalog = 'TestMigrationCatalogContainsEveryForwardSource'
        github = 'TestGitHubKeepsAdmission'
        artifact = 'TestArtifactKeepsAdmission'
        roots = [*race.SERIAL_SQLITE, catalog, github, artifact]

        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            if '-list' in command:
                output.write_text('\n'.join(roots) + '\nok\t' + race.SQLITE + '\t0.01s\n')
            else:
                pattern = command[command.index('-run') + 1]
                selected = [test for test in roots if re.fullmatch(pattern, test)]
                results = events(selected)
                results[-1]['Elapsed'] = .01
                output.write_text('\n'.join(map(json.dumps, results)) + '\n')
            return 0

        with tempfile.TemporaryDirectory() as directory, patch.object(race, 'run_command', side_effect=execute):
            folder = Path(directory)
            for pattern, remaining in ((race.ARTIFACT_SQLITE_PATTERN, artifact), (race.GITHUB_SQLITE_PATTERN, github)):
                local = race.run_remainder([race.SQLITE], folder, threading.Event(), pattern=pattern)
                required = race.run_remainder([race.SQLITE], folder, threading.Event(), pattern=pattern,
                                              exclude_parts=('migration-catalog',))
                self.assertEqual(local['returncode'], 0)
                self.assertCountEqual(local['expected_tests'], [remaining, catalog])
                self.assertEqual(required['returncode'], 0)
                self.assertEqual(required['expected_tests'], [remaining])
                self.assertEqual(required['excluded_tests'], [catalog])
            owner = race.run_remainder([race.SQLITE], folder, threading.Event(),
                                       pattern=race.TOOL_DISCOVERY_PATTERN)
            self.assertEqual(owner['returncode'], 0)
            self.assertIn(catalog, owner['expected_tests'])

    def test_memory_delegation_requires_a_targeted_sqlite_race(self):
        for part, excluded in ((None, 'memory'), ('apps', 'memory'), ('sqlite', 'memory'),
                               ('memory', 'memory'), ('capabilities-sqlite', 'github-sqlite')):
            with self.subTest(part=part, excluded=excluded), self.assertRaises(ValueError):
                race.main(part, exclude_parts=(excluded,))
        with self.assertRaises(ValueError):
            race.main('apps-sqlite', exclude_parts=('memory', 'memory'))

    def test_deadline_packages_are_isolated_without_losing_or_repeating_inventory(self):
        extra = 'github.com/z-chenhao/assistant/new/pkg'
        packages = [race.SQLITE, extra, race.RECORDER, race.BRIDGE, race.APP, race.RSI]
        for ordered in (packages, list(reversed(packages))):
            complete = race.groups(ordered)
            self.assertEqual(complete[:2], [('bridge', [race.BRIDGE]), ('recorder', [race.RECORDER])])
            self.assertEqual(Counter(p for _, group in complete for p in group), Counter(packages))
            parts = ('other-packages', 'app', 'sqlite')
            partial = [group for part in parts for group in race.groups(ordered, part)]
            self.assertEqual(Counter(p for _, group in partial for p in group), Counter(packages))
            self.assertEqual(race.groups(ordered, 'app'), [('app', [race.APP])])
            self.assertIn(('rsi', [race.RSI]), race.groups(ordered, 'other-packages'))
            history = race.groups(ordered, 'sqlite-history', include_rsi=True)
            others = race.groups(ordered, 'other-packages', exclude_rsi=True)
            self.assertEqual(history, [('remainder', [race.SQLITE]), ('rsi', [race.RSI])])
            self.assertCountEqual([p for _, group in history + others for p in group],
                                  [p for p in packages if p != race.APP])
            for name, group in complete[2:]:
                self.assertFalse({race.BRIDGE, race.RECORDER} & set(group))
        for missing in (race.BRIDGE, race.RECORDER, race.SQLITE):
            with self.subTest(missing=missing), self.assertRaises(ValueError):
                race.groups([p for p in packages if p != missing])

    def test_discovery_includes_examples_and_fuzz_seeds_but_not_benchmarks(self):
        listing = 'TestA\nExampleB\nFuzzC\nBenchmarkD\nok\t' + race.SQLITE + '\t0.01s\n'
        self.assertEqual(race.test_names(listing), ['TestA', 'ExampleB', 'FuzzC'])
        for broken in ('', 'TestA\n', listing + 'TestLate\n',
                       listing.replace('TestA\n', 'TestA\nTestA\n'),
                       listing.replace('TestA', 'TestA|TestInjected'),
                       listing.replace('ok\t', 'unknown\t')):
            with self.subTest(broken=broken), self.assertRaises(ValueError):
                race.test_names(broken)

    def test_partitions_cover_every_root_exactly_once_at_every_capacity(self):
        for count in range(1, 20):
            names = [f'Test{i}' for i in range(count)]
            for workers in (1, 2, 3):
                groups = race.partitions(names, workers)
                self.assertEqual(Counter(n for g in groups for n in g), Counter(names))
                self.assertLessEqual(len(groups), workers)
        for names, workers in (([], 3), (['TestA', 'TestA'], 3), (['TestA'], 0)):
            with self.assertRaises(ValueError):
                race.partitions(names, workers)

    def test_missing_duplicate_foreign_failed_or_partial_execution_rejects_verdict(self):
        names = ['TestA', 'ExampleB', 'FuzzC']
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'events.log'
            good = events(names)
            path.write_text('\n'.join(map(json.dumps, good)))
            self.assertEqual(set(race.root_verdict(path, names, race.SQLITE)['tests']), set(names))
            broken = [good[1:], good + [good[0]], good[:-1],
                      good + [dict(Action='pass', Package=race.SQLITE, Test='TestUnexpected')],
                      [dict(good[0], Action='fail'), *good[1:]],
                      [dict(good[0], Package='foreign/pkg'), *good[1:]],
                      [*good[:-1], dict(good[-1], Action='skip')]]
            for rows in broken:
                path.write_text('\n'.join(map(json.dumps, rows)))
                with self.subTest(rows=rows), self.assertRaises(ValueError):
                    race.root_verdict(path, names, race.SQLITE)

    def test_measured_costs_balance_long_tests_without_changing_inventory(self):
        costs = dict(TestA=6, TestB=5, TestC=4, TestD=3, TestE=2, TestF=1)
        names = list(costs)
        groups = race.partitions(names, 3, costs)
        self.assertEqual(Counter(n for g in groups for n in g), Counter(names))
        self.assertEqual([sum(costs[n] for n in g) for g in groups], [7, 7, 7])
        self.assertEqual(groups, race.partitions(list(reversed(names)), 3, costs))

    def test_timing_hints_cannot_select_tests_or_exclude_new_roots(self):
        costs = dict(TestOld=20, TestRemoved=100)
        names = ['TestOld', 'TestNew', 'ExampleNew', 'FuzzNew']
        for workers in (1, 2, 3, 8):
            groups = race.partitions(names, workers, costs)
            self.assertEqual(Counter(n for g in groups for n in g), Counter(names))
            self.assertLessEqual(len(groups), workers)
        for value in (0, -1, float('nan'), float('inf'), True, '1'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                race.partitions(names, 3, dict(TestOld=value))

    def test_retained_ubuntu_timings_reproduce_and_reduce_partition_skew(self):
        costs = race.timing_hints()
        # Discovery, not this historical file, remains the execution inventory.
        names = [n for n in costs if n not in race.SERIAL_SQLITE]
        peak = lambda groups: max(sum(costs[n] for n in g) for g in groups)
        before = peak(race.partitions(names, 3))
        after = peak(race.partitions(names, 3, costs))
        self.assertLess(after, before - 30)
        self.assertLess(after, sum(costs[n] for n in names) / 3 + max(costs.values()) / 10)

    def test_cpu_budget_respects_affinity_parent_limit_and_four_core_ceiling(self):
        with patch.object(race.os, 'cpu_count', return_value=16), \
             patch.object(race.os, 'sched_getaffinity', return_value=set(range(8)), create=True):
            for configured, expected in (('4', 4), ('2', 2), ('1', 1)):
                with patch.dict(os.environ, GOMAXPROCS=configured):
                    self.assertEqual(race.cpu_budget(), expected)
            with patch.dict(os.environ, GOMAXPROCS='0'), self.assertRaises(ValueError):
                race.cpu_budget()

    def test_real_dispatch_bounds_workers_and_audits_complete_selection(self):
        history = 'TestTaskMigrationFromEveryPriorVersion'
        names = [*race.SERIAL_SQLITE, history, 'TestA', 'TestB', 'TestC', 'ExampleD', 'FuzzE', 'TestF']
        lock, barrier = threading.Lock(), threading.Barrier(4)
        active = peak = 0
        isolated_done, history_done = threading.Event(), threading.Event()
        calls = []
        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            nonlocal active, peak
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            calls.append(command)
            if '-list' in command:
                output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                return 0
            selected = command[command.index('-run') + 1][2:-2].split('|') if '-run' in command else None
            if selected == race.SERIAL_SQLITE:
                self.assertEqual(active, 0)
                self.assertEqual(env['GOMAXPROCS'], '4')
                output.write_text('\n'.join(map(json.dumps, events(selected))))
                isolated_done.set()
                return 0
            self.assertTrue(isolated_done.is_set())
            if selected == [history]:
                self.assertEqual(active, 0)
                self.assertEqual(env['GOMAXPROCS'], '4')
                self.assertIn('-timeout=15m', command)
                output.write_text('\n'.join(map(json.dumps, events(selected))))
                history_done.set()
                return 0
            self.assertTrue(history_done.is_set())
            self.assertEqual(env['GOMAXPROCS'], '1')
            with lock:
                active += 1
                peak = max(peak, active)
            barrier.wait(timeout=3)
            if '-run' in command:
                selected = command[command.index('-run') + 1][2:-2].split('|')
                output.write_text('\n'.join(map(json.dumps, events(selected))))
            else:
                self.assertIn('-p=1', command)
                output.write_text('other package passed\n')
            with lock:
                active -= 1
            return 0
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(race, 'run_command', side_effect=execute), \
             patch.object(race, 'cpu_budget', return_value=4):
            result = race.run_remainder([race.SQLITE, 'github.com/z-chenhao/assistant/new/pkg'],
                                        Path(directory), threading.Event())
        self.assertEqual(result['returncode'], 0)
        self.assertTrue(result['selection_complete'])
        self.assertTrue(result['owned_group_drained'])
        self.assertEqual(peak, 4)
        self.assertEqual(Counter(n for w in result['workers'] for n in w.get('tests', {})), Counter(names))
        for command in calls:
            for required in ('-race', '-count=1', '-timeout=15m'):
                self.assertIn(required, command)

    def test_web_extract_keeps_both_race_groups_within_one_runner_budget(self):
        owned_by_memory = 'TestWebPluginExtractLateForgetAndGuardianBeforePublication'
        required = {'TestWebPluginExtractHTML', 'TestWebPluginRouteSource', 'TestWebPluginExtractPDF'}
        names = sorted(set(race.SERIAL_SQLITE) | required | {owned_by_memory, 'TestUnrelated'})

        for failed in (None, 'TestWebPluginExtractHTML'):
            launched = []
            stopped = threading.Event()

            def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                metrics.update(owned_group_drained=True, cpu_seconds=.01)
                self.assertIn('-race', command)
                self.assertIn('-count=1', command)
                self.assertIn('-timeout=15m', command)
                if '-list' in command:
                    output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                    return 0
                self.assertEqual(env['GOMAXPROCS'], '2')
                picked = command[command.index('-run') + 1][2:-2].split('|')
                launched.extend(picked)
                output.write_text('\n'.join(map(json.dumps, events(picked))))
                return int(failed in picked)

            with self.subTest(failed=failed), tempfile.TemporaryDirectory() as directory, \
                 patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4):
                report = race.run_remainder([race.SQLITE], Path(directory), stopped,
                                            pattern=race.WEB_EXTRACT_SQLITE_PATTERN,
                                            exclude_parts=('memory',))
                self.assertEqual(report['selection_complete'], failed is None)
                self.assertEqual(report['returncode'], int(failed is not None))
                self.assertTrue(report['owned_group_drained'])
                self.assertFalse(stopped.is_set())
                self.assertEqual(report['excluded_tests'], [owned_by_memory])
                self.assertEqual(report['sqlite_workers'], 2)
                self.assertEqual(len(report['workers']), 2)
                self.assertEqual(Counter(launched), Counter(required))

    def test_artifact_and_mcp_batches_keep_flags_and_cover_every_selected_root(self):
        cases = [(feature, inherited, None) for feature, inherited in product(('Artifact', 'MCP'), (None, '2'))]
        cases.append(('Artifact', None, (1, 1)))
        for feature, inherited, shard in cases:
            pattern = race.SQLITE_PATTERNS[feature.lower() + '-sqlite']
            chosen = [f'Test{feature}New{i:02}' for i in reversed(range(19))]
            isolated = ['TestMCPPluginOriginalFrameWithFortyThousandTextBlocks',
                        'TestMCPPluginActualPagedFiveHundredToolsUseCompleteFrozenCatalog',
                        'TestMCPPluginOriginalSixteenPageFourThousandNinetySixEntryCatalog'] if feature == 'MCP' else []
            names = [*race.SERIAL_SQLITE, 'TestUnrelated', *chosen]
            if shard is not None:
                isolated = ['TestArtifactWorkbenchSearchDoesNotReserveWriter',
                            'TestArtifactQueryRecoveryFrozenDeadline']
                names.extend(isolated)
            with self.subTest(feature=feature, inherited=inherited, shard=shard), tempfile.TemporaryDirectory() as directory:
                selected = []
                def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                    metrics.update(owned_group_drained=True, cpu_seconds=.01)
                    if '-list' in command:
                        output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                        return 0
                    batch = command[command.index('-run') + 1][2:-2].split('|')
                    if batch == isolated:
                        self.assertEqual(selected, [])
                        self.assertEqual(env['GOMAXPROCS'], '4')
                    elif shard is not None:
                        self.assertEqual(env.get('GOMAXPROCS'), '2')
                    else:
                        self.assertEqual(env.get('GOMAXPROCS'), inherited if feature == 'Artifact' else '1')
                    selected.append(batch)
                    for flag in ('-p=1', '-race', '-count=1', '-timeout=15m'):
                        self.assertIn(flag, command)
                    output.write_text('\n'.join(map(json.dumps, events(batch))))
                    return 0
                with patch.dict(os.environ, {}), patch.object(race, 'run_command', side_effect=execute), \
                     patch.object(race, 'cpu_budget', return_value=4), \
                     patch.object(race, 'ThreadPoolExecutor', wraps=race.ThreadPoolExecutor) as pool:
                    os.environ.pop('GOMAXPROCS', None)
                    if inherited:
                        os.environ['GOMAXPROCS'] = inherited
                    result = race.run_remainder([race.SQLITE], Path(directory), threading.Event(),
                                                pattern=pattern, shard=shard)
                self.assertEqual(result['returncode'], 0)
                self.assertTrue(result['selection_complete'])
                self.assertEqual(result['isolated_tests'], isolated)
                if shard is not None:
                    pool.assert_called_once_with(max_workers=2)
                    self.assertEqual(result['sqlite_workers'], 2)
                    self.assertEqual(result['partition_strategy'], 'discovery_order')
                    self.assertEqual(selected[0], isolated)
                    self.assertCountEqual([root for batch in selected for root in batch], chosen + isolated)
                elif feature == 'Artifact':
                    pool.assert_called_once_with(max_workers=1)
                    self.assertEqual(result['sqlite_workers'], 1)
                    self.assertEqual(result['partition_strategy'], 'discovery_order')
                    self.assertEqual(selected, [chosen[:8], chosen[8:16], chosen[16:]])
                else:
                    pool.assert_called_once_with(max_workers=3)
                    self.assertEqual(result['sqlite_workers'], 3)
                    self.assertEqual(result['partition_strategy'], 'longest_measured_first')
                    self.assertEqual(selected[0], isolated)
                    self.assertCountEqual([root for batch in selected for root in batch], chosen + isolated)

    def test_large_inventory_uses_bounded_batches_and_checks_later_evidence(self):
        names = [*race.SERIAL_SQLITE, *[f'TestBatch{i:03}' for i in range(400)]]
        for fault in (None, 'missing', 'duplicate'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                lock = threading.Lock()
                active = peak = 0
                paths, selections = [], []

                def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                    nonlocal active, peak
                    metrics.update(owned_group_drained=True, cpu_seconds=.01)
                    if '-list' in command:
                        output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                        return 0
                    selected = command[command.index('-run') + 1][2:-2].split('|')
                    if selected == race.SERIAL_SQLITE:
                        self.assertEqual(active, 0)
                        self.assertEqual(env['GOMAXPROCS'], '4')
                    else:
                        self.assertLessEqual(len(selected), 32)
                        self.assertEqual(env['GOMAXPROCS'], '1')
                        with lock:
                            active += 1
                            peak = max(peak, active)
                            paths.append(output)
                            selections.extend(selected)
                        time.sleep(.002)
                        with lock:
                            active -= 1
                    observed = list(selected)
                    if 'TestBatch399' in observed:
                        if fault == 'missing':
                            observed.remove('TestBatch399')
                        elif fault == 'duplicate':
                            observed.append('TestBatch399')
                    output.write_text('\n'.join(map(json.dumps, events(observed))))
                    for flag in ('-race', '-count=1', '-timeout=15m'):
                        self.assertIn(flag, command)
                    return 0

                with patch.object(race, 'run_command', side_effect=execute), \
                     patch.object(race, 'cpu_budget', return_value=4):
                    result = race.run_remainder([race.SQLITE], Path(directory), threading.Event())
                self.assertEqual(result['returncode'] == 0, fault is None)
                self.assertEqual(result['selection_complete'], fault is None)
                self.assertEqual(Counter(selections), Counter(names[len(race.SERIAL_SQLITE):]))
                self.assertEqual(len(paths), len(set(paths)))
                self.assertGreater(len(paths), 3)
                self.assertLessEqual(peak, 3)
                self.assertTrue(result['owned_group_drained'])

    def test_reused_evidence_removes_all_prior_batches_before_memory_selection(self):
        with tempfile.TemporaryDirectory() as directory:
            folder = Path(directory) / 'evidence/race'
            folder.mkdir(parents=True)
            stale = [folder / name for name in ('sqlite-serial.log', 'sqlite-1.log', 'sqlite-9.log', 'sqlite-list.log', 'inventory.json')]
            for path in stale:
                path.write_text('prior run')
            unrelated = folder / 'retained-note.txt'
            unrelated.write_text('keep')

            def execute(selected, output, stopped, memory=False, pattern=None, shard=None, exclude_parts=()):
                self.assertTrue(memory)
                self.assertEqual(output, folder)
                self.assertTrue(all(not path.exists() for path in stale))
                self.assertEqual(unrelated.read_text(), 'keep')
                return dict(packages=selected, returncode=0, owned_group_drained=True)

            real_path = Path
            with patch.object(race, 'Path', side_effect=lambda value: real_path(directory) / value), \
                 patch.object(race, 'source_state', return_value={'source': 'fixed'}), \
                 patch.object(race.subprocess, 'check_output', return_value='\n'.join([race.SQLITE, race.BRIDGE, race.RECORDER])), \
                 patch.object(race.signal, 'signal'), \
                 patch.object(race, 'run_remainder', side_effect=execute):
                self.assertEqual(race.main('memory'), 0)
            self.assertTrue(json.loads((folder / 'inventory.json').read_text())['passed'])

    def test_locally_valid_partition_cannot_omit_a_global_root(self):
        names = [*race.SERIAL_SQLITE, 'TestA', 'TestB']
        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            if '-list' in command:
                output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
            else:
                selected = command[command.index('-run') + 1][2:-2].split('|')
                output.write_text('\n'.join(map(json.dumps, events(selected))))
            return 0
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(race, 'run_command', side_effect=execute), \
             patch.object(race, 'partitions', return_value=[['TestA']]), \
             patch.object(race, 'cpu_budget', return_value=4):
            result = race.run_remainder([race.SQLITE], Path(directory), threading.Event())
        self.assertNotEqual(result['returncode'], 0)
        self.assertFalse(result['selection_complete'])

    def test_cancellation_drains_all_four_real_owned_process_groups(self):
        with tempfile.TemporaryDirectory() as directory:
            folder, stopped = Path(directory), threading.Event()
            def execute(command, env, output, stop, metrics, *, stderr_path=None):
                if '-list' in command:
                    metrics.update(owned_group_drained=True, cpu_seconds=0)
                    output.write_text('TestA\nTestB\nTestC\n' + '\n'.join(race.SERIAL_SQLITE) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                    return 0
                selected = command[command.index('-run') + 1][2:-2].split('|') if '-run' in command else None
                if selected == race.SERIAL_SQLITE:
                    metrics.update(owned_group_drained=True, cpu_seconds=0)
                    output.write_text('\n'.join(map(json.dumps, events(selected))))
                    return 0
                ready = folder / (output.stem + '.ready')
                source = ('import os,signal,time; from pathlib import Path; '
                          'signal.signal(signal.SIGTERM,signal.SIG_IGN); '
                          f'Path({str(ready)!r}).write_text(str(os.getpid())); '
                          'time.sleep(60)')
                return run_command([sys.executable, '-c', source], env, output, stop, metrics)
            with patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4), \
                 ThreadPoolExecutor(max_workers=1) as pool:
                future = pool.submit(race.run_remainder,
                                     [race.SQLITE, 'github.com/z-chenhao/assistant/new/pkg'], folder, stopped)
                try:
                    deadline = time.monotonic() + 3
                    while len(list(folder.glob('*.ready'))) != 4 and time.monotonic() < deadline:
                        time.sleep(.02)
                    self.assertEqual(len(list(folder.glob('*.ready'))), 4)
                finally:
                    stopped.set()
                    result = future.result(timeout=12)
            self.assertNotEqual(result['returncode'], 0)
            self.assertTrue(result['owned_group_drained'])
            self.assertEqual(len(result['workers']), 5)
            for worker in result['workers']:
                self.assertEqual(worker['returncode'], 0 if worker['name'] == 'sqlite-serial' else 130)
                self.assertTrue(worker['owned_group_drained'])


class AppsRaceInventoryTests(unittest.TestCase):
    def test_app_stage_is_required_and_not_repeated_by_full_package_inventory(self):
        packages = [race.SQLITE, race.APP, race.BRIDGE, race.RECORDER, 'github.com/z-chenhao/assistant/extra']
        self.assertEqual(race.groups(packages, 'apps'), [('app', [race.APP])])
        for plan in (race.groups(packages), race.groups(packages, 'packages') + race.groups(packages, 'sqlite')):
            self.assertEqual(Counter(p for _, group in plan for p in group), Counter(packages))
        with self.assertRaises(ValueError):
            race.groups([p for p in packages if p != race.APP], 'apps')

    def test_app_batches_admit_new_roots_and_reject_missing_duplicate_foreign_failed_or_undrained_evidence(self):
        names = [f'TestAppsFeature{i}' for i in range(26)] + ['TestConnectedAppsNewRegression']
        for fault in (None, 'missing', 'duplicate', 'foreign', 'failed', 'not-drained'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                commands = []
                def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                    commands.append(command)
                    metrics.update(owned_group_drained=True, cpu_seconds=.01)
                    if '-list' in command:
                        self.assertEqual(command[command.index('-list') + 1], race.APP_PATTERN)
                        output.write_text('\n'.join(names) + '\nok\t' + race.APP + '\t0.01s\n')
                    else:
                        self.assertEqual(env['GOMAXPROCS'], '1')
                        selected = command[command.index('-run') + 1][2:-2].split('|')
                        self.assertLessEqual(len(selected), 12)
                        rows = events(selected, race.APP)
                        if 'TestConnectedAppsNewRegression' in selected:
                            if fault == 'missing': rows = rows[1:]
                            elif fault == 'duplicate': rows.append(rows[0])
                            elif fault == 'foreign': rows[0]['Package'] = race.SQLITE
                            elif fault == 'failed': rows[0]['Action'] = 'fail'
                            elif fault == 'not-drained': metrics['owned_group_drained'] = False
                        output.write_text('\n'.join(map(json.dumps, rows)))
                    return 0
                with patch.object(race, 'run_command', side_effect=execute), patch.object(race, 'cpu_budget', return_value=4):
                    result = race.run_batched_package(race.APP, Path(directory), threading.Event(), race.APP_PATTERN)
                self.assertEqual(result['returncode'] == 0, fault is None)
                self.assertEqual(result['expected_tests'], names)
                self.assertEqual(len(result['workers']), 4)
                self.assertLessEqual(result['cpu_budget'], 2)
                for command in commands:
                    for flag in ('-race', '-count=1', '-timeout=15m'):
                        self.assertIn(flag, command)

    def test_app_shards_execute_the_entire_discovered_inventory_once(self):
        deadlines = {'TestAppsDirectoryActualSourcePolicyPagesVersionAndColdLifecycle',
                     'TestGitHubDefaultProductionControlPollAndColdLifecycle'}
        names = [*sorted(deadlines), *(f'TestAppsFeature{i}' for i in range(27))]
        costs = {name: i + 1 for i, name in enumerate(names[:-1])}

        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            if '-list' in command:
                pattern = command[command.index('-list') + 1]
                output.write_text('\n'.join(name for name in names if re.search(pattern, name))
                                  + '\nok\t' + race.APP + '\t0.01s\n')
            else:
                selected = command[command.index('-run') + 1][2:-2].split('|')
                output.write_text('\n'.join(map(json.dumps, events(selected, race.APP))))
            return 0

        for count, pattern in ((3, race.APP_PATTERN), (3, '.'), (4, race.APP_PATTERN), (6, '.')):
            with self.subTest(count=count, pattern=pattern), tempfile.TemporaryDirectory() as directory, \
                 patch.object(race, 'run_command', side_effect=execute), \
                 patch.object(race, 'cpu_budget', return_value=4), \
                 patch.object(race, 'timing_hints', return_value=costs):
                combined = Counter()
                expected = [name for name in names if re.search(pattern, name)]
                for index in range(1, count + 1):
                    result = race.run_batched_package(race.APP, Path(directory), threading.Event(),
                                                      pattern, shard=(index, count))
                    self.assertEqual(result['returncode'], 0)
                    self.assertEqual(result['discovered_test_count'], len(expected))
                    self.assertEqual(result['cpu_budget'], 4)
                    isolated = set(result.get('isolated_tests', ()))
                    self.assertEqual(isolated, deadlines.intersection(result['expected_tests']))
                    if isolated:
                        first = result['workers'][0]
                        self.assertEqual(set(first['expected_tests']), isolated)
                        self.assertEqual(first['gomaxprocs'], 4)
                    self.assertTrue(all(worker['gomaxprocs'] == 1 for worker in result['workers'][bool(isolated):]))
                    combined.update(result['expected_tests'])
                self.assertEqual(combined, Counter(expected))

    def test_sharding_partitions_all_roots_exactly_once_and_rejects_invalid_specs(self):
        for bad in ('', '0/2', '3/2', '1/0', 'a/b', '1/2/3'):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                race.parse_shard(bad)
        self.assertEqual(race.parse_shard('1/2'), (1, 2))
        self.assertEqual(race.parse_shard('2/2'), (2, 2))
        with self.assertRaises(ValueError):
            race.main('packages', '1/2')
        names = [*race.SERIAL_SQLITE, race.SQLITE_MIGRATION_HISTORY,
                 *[f'TestMemoryItem{i:02}' for i in range(17)]]
        costs = {name: float(i + 1) for i, name in enumerate(names)}
        for total in (2, 3):
            with self.subTest(total=total):
                combined = []
                for idx in range(1, total + 1):
                    with tempfile.TemporaryDirectory() as directory:
                        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
                            metrics.update(owned_group_drained=True, cpu_seconds=.01)
                            if '-list' in command:
                                output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
                            else:
                                selected = command[command.index('-run') + 1][2:-2].split('|')
                                output.write_text('\n'.join(map(json.dumps, events(selected))))
                            return 0
                        with patch.object(race, 'run_command', side_effect=execute), \
                             patch.object(race, 'cpu_budget', return_value=4), \
                             patch.object(race, 'timing_hints', return_value=costs):
                            res = race.run_remainder([race.SQLITE], Path(directory), threading.Event(),
                                                     shard=(idx, total), exclude_parts=('sqlite-history',))
                        self.assertEqual(res['returncode'], 0)
                        self.assertTrue(res['selection_complete'])
                        self.assertEqual(res['shard'], f'{idx}/{total}')
                        self.assertEqual(res['sqlite_workers'], 4)
                        self.assertEqual(res['excluded_tests'], [race.SQLITE_MIGRATION_HISTORY])
                        isolated = set(res['expected_tests']).intersection(race.SERIAL_SQLITE)
                        self.assertCountEqual(res['isolated_tests'], isolated)
                        if isolated:
                            self.assertCountEqual(res['workers'][0]['expected_tests'], isolated)
                            self.assertEqual(res['workers'][0]['gomaxprocs'], 4)
                        combined.extend(res['expected_tests'])
                self.assertEqual(Counter(combined), Counter(n for n in names if n != race.SQLITE_MIGRATION_HISTORY))

    def test_bounded_batches_spread_heavy_tests_across_processes(self):
        heavy = [f'TestMemoryHeavy{i:02}' for i in range(8)]
        light = [f'TestMemoryLight{i:02}' for i in range(32)]
        names = [*race.SERIAL_SQLITE, *heavy, *light]
        costs = {n: 100.0 for n in heavy}
        costs.update({n: 2.0 for n in light})
        batches = []

        def execute(command, env, output, stopped, metrics, *, stderr_path=None):
            metrics.update(owned_group_drained=True, cpu_seconds=.01)
            if '-list' in command:
                output.write_text('\n'.join(names) + '\nok\t' + race.SQLITE + '\t0.01s\n')
            else:
                selected = command[command.index('-run') + 1][2:-2].split('|')
                if env['GOMAXPROCS'] == '1':
                    batches.append(selected)
                output.write_text('\n'.join(map(json.dumps, events(selected))))
            return 0

        with tempfile.TemporaryDirectory() as directory, \
             patch.object(race, 'run_command', side_effect=execute), \
             patch.object(race, 'cpu_budget', return_value=4), \
             patch.object(race, 'timing_hints', return_value=costs):
            res = race.run_remainder([race.SQLITE], Path(directory), threading.Event(), memory=True)
        self.assertEqual(res['returncode'], 0)
        self.assertTrue(res['selection_complete'])
        self.assertEqual(len(batches), 5)
        for batch in batches:
            self.assertLessEqual(len(batch), race.SQLITE_BATCH_SIZE)
            self.assertLessEqual(sum(costs[n] for n in batch), 220.0)
