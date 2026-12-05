"""Check partition completeness and the fail-closed required status."""
import json
import os
import unittest
import re
import shlex
import subprocess
import tempfile
from pathlib import Path
from textwrap import dedent
from unittest.mock import DEFAULT, patch

import ci
import race
import verify_channels
import verify_connected_apps_plugins
import verify_intelligent_ui
from runner import CORE, EXTENDED_GATE_ARGS, parse_shard
from go_domains import REQUIRED_RACE_PATTERNS, delegated_roots
from go_domains import matches as go_recipe_matches, recipes as go_recipes


class CIChecksTests(unittest.TestCase):
    def test_print_command_inspects_required_and_extended_lanes_from_an_empty_directory(self):
        with tempfile.TemporaryDirectory() as cwd:
            for mode, lane, expected in (
                ('--lane', 'browser-infra', 'test-infra'),
                ('--extended-product', 'full-2', '--gate recall'),
            ):
                with self.subTest(mode=mode):
                    output = subprocess.check_output(
                        ['python3', ci.__file__, mode, lane, '--print-command'], cwd=cwd, text=True)
                    self.assertIn(expected, output)
            self.assertEqual(list(Path(cwd).iterdir()), [])

    def test_exact_remote_content_cli_is_required(self):
        self.assertIn('task-code-exact-report', ci.CAPABILITIES)
        self.assertIn('--scenario task-code-exact-report', ci.command('capabilities-race'))
        root = Path(__file__).resolve().parents[2]
        help_text = subprocess.check_output(['python3', 'tests/system/verify_capabilities.py', '--help'], cwd=root, text=True)
        self.assertIn('task-code-exact-report', help_text)

    def test_real_coding_development_is_a_required_cold_environment_lane(self):
        root = Path(__file__).resolve().parents[2]
        lanes = {row['lane'] for row in ci.plan('system')['include']}
        self.assertIn('coding-development', lanes)
        self.assertEqual(shlex.split(ci.command('coding-development')), [
            'GOMAXPROCS=2', 'make', 'test-coding-development',
            'CODING_DEVELOPMENT_EVIDENCE=evidence/coding-development',
        ])
        dry = subprocess.check_output(['make', '-n', 'test-coding-development'], cwd=root, text=True)
        self.assertIn('tests/system/verify_coding_development.py', dry)
        inventory = subprocess.check_output(['go', 'test', './internal/agent/sqlite', '-list', '^TestCodingDevelopment'], cwd=root, text=True)
        names = re.findall(r'^(TestCodingDevelopment\w+)$', inventory, re.MULTILINE)
        self.assertGreaterEqual(len(names), 2)
        pattern = shlex.split(ci.RACE)[shlex.split(ci.RACE).index('-run') + 1]
        for name in names:
            self.assertRegex(name, pattern)

    def test_coding_container_gate_is_real_required_and_digest_pinned(self):
        root = Path(__file__).resolve().parents[2]
        lanes = {row['lane'] for row in ci.plan('system')['include']}
        self.assertIn('coding-environment', lanes)
        self.assertEqual(shlex.split(ci.command('coding-environment')), [
            'GOMAXPROCS=2', 'make', 'test-coding-environment',
            'CODING_ENV_EVIDENCE=evidence/coding-environment',
        ])
        dry = subprocess.check_output(['make', '-n', 'test-coding-environment'], cwd=root, text=True)
        self.assertIn('tests/system/entrypoint.py tests/system/verify_coding_container.py', dry)
        script = (root / 'tests/system/verify_coding_container.py').read_text()
        self.assertIn("STEWARD_TEST_PROJECT_CONTAINER_IMAGE=image", script)
        self.assertIn('actual != artifact', script)
        self.assertNotIn('skipTest', script)
        self.assertIn('./internal/computer/projectcontainer', shlex.split(ci.RACE))
    def test_coding_candidates_and_parallel_workspaces_remain_required_races(self):
        root = Path(__file__).resolve().parents[2]
        args = shlex.split(ci.RACE)
        self.assertIn('./internal/coding', args)
        shards = {row['lane'] for row in ci.plan('system')['include']} & ci.ARTIFACT_RACE_LANES.keys()
        self.assertEqual(sorted(ci.command(lane).splitlines()[-1] for lane in shards),
                         [f'exec python3 tests/system/race.py --part capabilities-sqlite --shard {index}/3 --exclude-part memory'
                          for index in range(1, 4)])
        self.assertIn('-race', args)
        pattern = args[args.index('-run') + 1]
        self.assertEqual(pattern, race.CAPABILITIES_SQLITE_PATTERN)
        output = subprocess.check_output(['go', 'test', './internal/coding',
            './internal/agent/sqlite', './internal/app', '-list',
            '^Test(Coding(Check|Project|Environment|Container|Architecture|Development)|TaskCode|CandidateSnapshot|ReviewSnapshot)'], cwd=root, text=True)
        names = re.findall(r'^(Test\w+)$', output, re.MULTILINE)
        self.assertGreaterEqual(len(names), 4, 'the actual Go regression inventory must be nonempty')
        for name in names:
            self.assertRegex(name, pattern, name + ' is missing from required coding races')

    def test_go_partitions_keep_all_roots_and_original_package_alarm(self):
        root = Path(__file__).resolve().parents[2]
        def dry_run(*targets):
            commands = subprocess.check_output(['make', '--no-print-directory', '-n', *targets], cwd=root, text=True)
            return [shlex.split(line) for line in commands.splitlines() if line.startswith('go test ')]
        partitions = dry_run('test-go')
        lanes = {row['lane'] for row in ci.plan('software')['include']}
        self.assertIn('--suite core --package other --exclude-required-races', ci.command('go'))
        self.assertIn('--suite core --package sqlite --workers 3 --exclude-required-races', ci.command('go-core-sqlite'))
        self.assertEqual(dry_run('test-go-core', 'test-go-domains'), partitions)
        self.assertEqual(go_recipes('core') + go_recipes('domains'), [recipe[6:-1] for recipe in partitions])
        domain_lanes = [lane for lane in lanes if lane.startswith('go-domains')]
        domain_commands = [shlex.split(line) for lane in domain_lanes for line in ci.command(lane).splitlines()
                           if not line.startswith('exec python3 tests/system/race.py ')]
        self.assertCountEqual([args[args.index('--package') + 1] for args in domain_commands],
                              ('app', 'sqlite', 'web', 'other'))
        self.assertTrue(all(args[:2] == ['python3', 'tests/system/go_domains.py'] for args in domain_commands))
        self.assertCountEqual([args[args.index('--package') + 1] for args in domain_commands
                               if '--exclude-required-races' in args], ('app', 'sqlite', 'other', 'web'))
        self.assertEqual(len(partitions), 7)
        for tokens in partitions:
            self.assertIn('-timeout=15m', tokens)
            self.assertEqual(tokens[tokens.index('-p') + 1], '1')
            self.assertIn('-count=1', tokens)
            self.assertIn('./...', tokens)
        def selected(tokens, name):
            include = '-run' not in tokens or bool(re.search(tokens[tokens.index('-run') + 1], name))
            exclude = '-skip' in tokens and bool(re.search(tokens[tokens.index('-skip') + 1], name))
            return include and not exclude
        for folder in ('cmd', 'internal', 'pkg', 'examples'):
            for source in (root / folder).rglob('*_test.go'):
                for name in re.findall(r'^func (Test\w+)\(t \*testing.T\)', source.read_text(), re.MULTILINE):
                    self.assertEqual(sum(selected(tokens, name) for tokens in partitions), 1, f'{source}: {name} must run exactly once')
                    self.assertEqual([bool(go_recipe_matches(name, tokens[6:-1])) for tokens in partitions],
                                     [selected(tokens, name) for tokens in partitions])

    def test_delegated_ordinary_tests_run_in_their_race_lanes_and_keep_browser_coverage(self):
        from go_domains import RACE_OWNERS

        root = Path(__file__).resolve().parents[2]
        for suite, owners in RACE_OWNERS.items():
            ordinary = go_recipes(suite)
            for (lane, package), names in owners.items():
                path = './' + package.removeprefix('github.com/z-chenhao/assistant/')
                commands = []
                for line in ci.command(lane).splitlines():
                    recipe = shlex.split(line)
                    if recipe[0] == 'make':
                        dry = subprocess.check_output(['make', '--no-print-directory', '-n', *recipe[1:]],
                                                      cwd=root, text=True)
                        commands.extend(shlex.split(command) for command in dry.splitlines())
                for name in names:
                    relevant = 0
                    for args in commands:
                        if path not in args or '-race' not in args or '-count=1' not in args:
                            continue
                        selector = [item for flag in ('-run', '-skip') if flag in args
                                    for item in (flag, args[args.index(flag) + 1])]
                        if not selector or go_recipe_matches(name, selector):
                            relevant += 1
                    self.assertEqual(relevant, 1, f'{lane} must execute {path}/{name} with -race exactly once')
                    self.assertEqual(sum(bool(go_recipe_matches(name, flags)) for flags in ordinary), 1, name)
        browser = subprocess.check_output(['make', '--no-print-directory', '-n', 'test-browser-apps-memory-inspector'],
                                          cwd=root, text=True)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', browser)
        for name in RACE_OWNERS['core']['memory-context', race.APP]:
            self.assertIn(name, browser)

    def test_prompt_partitions_keep_inheritance_and_managed_lifecycles_required(self):
        software = [ci.command(row['lane']) for row in ci.plan('software')['include']]
        self.assertEqual(sum('test-tool-discovery' in shlex.split(command) for command in software), 1)
        self.assertFalse(any('test-prompts' in shlex.split(command) for command in software))
        root = Path(__file__).resolve().parents[2]
        commands = subprocess.check_output(['make', '-n', 'test-prompts'],
                                           cwd=root, text=True)
        patterns = []
        for line in commands.splitlines():
            tokens = shlex.split(line)
            if '-run' in tokens:
                self.assertNotIn('-timeout', tokens)
                patterns.append(tokens[tokens.index('-run') + 1])
        self.assertEqual(len(patterns), 4)
        required = {
            'TestAgentStartsWithOneFrozenSystemMessage',
            'TestChildInheritsOnlyFrozenSystemSections',
            'TestContextRolesAndFrozenResources',
            'TestRecallFrozenPerTurnAndFenced',
            'TestContextInspectionRealMainRootChildAndReplayPreservesSnapshots',
            'TestMemoryCompactionPreservesMixedCodeBusinessReceipt',
        }
        # New lifecycle cases in these families must remain reachable without
        # extending a hand-maintained list of individual regression names.
        families = re.compile(r'^Test(?:ComputerPlugin|CodingPlugin|ShellPlugin|'
                              r'FilePlugin|CodeModePlugin|DelegationPlugin|'
                              r'DelegationMethods|FeedbackPlugin|Progress|TaskPlugin|'
                              r'SkillPlugin|ScheduleGuidance|ScheduleThreshold|Conversation|RecallPlugin|ContextPlugin|ContextPureSelection|'
                              r'SemanticCompactionPlugin|PluginSnapshotWithoutCatalog|'
                              r'V64ComputerActionPlan|V63TaskLabel|V62NativePluginBinding|'
                              r'V61CodingMethods|V60ShellMethod|V59FileMethod|'
                              r'V58CodeDescription|V52FeatureSnapshot)')
        for folder in ('internal/agent', 'internal/agent/sqlite'):
            for source in (root / folder).glob('*_test.go'):
                names = re.findall(r'^func (Test\w+)\(t \*testing.T\)',
                                   source.read_text(), re.MULTILINE)
                required.update(name for name in names if families.match(name))
        for name in sorted(required):
            self.assertEqual(sum(bool(re.fullmatch(pattern, name)) for pattern in patterns),
                             1, f'{name} must run in exactly one prompt partition')

    def test_required_web_lane_reaches_settings_and_task_regressions(self):
        # Standalone scenarios protect a flow only when the required lane runs it.
        scenarios = ('preference_settings', 'memory_inspection', 'attention_workspace',
                     'sending_feedback', 'live_updates', 'streaming_replies',
                     'inspection_relationships', 'capability_settings',
                     'dependency_recovery', 'native_components', 'rich_replies',
                     'account_presentation', 'native_trace_inspection',
                     'page_transitions', 'model_connections', 'task_control_components',
                     'browser_demonstration')
        lanes = {row['lane']: row for row in ci.plan('system')['include']}
        web_lanes = [lane for name, lane in lanes.items() if name.startswith('channels-web-')]
        self.assertEqual(len(web_lanes), ci.CHANNEL_WEB_SHARDS)
        for lane in web_lanes:
            self.assertEqual(lane['browser'], 'true')
            self.assertIn('entrypoint.py tests/system/verify_channels.py', ci.command(lane['lane']))
        report = dict(checks=[], scenarios={})
        binary = Path('/unused/steward')
        with tempfile.TemporaryDirectory() as temporary, \
             patch.multiple(verify_channels, **dict.fromkeys(scenarios, DEFAULT)) as checks:
            evidence = Path(temporary) / 'report.json'
            for name, check in checks.items():
                check.__name__ = name
            verify_channels.CHANNEL_GROUPS['web'](binary, evidence, report)
        for name in scenarios:
            checks[name].assert_called_once()
        for name in ('preference_settings', 'page_transitions', 'model_connections',
                     'task_control_components', 'capability_settings', 'browser_demonstration'):
            actual_binary, isolated, actual_report = checks[name].call_args.args
            self.assertEqual(actual_binary, binary)
            self.assertEqual(isolated.name, evidence.name)
            self.assertEqual(isolated.parent.name, name)
            self.assertEqual(isolated.parent.parent.parent, evidence.parent)
            self.assertFalse(isolated.parent.parent.exists())
            self.assertIsNot(actual_report, report)

    def test_web_fixture_admission_preserves_cpu_affinity_and_parent_limit(self):
        binary = Path('/unused/steward')
        with tempfile.TemporaryDirectory() as temporary:
            evidence = Path(temporary) / 'report.json'
            for affinity, limit, jobs in ((4, '', 1), (16, '4', 1), (16, '', 4)):
                with self.subTest(affinity=affinity, limit=limit), \
                     patch.dict(race.os.environ, GOMAXPROCS=limit), \
                     patch.object(race.os, 'cpu_count', return_value=32), \
                     patch.object(race.os, 'sched_getaffinity', return_value=set(range(affinity)), create=True), \
                     patch.object(verify_channels, 'run_cases', return_value=[]) as pool:
                    verify_channels.web_channels(binary, evidence, dict(checks=[], scenarios={}))
                cases, _, admitted = pool.call_args.args
                self.assertEqual(len(cases), 17)
                self.assertEqual(len(set(cases)), 17)
                self.assertEqual(admitted, jobs)

    def test_connected_apps_and_browser_regressions_are_required_software_lanes(self):
        root = Path(__file__).resolve().parents[2]
        lanes = {row['lane']: row for row in ci.plan('software')['include']}
        self.assertEqual(ci.command('connected-apps'),
                         'make -j2 test-connected-apps-race test-connected-apps-sqlite '
                         "APPS_RACE_CPUS=1 APPS_SQLITE_RACE_ARGS='--exclude-part memory --exclude-part capabilities-sqlite'")
        self.assertIn('connected-apps', lanes)
        app_lanes = sorted(lane for lane in lanes if lane.startswith('connected-apps-app-'))
        self.assertEqual([ci.command(lane) for lane in app_lanes],
                         [f'python3 tests/system/race.py --part apps --shard {index}/3' for index in range(1, 4)])
        self.assertEqual(
            subprocess.check_output(['make', '--no-print-directory', '-n', 'test-connected-apps-core', 'test-connected-apps-app'], cwd=root, text=True),
            subprocess.check_output(['make', '--no-print-directory', '-n', 'test-connected-apps'], cwd=root, text=True),
        )
        workflow = (root / '.github/workflows/regression.yml').read_text()
        race_packages = workflow.split('  race-packages:\n', 1)[1].split('  race-sqlite:\n', 1)[0]
        self.assertEqual(re.findall(r"part: app, shard: '([^']+)'", race_packages),
                         [f'{index}/3' for index in range(1, 4)])
        self.assertIn('args+=(--shard "$RACE_SHARD")', race_packages)
        self.assertEqual(shlex.split(ci.command('browser-infra')),
                         ['GOMAXPROCS=2', 'make', '-j3', 'test-browser-web', 'test-infra', 'WEB_BROWSER_GO_CPUS=1'])
        self.assertEqual(lanes['browser-infra']['browser'], 'true')
        self.assertEqual(lanes['browser-infra']['frontend'], 'true')
        selected = ['test-browser-web']
        for lane in ('browser-apps', 'lint'):
            self.assertEqual(lanes[lane]['browser'], 'true')
            recipe = ci.command(lane).replace("\\\n", "").splitlines()
            commands = [shlex.split(line.removeprefix('GOMAXPROCS=2 ').removesuffix(' &')) for line in recipe]
            browser_job, = [args for args in commands if args[:2] == ['make', '-j2']]
            selected.extend(browser_job[2:])
        self.assertEqual(len(selected), len(set(selected)))
        self.assertCountEqual(
            subprocess.check_output(['make', '--no-print-directory', '-n', *selected], cwd=root, text=True).splitlines(),
            subprocess.check_output(['make', '--no-print-directory', '-n', 'test-browser'], cwd=root, text=True).splitlines(),
        )
        dry_run = subprocess.check_output(['make', '-n', 'test-browser'],
                                          cwd=root, text=True)
        patterns, selected_go = [], set()
        declarations = {
            package: {name for source in (root / package).glob('*_test.go')
                      for name in re.findall(r'^func (Test\w+)\(', source.read_text(), re.M)}
            for package in ('./internal/app', './internal/interaction/web')
        }
        for line in dry_run.splitlines():
            tokens = shlex.split(line)
            if '-run' in tokens:
                selector = tokens.index('-run')
                package, pattern = tokens[selector - 1], tokens[selector + 1]
                patterns.append(pattern)
                exact = re.fullmatch(r'\^(Test\w*)(?:\(([\w|]+)\))?\$', pattern)
                self.assertIsNotNone(exact, f'{package} browser selector must name exact tests')
                prefix, alternatives = exact.groups()
                for test in (prefix + suffix for suffix in (alternatives or '').split('|')):
                    self.assertIn(test, declarations[package], f'{package} browser test {test} is not declared')
                    self.assertNotIn((package, test), selected_go, f'{package} browser test {test} is repeated')
                    selected_go.add((package, test))
        for test in ('TestAppsClientActualBrowserOriginalControlsAndStyles',
                     'TestAppsBrowserActualOpaqueWorkerTransport',
                     'TestAppsInterfaceActualManagedBrowserLifecycle',
                     'TestComposerModelsBrowserLoadingAndRefresh',
                     'TestMemoryMaintenanceBrowser',
                     'TestTracePageBrowserKeepsOneFrozenAssetVersion',
                     'TestWorkbenchBrowserOriginalStylesAndPinnedUpdates',
                     'TestTraceWorkbenchBrowserReadOnlyControls',
                     'TestTraceWorkbenchBrowserManagedTreeAndColumnPolicies',
                     'TestTraceTimelineMalformedProjectionKeepsOriginalSSR',
                     'TestTraceBrushActualDelayedRepliesCoalesceAndCancel',
                     'TestTraceActivityActualDelayedRepliesCoalesceAndCancel',
                     'TestTraceProgramActualOpaqueWorkerDeniesEffectsAndTerminatesFailures'):
            self.assertTrue(any(re.fullmatch(pattern, test) for pattern in patterns),
                            f'{test} is missing from the required browser recipe')


    def test_default24_discovery_requires_actual_stock_cli_system_gate(self):
        from runner import REGISTRY
        lanes = {lane['lane'] for lane in ci.plan('system')['include']}
        self.assertIn('plugin-contracts', lanes)
        command = ci.command('plugin-contracts')
        self.assertIn('make build', command)
        self.assertEqual(command.count('--gate tool-discovery-plugins'), 1)
        self.assertEqual(REGISTRY['tool-discovery-plugins'], 'verify_tool_discovery_plugins.py')
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)

    def test_github_requires_real_source_lifecycle_and_independent_owner_races(self):
        from runner import REGISTRY
        root = Path(__file__).resolve().parents[2]
        self.assertIn('github-plugins', {r['lane'] for r in ci.plan('system')['include']})
        command = ci.command('github-plugins')
        build, watcher, races, _ = command.splitlines()
        self.assertEqual(build, 'make build')
        self.assertEqual(watcher, 'make test-github-plugins-watcher')
        self.assertEqual(shlex.split(races), ['make', '-j2', 'test-github-plugins-bundle',
            'test-github-plugins-sqlite', 'GITHUB_BUNDLE_RACE_CPUS=1', 'GITHUB_SQLITE_RACE_ARGS=--exclude-part memory --exclude-part migration-catalog'])
        self.assertEqual(command.count('--gate github-plugins'), 1)
        self.assertEqual(REGISTRY['github-plugins'], 'verify_github_plugins.py')
        recipe = subprocess.check_output(['make', '--no-print-directory', '-n', 'test-github-plugins'],
            cwd=root, text=True)
        self.assertIn('scripts/build-plugins.sh', recipe)
        isolated, direct = [line for line in recipe.splitlines() if line.startswith('STEWARD_TEST_APP_DEFAULT_BUNDLE=')]
        watcher_args, bundle_args = shlex.split(isolated), shlex.split(direct)
        for args in (watcher_args, bundle_args):
            for flag in ('-race', '-count=1', '-timeout=15m', './internal/app'):
                self.assertIn(flag, args)
            self.assertNotIn('./internal/agent/sqlite', args)
        pattern = bundle_args[bundle_args.index('-run') + 1]
        watcher_pattern = watcher_args[watcher_args.index('-run') + 1]
        self.assertEqual(bundle_args[bundle_args.index('-skip') + 1], watcher_pattern)
        self.assertEqual(pattern, race.GITHUB_SQLITE_PATTERN)
        self.assertNotRegex('TestShippedPluginDistributionRejectsPartialNativeFallback', pattern)
        self.assertEqual(watcher_pattern, '^TestGitHubDefaultProductionControlPollAndColdLifecycle$')
        self.assertIn('python3 tests/system/race.py --part github-sqlite', recipe)
        concurrent_recipe = subprocess.check_output(['make', '--no-print-directory', '-n', *shlex.split(races)[1:]],
            cwd=root, text=True).splitlines()
        self.assertCountEqual(concurrent_recipe, ['GOMAXPROCS=1 ' + direct,
            'python3 tests/system/race.py --part github-sqlite --exclude-part memory --exclude-part migration-catalog'])
        for name in ('TestGitHubBootstrapIndependentOracleAndOriginalSelection',
                     'TestGitHubDefaultProductionControlPollAndColdLifecycle',
                     'TestGitHubNativeReadingMatchesOriginal27Cases',
                     'TestGitHubPluginBadInitialPlanCannotReadCredentialOrSource',
                     'TestMigrationCatalogContainsEveryForwardSource'):
            self.assertIsNotNone(re.fullmatch(pattern, name), name)
        self.assertNotIn('|| true', command)

    def test_artifact_requires_actual_owner_lifecycle_and_no_native_fallback(self):
        from runner import REGISTRY
        from verify_artifact_plugins import APP_TESTS, actual_app
        lanes = {r['lane'] for r in ci.plan('system')['include']}
        self.assertIn('artifact-plugins', lanes)
        shards = sorted(lane for lane in lanes if lane.startswith('artifact-race-'))
        self.assertEqual([ci.command(lane).splitlines()[0] for lane in shards],
                         [f'python3 tests/system/race.py --part artifact-sqlite --shard {index}/3 --exclude-part memory --exclude-part migration-catalog'
                          for index in range(1, 4)])
        command = ci.command('artifact-plugins')
        make_command, gate_command = (shlex.split(line) for line in command.splitlines())
        self.assertEqual(make_command[:2], ['make', 'test-artifact-plugins-core'])
        self.assertEqual(gate_command[0], 'STEWARD_TEST_ARTIFACT_APP_RACE=1')
        self.assertEqual(command.count('--gate artifact-plugins'), 1)
        self.assertEqual(REGISTRY['artifact-plugins'], 'verify_artifact_plugins.py')
        root = Path(__file__).resolve().parents[2]
        lane_recipe = subprocess.check_output([make_command[0], '-n', *make_command[1:]], cwd=root, text=True)
        lane_args = shlex.split(lane_recipe)
        self.assertEqual(lane_args[lane_args.index('-skip') + 1], '^(' + '|'.join(APP_TESTS) + ')$')
        events = '\n'.join(json.dumps(dict(Test=name, Action='pass')) for name in APP_TESTS)
        with (tempfile.TemporaryDirectory() as scratch,
              patch.dict('os.environ', {'STEWARD_TEST_ARTIFACT_APP_RACE': '1'}),
              patch('verify_artifact_plugins.owned_run',
                    return_value=subprocess.CompletedProcess([], 0, stdout=events, stderr='')) as run_app):
            actual_app(root / 'bin/steward', Path(scratch) / 'artifact.json')
        self.assertEqual(run_app.call_args.args[0][2:6], ['-race', '-p', '1', '-timeout=15m'])
        self.assertIsNone(run_app.call_args.kwargs['timeout'])
        recipe = subprocess.check_output(['make', '-n', 'test-artifact-plugins'], cwd=root, text=True)
        self.assertIn('scripts/build-plugins.sh', recipe)
        self.assertIn('STEWARD_TEST_APP_DEFAULT_BUNDLE=', recipe)
        args = shlex.split(recipe)
        self.assertNotIn('-skip', args)
        for flag in ('-race', '-count=1', '-timeout=15m'):
            self.assertIn(flag, args)
        pattern = args[args.index('-run') + 1]
        self.assertEqual(pattern, race.ARTIFACT_SQLITE_PATTERN)
        self.assertNotIn('./internal/agent/sqlite', args)
        self.assertIn('python3 tests/system/race.py --part artifact-sqlite', recipe)
        self.assertEqual(race.SQLITE_PATTERNS['artifact-sqlite'], pattern)
        for name in ('TestArtifactDefaultProductionOwnerWithoutModelAndColdLifecycle',
                     'TestArtifactFreshUnbundledProductionOwnerCannotUseNative',
                     'TestArtifactDefaultProductionHTTPChannelsFreezeCreationTypeAcrossVersions',
                     'TestArtifactWorkbenchPRHandoffRetainsAssociationAndFencesJointCommit',
                     'TestArtifactWorkbenchActualReadAndSearchMatchIndependentNativeOracle',
                     'TestArtifactWorkbenchActualMediaKindsMatchIndependentNativeOracle',
                     'TestArtifactWorkbenchActualOutputAndCleanupMatchIndependentNativeOracle',
                     'TestArtifactWorkbenchActualChannelImportRetainsRecipeAndOriginalDedup',
                     'TestArtifactWorkbenchTaskLifetimeAndRetentionAfterTaskEnd',
                     'TestArtifactWorkbenchActualCodingReportUsesIndependentCreationVersion',
                     'TestArtifactWorkbenchCodingCommitKeepsBothMethodsBehindLateRevocation',
                     'TestArtifactWorkbenchOwnerLegacyEvidenceIsMigrationOnlyAndActivationClosesIt',
                     'TestArtifactWorkbenchCleanupRevalidatesWholeSetBeforeDeletion',
                     'TestArtifactWorkbenchOwnerForgetAfterStagingRejectsPublication',
                     'TestArtifactWorkbenchCleanupLateRevocationNeverDeletes',
                     'TestArtifactWorkbenchEffectPreparesBeforeDispatchAndReconcilesWithoutCandidate',
                     'TestV68ArtifactRecipeMigrationPreservesOriginalFactsAndNativeBoundary',
                     'TestMigrationCatalogContainsEveryForwardSource'):
            self.assertIsNotNone(re.fullmatch(pattern, name), name)
        self.assertNotIn('|| true', command)

    def test_tool_discovery_requires_owned_races_and_forward_schema_catalog(self):
        root = Path(__file__).resolve().parents[2]
        command = shlex.split(ci.command('tool-discovery'))
        self.assertEqual(command, ['make', 'test-tool-discovery', 'TOOL_DISCOVERY_RACE_ARGS=--exclude-part memory'])
        make = ['make', '--no-print-directory', '-n']
        local_recipe = shlex.split(subprocess.check_output([*make, command[1]], cwd=root, text=True))
        ci_recipe = shlex.split(subprocess.check_output([*make, *command[1:]], cwd=root, text=True))
        self.assertEqual(local_recipe, ['python3', 'tests/system/race.py', '--part', 'tool-discovery'])
        self.assertEqual(ci_recipe, [*local_recipe, '--exclude-part', 'memory'])
        for name in ('TestSkillPluginPrivateResourceBinaryAndLateForget',
                     'TestToolDiscoveryLateForgetRejectsReplyWithoutHoldingSQLiteWriter',
                     'TestToolDiscoveryNativeLateForgetRejectsStreamedReply'):
            self.assertIsNotNone(re.fullmatch(race.TOOL_DISCOVERY_PATTERN, name))
            self.assertIsNotNone(re.search(race.MEMORY_PATTERN, name))
        self.assertIn('TestToolDiscoveryActualFrozenMetadataBeyondOrdinaryInputLimit', race.SERIAL_SQLITE)
        pattern = race.TOOL_DISCOVERY_PATTERN
        for name in ('TestToolDiscoveryOriginal288FrozenRankings',
                     'TestToolDiscoveryActualNative500AndWorkerCodeSearchWithoutGrantingAccess',
                     'TestToolDiscoveryAcceptedCacheQuarantineAndOldVMFences',
                     'TestToolDiscoveryCacheCommitFailureNeverAcknowledgesUnretainedReply',
                     'TestToolDiscoveryLateForgetRejectsReplyWithoutHoldingSQLiteWriter',
                     'TestToolDiscoveryActualColdVMRecoversFrozenReplyAndOriginalRankVersion',
                     'TestToolDiscoveryActualFrozenRunChildUpgradeRollbackRetireAndDisable',
                     'TestToolDiscoveryRealVMRepliesStayByteStableAcrossNestedSuspension',
                     'TestToolDiscoveryDeclaredBadPlanCannotRestoreNativeOrLoadForeignTools',
                     'TestToolDiscoveryActualFrozenMetadataBeyondOrdinaryInputLimit',
                     'TestMigrationCatalogContainsEveryForwardSource'):
            self.assertIsNotNone(re.fullmatch(pattern, name))

    def test_all_core_gates_run_once(self):
        lanes = {lane['lane'] for lane in ci.plan('system')['include']}
        commands = [shlex.split(line) for lane in lanes for line in ci.command(lane).splitlines()]
        gates = [next_arg for args in commands for arg, next_arg in zip(args, args[1:])
                 if arg == '--gate' and next_arg in CORE]
        self.assertCountEqual(gates + ['channels'], CORE)
        self.assertNotIn('local-provider', EXTENDED_GATE_ARGS)
        for kind in ('software', 'system'):
            for lane in ci.plan(kind)['include']:
                self.assertTrue(ci.command(lane['lane']))
        self.assertEqual({name for name in lanes if name.startswith('channels-')}, set(ci.CHANNEL_LANES))

    def extended_product_lanes(self):
        workflow = (Path(__file__).resolve().parents[2] / '.github/workflows/regression.yml').read_text()
        full_job, _, remainder = workflow.partition('  product-shards:\n')
        shard_job = remainder.split('  race-packages:\n', 1)[0]
        for job in (full_job, shard_job):
            self.assertIn('CI_LANE: ${{ matrix.lane }}', job)
            self.assertIn('--extended-product "$CI_LANE"', job)
        return re.findall(r"\{lane: ([a-z0-9-]+), browser: '(true|false)'\}", shard_job)

    def test_required_and_extended_web_channels_execute_the_same_disjoint_actions(self):
        web = [(lane, browser) for lane, browser in self.extended_product_lanes() if lane.startswith('channels-web-')]
        self.assertEqual(web, [(f'channels-web-{i}', 'true') for i in range(1, ci.CHANNEL_WEB_SHARDS + 1)])
        selected = []
        transport_lanes = []
        for lane, _ in web:
            command = ci.command(lane)
            spec = re.search(r'--web-shard (\d+/\d+)', command)[1]
            selected.extend(verify_channels.web_actions(parse_shard(spec)))
            if '--transport-evidence' in command:
                transport_lanes.append(lane)
                self.assertIn('--transport-evidence evidence/channels-transport/report.json', command)
                self.assertEqual(command.count('make build'), 1)
            self.assertNotIn('--transport-evidence', ci.extended_product_command(lane))
        self.assertCountEqual(selected, verify_channels.web_actions())
        self.assertEqual(len(set(selected)), len(selected))
        self.assertEqual(transport_lanes, ['channels-web-3'])
        self.assertEqual(EXTENDED_GATE_ARGS['channels'], ('--group', 'transport'))

    def test_extended_product_jobs_cover_every_full_gate_once(self):
        root = Path(__file__).resolve().parents[2]
        workflow = (root / '.github/workflows/regression.yml').read_text()
        full_job = workflow.split('  full:\n', 1)[1].split('  product-shards:\n', 1)[0]
        standalone = re.search(r'lane: \[([a-z0-9, -]+)\]', full_job)[1].split(', ')
        # Keep the Web lock installation once in Extended; the product
        # drivers load the built distribution and guest-browser dependencies.
        shards = workflow.split('  product-shards:\n', 1)[1].split('  race-packages:\n', 1)[0]
        self.assertEqual(re.findall(r'^ +frontend: (.+)$', full_job + shards, re.M),
                         ["${{ matrix.lane == 'full-3' && 'true' || 'false' }}"])
        self.assertIn('full-3', standalone)
        anchored = [lane for lane, _ in self.extended_product_lanes()]
        self.assertCountEqual([*standalone, *anchored], list(ci.EXTENDED_PRODUCT_GATES))
        command = ['python3', 'tests/system/runner.py']
        entire = json.loads(subprocess.check_output([*command, '--suite', 'full', '--list'], cwd=root))
        combined = []
        for lane in (*standalone, *anchored):
            prepare, drive = ci.extended_product_command(lane).rsplit('\n', 1)
            if lane in anchored:
                recipe = ci.channel_checks(lane) if lane in ci.CHANNEL_LANES else ci.command(lane)
                self.assertEqual(shlex.split(prepare), ['bash', '-eu', '-c', recipe])
                self.assertNotIn('--gate', recipe)
            else:
                self.assertEqual(shlex.split(prepare), ['make', 'build'])
            argv = shlex.split(drive)
            if lane in ('channels-web-1', 'channels-web-2', 'channels-web-4', 'full-3'):
                self.assertEqual(argv[:5], ['exec', 'env', 'GOMAXPROCS=2', *command])
                self.assertEqual(argv[argv.index('--gate-jobs') + 1], '2')
            else:
                self.assertEqual(argv[:3], ['exec', *command])
                self.assertNotIn('--gate-jobs', argv)
            self.assertIn('--split-product-gates', argv)
            combined.extend(json.loads(subprocess.check_output([*argv[1:], '--list'], cwd=root)))
        self.assertTrue(entire)
        self.assertCountEqual([gate['name'] for gate in combined], [gate['name'] for gate in entire])
        self.assertEqual(len({gate['name'] for gate in entire}), len(entire))

    def test_extended_sqlite_jobs_require_every_root_and_migration(self):
        root = Path(__file__).resolve().parents[2]
        packages, _, workflow = (root / '.github/workflows/regression.yml').read_text().partition('  race-sqlite:\n')
        self.assertIn('if [ "$RACE_PART" = other-packages ]; then args+=(--exclude-part rsi); fi', packages)
        self.assertIn('if [ "$RACE_PART" = sqlite-history ]; then args+=(--include-rsi); fi', workflow)
        for part, total in (('sqlite', 8), ('sqlite-history', 3)):
            shards = re.findall(r"\{part: " + part + r", shard: '([1-9][0-9]*/[1-9][0-9]*)'\}", workflow)
            self.assertEqual(shards, [f'{index}/{total}' for index in range(1, total + 1)])
        self.assertIn('if [ "$RACE_PART" = sqlite ]; then args+=(--exclude-part sqlite-history); fi', workflow)

    def test_intelligent_ui_uses_required_go_browser_and_race_checks(self):
        self.assertIn('--suite core --package other --exclude-required-races', ci.command('go'))
        self.assertIn('intelligent-ui', ci.SYSTEM['startup-ui'])
        self.assertIn('--split-product-gates', ci.command('startup-ui'))
        self.assertIn('--gate-jobs 2', ci.command('startup-ui'))
        self.assertEqual(EXTENDED_GATE_ARGS['intelligent-ui'], ('--visual-only',))
        hosted = {lane: browser for lane, browser in self.extended_product_lanes()
                  if lane.startswith('plugin-lifecycle-')}
        self.assertEqual(hosted, {lane: 'true' for lane in ci.PLUGIN_LIFECYCLE_LANES})
        cases = []
        def observe(selected, _drive, jobs):
            cases.extend(name for name, *_ in selected)
            return [(name, {}) for name, *_ in selected]
        with patch.object(verify_intelligent_ui, 'run_cases', side_effect=observe):
            binary, evidence = Path('/unused/steward'), Path('/unused/report.json')
            verify_intelligent_ui.run(binary, evidence)
            all_cases = cases.copy()
            cases.clear()
            verify_intelligent_ui.run(binary, evidence, visual_only=True)
            for lane in hosted:
                args = shlex.split(ci.command(lane))
                index = int(args[args.index('--managed-shard') + 1])
                verify_intelligent_ui.run(binary, evidence, managed_shard=index)
        self.assertCountEqual(cases, all_cases)
        self.assertEqual(len(set(cases)), len(cases))
        ui_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_intelligent_ui.py').read_text()
        self.assertIn('from verify_ui_plan_plugins import run as run_managed_plan', ui_system)
        self.assertIn("('managed_plan', run_managed_plan,", ui_system)
        self.assertIn('from verify_ui_cards_plugins import run as run_managed_cards', ui_system)
        self.assertIn("('managed_cards', run_managed_cards,", ui_system)
        self.assertIn('from verify_ui_table_plugins import run as run_managed_table', ui_system)
        self.assertIn("('managed_table', run_managed_table,", ui_system)
        self.assertIn('from verify_ui_charts_plugins import run as run_managed_charts', ui_system)
        self.assertIn("('managed_charts', run_managed_charts,", ui_system)
        self.assertIn('from verify_ui_forms_plugins import run as run_managed_forms', ui_system)
        self.assertIn("('managed_forms', run_managed_forms,", ui_system)
        self.assertIn('from verify_ui_meetings_plugins import run as run_managed_meetings', ui_system)
        self.assertIn("('managed_meetings', run_managed_meetings,", ui_system)
        self.assertIn('from verify_ui_actions_plugins import run as run_managed_actions', ui_system)
        self.assertIn("('managed_actions', run_managed_actions,", ui_system)
        action_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_actions_plugins.py').read_text()
        self.assertIn('^TestUIActionActualForgetRevokesOriginalFeedbackAndReceipt$', action_system)
        self.assertIn('STEWARD_TEST_ACTION_CONFIG', action_system)
        meeting_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_meetings_plugins.py').read_text()
        self.assertIn('^TestUIMeetingActualForgetRevokesOriginalProjection$', meeting_system)
        self.assertIn('STEWARD_TEST_MEETING_CONFIG=str(h.config)', meeting_system)
        forms_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_forms_plugins.py').read_text()
        self.assertIn('^TestUIFormViewActualForgetRevokesOriginalViewAndDraft$', forms_system)
        self.assertIn('STEWARD_TEST_FORM_CONFIG=str(h.config)', forms_system)
        charts_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_charts_plugins.py').read_text()
        self.assertIn('^TestUIChartActualForgetRevokesOriginalViewAndExport$', charts_system)
        self.assertIn('STEWARD_TEST_CHART_CONFIG=str(h.config)', charts_system)
        table_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_table_plugins.py').read_text()
        self.assertIn('^TestUITableActualForgetRevokesOriginalViewAndExport$', table_system)
        self.assertIn('STEWARD_TEST_TABLE_CONFIG=str(h.config)', table_system)
        cards_system = (Path(__file__).resolve().parents[2] / 'tests/system/verify_ui_cards_plugins.py').read_text()
        self.assertIn('^TestUICardsActualOpenRevocationFence$', cards_system)
        self.assertIn('STEWARD_TEST_CARDS_CONFIG=str(h.config)', cards_system)
        self.assertIn('ui-interactions', ci.SYSTEM['startup-ui'])
        lanes = {row['lane']: row for row in ci.plan('system')['include']}
        self.assertEqual(lanes['startup-ui']['browser'], 'true')
        for lane in hosted:
            self.assertEqual(lanes[lane]['browser'], 'true')
        race = ci.command('capabilities-race')
        for package in ('agent', 'interaction/web', 'llm/bridge'):
            self.assertIn('./internal/' + package + ' ', ci.RACE)
        self.assertIn(ci.RACE, race)
        self.assertNotIn('./internal/agent/sqlite ', ci.RACE)
        self.assertTrue(all('--part capabilities-sqlite' in ci.command(lane) for lane in ci.ARTIFACT_RACE_LANES))
        self.assertIn('.*UI.*', ci.RACE)
        self.assertIn('ReplyStream.*', ci.RACE)
        browser_command = subprocess.check_output(['make', '-n', 'test-browser'],
                                                  cwd=Path(__file__).resolve().parents[2], text=True)
        self.assertIn('UIPlanViewBrowserIsolationAndDetails', browser_command)
        self.assertIn('UICardsViewBrowserIsolationAndOriginalStyles', browser_command)
        self.assertIn('UICardsControllerBrowserProjectionCASGroupAndRecovery', browser_command)
        self.assertIn('UICardsImagesBrowserOriginalBlobAndBoundRequests', browser_command)
        self.assertIn('UICardsPreviewBrowserReadOnlyAndRevision', browser_command)
        self.assertIn('UITableWorkerBrowserIsolationAndBoundedProjection', browser_command)
        self.assertIn('UITableControllerBrowserProjectionCASGroupAndExport', browser_command)
        self.assertIn('UITablePreviewBrowserReadOnlyAndRevision', browser_command)
        self.assertIn('UIChartWorkerBridgeBrowser', browser_command)
        self.assertIn('UIChartControllerBrowserProjectionCASAndRange', browser_command)
        self.assertIn('UIChartPreviewBrowserReadOnlyAndRevision', browser_command)
        self.assertIn('UIFormViewControllerBrowserOriginalControlsDraftAndBoundSubmit', browser_command)
        self.assertIn('UIFormViewPreviewBrowserReadOnlyAndRevision', browser_command)
        self.assertIn('UIMeetingViewBrowserOriginalControlsChoiceAndPreview', browser_command)
        self.assertIn('UIActionViewBrowserFeedbackRecoveryAndOriginalSource', browser_command)

        web = Path(__file__).resolve().parents[2] / 'internal/interaction/web'
        for filename in ('cards_controller_browser_test.go', 'cards_images_browser_test.go', 'cards_preview_browser_test.go'):
            self.assertNotIn('waitForFunction(async', (web / filename).read_text(),
                             'Pinned Playwright must not treat an HTTP Promise as a true predicate')

        tokens = shlex.split(ci.RACE)
        selected = tokens[tokens.index('-run') + 1]
        self.assertEqual(selected, ci.CAPABILITIES_SQLITE_PATTERN)
        folder = Path(__file__).resolve().parents[2] / 'internal/agent/sqlite'
        for filename, names in {
            'plugin_ui_form_test.go': ['TestUIManagedFormAdmissionRollbackRetryAndOfflineRestore',
                                       'TestUIManagedFormRevocationBeforePolicyAndAdmission'],
            'ui_form_binding_test.go': ['TestUIWebFormBindingPreservesDuplicatePositionsAndFrozenRun'],
            'plugin_ui_plan_versions_test.go': ['TestUIPlanViewIndependentVersionsRetainPendingPreviewAndFrozenSnapshots'],
            'plugin_ui_cards_versions_test.go': ['TestUICardsViewIndependentVersionsRetainPendingPreviewAndFrozenSnapshots',
                                                'TestUICardsChildAdmissionAfterUpgradeKeepsParentGraphAndService'],
            'plugin_ui_cards_test.go': ['TestUICardsViewSnapshotSurvivesReceiptFailureWithoutCandidateReplay',
                                       'TestUICardsViewSnapshotRollbackDoesNotReserveEffect',
                                       'TestUICardsViewRefBindingRejectsMissingManagedReceipt',
                                       'TestUICardsViewRejectsMissingDuplicateAndOtherComponentSlots',
                                       'TestUICardsImageGrantUsesPublishedOriginalItemAndPrivacyFence',
                                       'TestUICardsLinkGrantUsesPublishedOriginalItemAndPrivacyFence',
                                       'TestUICardsPreviewUsesOriginalPureServiceWithoutDeliveryGrants'],
            'plugin_ui_plan_test.go': ['TestUIPlanViewSnapshotSurvivesReceiptFailureWithoutCandidateReplay',
                                      'TestUIPlanViewSnapshotRejectsMissingDuplicateAndOtherComponentSlots',
                                      'TestUIPlanViewSnapshotRollbackDoesNotReserveEffect',
                                      'TestUIPlanViewPreviewUsesOriginalPureServiceAndPrivacyFence'],
        }.items():
            source = (folder / filename).read_text()
            for name in names:
                self.assertIn('func ' + name + '(', source)
                self.assertRegex(name, selected, name + ' must remain in required UI race checks')


    def test_memory_privacy_race_and_system_gates_are_required(self):
        lanes = {lane['lane']: lane for lane in ci.plan('system')['include']}
        self.assertIn('memory-context', lanes)
        self.assertIn('memory-race', lanes)
        self.assertEqual(lanes['memory-context']['browser'], 'false')
        self.assertEqual(lanes['memory-race']['browser'], 'false')
        memory_recipe = shlex.split(ci.command('memory-context'))
        self.assertEqual(memory_recipe[:3], ['make', 'test-memory', 'MEMORY_RACE_ARGS=--shard 3/3'])
        self.assertEqual([token.split('=', 1)[0] for token in memory_recipe[3:]],
                         ['MEMORY_TOOL_RACE_SKIP', 'MEMORY_WEB_RACE_SKIP'])
        self.assertEqual(ci.command('memory-race'), 'python3 tests/system/race.py --part memory --shard 2/3')
        self.assertTrue(any(lane['lane'] == 'go-domains-app' and lane['sqlite_race_cache'] == 'true'
                            for lane in ci.plan('software')['include']))
        self.assertEqual(ci.command('go-domains-app').splitlines()[1:],
                         ['exec python3 tests/system/race.py --part memory --shard 1/3'])
        self.assertEqual(ci.MEMORY_GATES, ('memory-maintenance', 'recall'))
        command = ci.command('channels-web-4')
        self.assertEqual(command.count('make build'), 1)
        for gate in ci.MEMORY_GATES:
            flag = '--gate ' + gate
            self.assertIn(flag, command)
            self.assertEqual(sum(ci.command(lane).count(flag) for lane in lanes), 1)
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)

    def test_shared_tool_and_app_style_races_have_one_ci_owner(self):
        root = Path(__file__).resolve().parents[2]

        def selects(lane, package, name):
            make = shlex.split(ci.command(lane))
            output = subprocess.check_output([make[0], '--no-print-directory', '-n', *make[1:]],
                                             cwd=root, text=True)
            for line in output.splitlines():
                args = shlex.split(line)
                if package not in args or '-race' not in args:
                    continue
                if '-run' in args and not re.search(args[args.index('-run') + 1], name):
                    continue
                if '-skip' not in args or not re.search(args[args.index('-skip') + 1], name):
                    return True
            return False

        apps_roots = [
            ('./internal/interaction/web', 'TestAppsStylesOriginalAndIndependentLayout'),
            ('./internal/interaction/web', 'TestAppsStylesRejectForeignAuthorityAndHiddenDisclosures'),
            ('./internal/tool', 'TestRegistryGroupReplacementKeepsSnapshotsAndOtherGroups'),
        ]
        for package, name in apps_roots:
            self.assertTrue(selects('connected-apps', package, name), name)
            self.assertFalse(selects('memory-context', package, name), name)
        for name in ('TestToolSearchFindsSchemaAndNamespaceDescriptions',
                     'TestToolSearchRanksCapabilitiesWithoutExecutingOrGrantingAccess'):
            self.assertRegex(name, race.TOOL_DISCOVERY_PATTERN)
            self.assertIn('internal/tool', race.TOOL_DISCOVERY_PACKAGES)
            self.assertFalse(selects('memory-context', './internal/tool', name), name)
        self.assertTrue(selects('memory-context', './internal/interaction/web', 'TestMemoryStylesOriginalAndIndependentLayout'))

    def test_provider_bridge_checks_reuse_the_tools_provider_build(self):
        root = Path(__file__).resolve().parents[2]
        lanes = [row['lane'] for kind in ('software', 'system') for row in ci.plan(kind)['include']]
        self.assertNotIn('provider', lanes)
        self.assertEqual(ci.command('tools-provider').splitlines()[:2],
                         ['make build', 'npm run test:node --prefix provider-bridge'])
        self.assertEqual([lane for lane in lanes if 'npm run test:node --prefix provider-bridge' in ci.command(lane)],
                         ['tools-provider'])
        scripts = json.loads((root / 'provider-bridge/package.json').read_text())['scripts']
        self.assertEqual(scripts['test:node'], 'node --test test/*.test.mjs')
        self.assertIn('npm run test:node', scripts['test'])
        self.assertIn('TestGenerationDeadlinePhases', scripts['test'])
        action = (root / '.github/actions/ci-inputs/action.yml').read_text()
        self.assertIn("if: inputs.go == 'true'", action)
        self.assertIn("if: inputs.sandbox == 'true'", action)

    def test_ubuntu_browser_dependencies_share_the_package_refresh(self):
        root = Path(__file__).resolve().parents[2]
        action = (root / '.github/actions/ci-inputs/action.yml').read_text()
        mirrors, after = action.split('    - name: Install Chromium system libraries', 1)
        browser_dependencies, after = after.split('    - name: Prepare local execution and OCR dependencies', 1)
        sandbox, browser = after.split('    - name: Install the locked browser', 1)
        self.assertIn('Acquire::Languages "none";', mirrors)
        self.assertIn("priority:0 type:deb", mirrors)
        self.assertIn('playwright-core/cli.js install-deps chromium', browser_dependencies)
        self.assertIn("if [ '${{ inputs.browser }}' != true ]; then", sandbox)
        self.assertEqual(sandbox.count('apt-get update'), 1)
        self.assertIn('packages=(bubblewrap util-linux)', sandbox)
        self.assertIn('CI_INSTALL_OCR: ${{ inputs.ocr }}', sandbox)
        self.assertIn('if [ "$CI_INSTALL_OCR" = true ]; then\n'
                      '          packages+=(tesseract-ocr tesseract-ocr-eng tesseract-ocr-chi-sim)\n'
                      '        fi', sandbox)
        self.assertIn('apt-get install -y "${packages[@]}"', sandbox)
        self.assertRegex(action.split('runs:', 1)[0], r"(?m)^  ocr:\n    description: [^\n]+\n    default: 'true'$")
        ci_workflow = (root / '.github/workflows/ci.yml').read_text()
        self.assertEqual(re.findall(r'(?m)^          ocr: (.+)$', ci_workflow),
                         ['${{ matrix.ocr }}'])
        for kind, exempt in (('software', {f'connected-apps-app-{index}' for index in (1, 2, 3)}),
                             ('system', {'mcp-race', 'web-extract-race'} |
                              {f'artifact-race-{index}' for index in (1, 2, 3)})):
            with self.subTest(kind=kind):
                plan = ci.plan(kind)['include']
                self.assertEqual({row['lane'] for row in plan if row['ocr'] == 'false'}, exempt)
                self.assertTrue(all(row['ocr'] in ('true', 'false') for row in plan))
        regression = (root / '.github/workflows/regression.yml').read_text().split('\n  race-sqlite:', 1)[1]
        self.assertIn("ocr: ${{ matrix.part == 'sqlite-history' && 'true' || 'false' }}", regression)
        self.assertIn('--part browser --timeout 120', browser)
        self.assertNotIn('--with-deps', browser)

    def test_lint_shares_frontend_setup_without_losing_checks(self):
        software = {row['lane']: row for row in ci.plan('software')['include']}
        self.assertEqual(software['lint']['frontend'], 'true')
        browser = ('make:-j2 test-browser-apps-client test-browser-apps-composition '
                   'test-browser-apps-resources test-browser-apps-settings-view test-browser-apps-connect-view')
        with tempfile.TemporaryDirectory() as folder:
            tools = Path(folder)
            for name in ('make', 'npm'):
                stub = tools / name
                stub.write_text("""#!/bin/sh
set -eu
[ "$GOMAXPROCS" = 2 ]
name=${0##*/}
printf '%s:%s\\n' "$name" "$*"
if [ "$name:$1" = "$FAIL_LINT_STEP" ]; then exit 17; fi
""")
                stub.chmod(0o700)
            for failing, expected in (
                ('', (0, 'make:lint', 'npm:run check --prefix web', 'npm:test --prefix web',
                      'npm:test --prefix runtime/javascript', browser)),
                ('make:lint', (17, 'make:lint', browser)),
                ('make:-j2', (17, 'make:lint', 'npm:run check --prefix web', 'npm:test --prefix web',
                              'npm:test --prefix runtime/javascript', browser)),
            ):
                with self.subTest(failing=failing):
                    env = {**os.environ, 'PATH': folder + os.pathsep + os.environ['PATH'], 'FAIL_LINT_STEP': failing}
                    result = subprocess.run(['bash', '-eu', '-c', ci.command('lint')], cwd=folder, env=env,
                                            capture_output=True, text=True)
                    self.assertEqual(result.returncode, expected[0], result.stderr)
                    self.assertCountEqual(result.stdout.splitlines(), expected[1:])

    def test_sqlite_race_builds_have_a_separate_go_cache(self):
        root = Path(__file__).resolve().parents[2]
        lanes = [lane for kind in ('software', 'system') for lane in ci.plan(kind)['include']]
        selected = {lane['lane'] for lane in lanes if lane['sqlite_race_cache'] == 'true'}
        self.assertEqual(selected, ci.SQLITE_RACE_CACHE_LANES)
        self.assertTrue({'mcp-race', 'memory-race', 'connected-apps', 'coding-environment', 'coding-development'} <= selected)
        self.assertFalse({'go', 'lint', 'provider', 'channels-web-1'} & selected)
        action = (root / '.github/actions/ci-inputs/action.yml').read_text()
        cache_paths = action.split('        cache-dependency-path: |\n', 1)[1].split('    - uses:', 1)[0]
        self.assertEqual([line.strip() for line in cache_paths.splitlines()], [
            'go.mod', "${{ inputs.sqlite-race-cache == 'true' && 'go.sum' || '' }}",
        ])
        required = (root / '.github/workflows/ci.yml').read_text()
        self.assertEqual(required.count('sqlite-race-cache: ${{ matrix.sqlite_race_cache }}'), 1)
        extended = (root / '.github/workflows/regression.yml').read_text().split('  race-sqlite:\n', 1)[1]
        self.assertIn("sqlite-race-cache: 'true'", extended)

    def test_managed_memory_inspector_browser_is_required(self):
        root = Path(__file__).resolve().parents[2]
        recipe = subprocess.check_output(['make', '-n', 'test-browser'], cwd=root, text=True)
        expected = "go test ./internal/app -run '^TestMemoryInspectorActualOwnerPageGraphPinDisableAndFirstColdReference$' -count=1"
        self.assertIn(expected, recipe)
        line = next(line for line in recipe.splitlines() if expected in line)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', line)
        self.assertIn('STEWARD_MEMORY_MANAGED_BROWSER_EVIDENCE=', line)

    def test_required_memory_lane_covers_identity_and_candidate_boundaries(self):
        makefile = (Path(__file__).resolve().parents[2] / 'Makefile').read_text()
        commands = makefile.split('\ntest-memory:\n', 1)[1].split('\n\n', 1)[0]
        self.assertIn('memory-context', {lane['lane'] for lane in ci.plan('system')['include']})
        self.assertEqual(commands.count('go test -race '), 3)
        self.assertIn('python3 tests/system/race.py --part memory', commands)
        for package in ('memory/...', 'recall/...', 'conversation/...', 'tool', 'llm/bridge', 'app'):
            self.assertIn('./internal/' + package + ' ', commands)
        self.assertRegex('TestMemoryInspectorActualProcessLateForgetReplacementPrivacyAndGuardian', race.MEMORY_PATTERN)
        for regression in ('Recall', 'Forget', 'Evidence', 'ObjectIDs', 'Layered', 'RootFailureNotice'):
            self.assertIn(regression, race.MEMORY_PATTERN)
        for regression in ('NativeFragmented', 'MemoryExternalSecrets', 'MemoryInspector', 'MemoryView', 'MemoryStyles', 'MemoryLocalization', 'MemoryClientConfiguration', 'MemoryProgram', 'AppsStyles'):
            self.assertIn(regression, commands)
        self.assertIn('./internal/plugin/memoryinspector/... ', commands)
        browser_recipe = subprocess.check_output(['make', '-n', 'test-browser'], cwd=Path(__file__).resolve().parents[2], text=True)
        self.assertIn('MemoryProgramActualOpaqueWorkerDeniesEffectsAndTerminatesFailures', browser_recipe)
        self.assertIn('./internal/app ./internal/rsi ./internal/interaction/web ', commands)
        # Existence in test-go alone must not silently remove race coverage.
        dry_run = subprocess.check_output(['make', '-n', 'test-memory'],
                                          cwd=Path(__file__).resolve().parents[2], text=True)
        self.assertIn('python3 tests/system/race.py --part memory', dry_run)
        for test in ('TestMemoryWorkerEvidencePageBoundaryAndContinuation',
                     'TestMemoryMissingFieldsSurviveNativeAndCodeModeReceipts',
                     'TestMemoryDreamDoesNotBlindlyRecreateOversizedInjectedHead',
                     'TestMemoryDreamFailureDiagnosticsAndSuccessfulRetry',
                     'TestWebPluginSearchLateForgetAndGuardianCannotReleaseSourceBytes',
                     'TestWebPluginReadLateForgetAndGuardianCannotAcceptPrivateResult',
                     'TestWebPluginResearchLateForgetAndGuardianAtPublicationBoundary',
                     'TestWebPluginFetchLateForgetAndGuardianBeforePublication',
                     'TestWebPluginSourceFormattingLateForgetBeforeSourceRelease',
                     'TestWebPluginHTMLLateForgetAndGuardianCannotReleaseDerivedText',
                     'TestWebPluginImageLateForgetAndGuardianCannotPublishAttachment',
                     'TestWebPluginExtractLateForgetAndGuardianBeforePublication',
                     'TestWebPluginRouteLateForgetAndGuardianBeforeDecode'):
            self.assertTrue(re.search(race.MEMORY_PATTERN, test),
                            f'{test} is missing from required memory race checks')

    def test_web_plugin_business_roots_are_in_required_race_recipe(self):
        root = Path(__file__).resolve().parents[2]
        lanes = {lane['lane'] for lane in ci.plan('system')['include']}
        self.assertTrue({'web-access-race', 'web-plugins', 'web-bootstrap-race', 'web-extract-race'} <= lanes)
        core = ci.command('web-access-race').splitlines()
        self.assertEqual(len(core), 2, 'give Web Search and Read a separate full-budget stage')
        search_read, other_web_core = map(shlex.split, core)
        image = shlex.split(ci.command('web-plugins').splitlines()[1])
        bootstrap = shlex.split(ci.command('web-bootstrap-race'))
        self.assertEqual(search_read[:2], ['make', 'test-web-core-search-read'])
        self.assertEqual(other_web_core[:-1], ['GOMAXPROCS=2', 'make', '-j2', 'test-web-core-contracts',
                                             'test-web-core-fetch', 'test-web-core-research', 'test-web-core-html'])
        self.assertEqual(image[:2], ['make', 'test-web-extract-image'])
        self.assertEqual(bootstrap[:2], ['make', 'test-web-extract-bootstrap'])
        self.assertEqual({name for name in lanes if name.startswith('web-extract-race')}, {'web-extract-race'})
        self.assertEqual(shlex.split(ci.command('web-extract-race')), [
            'python3', 'tests/system/race.py', '--part', 'web-extract-sqlite', '--exclude-part', 'memory'])
        self.assertEqual(
            subprocess.check_output(['make', '--no-print-directory', '-n', 'test-web-access-core', 'test-web-access-extract'], cwd=root, text=True),
            subprocess.check_output(['make', '--no-print-directory', '-n', 'test-web-access'], cwd=root, text=True),
        )
        dry_run = subprocess.check_output(['make', '-n', 'test-web-access'],
                                          cwd=root, text=True)
        commands = [shlex.split(line) for line in dry_run.splitlines()]
        ci_commands = [
            shlex.split(line)
            for command in (search_read, other_web_core[1:], image, bootstrap)
            for line in subprocess.check_output(
                ['make', '--no-print-directory', '-n', *command[1:]], cwd=root, text=True).splitlines()
        ]

        def selected(root, recipes=commands):
            return sum(re.search(row[row.index('-run') + 1], root) is not None and
                       ('-skip' not in row or re.search(row[row.index('-skip') + 1], root) is None)
                       for row in recipes if '-run' in row)

        sqlite = root / 'internal/agent/sqlite'
        sqlite_roots = {name for source in sqlite.glob('*_test.go')
                        for name in re.findall(r'^func (Test\w+)\(', source.read_text(), re.MULTILINE)}
        extract_pattern = race.SQLITE_PATTERNS['web-extract-sqlite']
        extract_roots = sorted(name for name in sqlite_roots
                               if re.search(extract_pattern, name) and not re.search(race.MEMORY_PATTERN, name))
        self.assertGreater(len(extract_roots), 2)
        ci_commands.append(['go', 'test', '-race', './internal/agent/sqlite',
                            '-run', '^(' + '|'.join(extract_roots) + ')$'])
        web_races = [command for command in ci_commands if './internal/agent/sqlite' in command]
        self.assertTrue(all('-race' in command for command in web_races))
        other_races = {name for name in sqlite_roots
                       if any(re.search(pattern, name) for pattern in REQUIRED_RACE_PATTERNS['sqlite']
                              if pattern != race.TOOL_DISCOVERY_PATTERN)}
        web_coverage = {name for name in sqlite_roots if selected(name, web_races)}
        discovery_coverage = {name for name in sqlite_roots if re.fullmatch(race.TOOL_DISCOVERY_PATTERN, name)}
        self.assertIn('TestWebPluginExtractActualHTMLPDFUpgradeRetainedResourcesRollbackAndDisable',
                      web_coverage - other_races)
        self.assertIn('TestToolDiscoveryActualChildrenAndGrandchildrenKeepRootVersion',
                      discovery_coverage - other_races)
        self.assertEqual(delegated_roots('sqlite', sqlite_roots), other_races | web_coverage | discovery_coverage)
        for folder in ('cmd', 'internal', 'pkg'):
            for source in (root / folder).rglob('*_test.go'):
                for name in re.findall(r'^func (TestWebPlugin\w+)\(', source.read_text(), re.MULTILINE):
                    local = selected(name)
                    in_memory = source.parent == sqlite and bool(re.search(race.MEMORY_PATTERN, name))
                    self.assertEqual(selected(name, ci_commands), local - bool(local and in_memory), name)
        tokens = shlex.split(dry_run)
        patterns = [tokens[i + 1] for i, token in enumerate(tokens) if token == '-run']
        self.assertEqual(len(patterns), 8)
        self.assertIn('./internal/webcontent/...', tokens)
        self.assertIn('./internal/rsi', tokens)
        self.assertIn('./internal/app', tokens)
        bootstrap_owners = (
            ('./internal/rsi', 'connected-apps', (
                'TestConnectedAppsBootstrapVerifiesOfflineAndPreservesOwnerSelection',
                'TestAppsBootstrapIndependentOwnerResourcesAndColdSelection',
            )),
            ('./internal/app', 'artifact-plugins', ('TestShippedPluginDistributionRejectsPartialNativeFallback',)),
        )
        required_lanes = lanes | {row['lane'] for row in ci.plan('software')['include']}
        for package, lane, roots in bootstrap_owners:
            self.assertIn(lane, required_lanes)
            target = shlex.split(ci.command(lane).splitlines()[0])
            owner_commands = subprocess.check_output(['make', '--no-print-directory', '-n', *target[1:]],
                                                     cwd=root, text=True).splitlines()
            owner_recipes = [shlex.split(line) for line in owner_commands]
            owner_races = [row for row in owner_recipes if package in row and '-race' in row and '-count=1' in row]
            for name in roots:
                self.assertEqual(selected(name, [row for row in commands if package in row]), 1, name)
                self.assertEqual(selected(name, [row for row in ci_commands if package in row]), 0, name)
                self.assertEqual(selected(name, owner_races), 1, name)
        for root in ('TestWebBootstrapActualMethodsUnavailableResourceAndOwnerSelection',
                     'TestWebDefaultCustomSourceColdReopenRetainsOriginalModuleAndInterpreter',
                     'TestWebDefaultInvalidOptionalSourceKeepsOtherManagedMethodsAvailable',
                     'TestToolDiscoveryBootstrapRejectsCorruptPlanAndRetainsOwnerDisable',
                     'TestVerificationBoundedFreshProcessesAndLateFailure',
                     'TestVerificationBeyondFormerCaseLimitIncludesLateFailure',
                     'TestVerificationPolicyCaseBound'):
            self.assertEqual(selected(root, ci_commands), 1,
                            f'{root} is missing from required Web race')
        for root in ('TestWebPluginSearchActualTaskUpgradeRetainedRollbackAndDisable',
                     'TestWebPluginReadPublishedInterpreterSurvivesUpgradeRetirementAndDisable',
                     'TestWebPluginReadComplete24MiBDocumentAndExactUnicodeFind',
                     'TestWebPluginReadRejectsAcceptedForgedMatchWithoutNativeFallback',
                     'TestWebPluginReadLateForgetAndGuardianCannotAcceptPrivateResult',
                     'TestWebPluginReadOriginalVersionAfterRealReleaseRecoveryAndClaim',
                     'TestWebPluginReadMainCodeModeUsesScopedPersistedDocument',
                     'TestWebPluginResearchActualBatchSummaryAndCompleteEvidence',
                     'TestWebPluginResearchPageAnswersUseOriginalFrozenModelAndReceipt',
                     'TestWebPluginResearchRealPreServiceRunUpgradePreviewRollbackAndDisable',
                     'TestWebPluginResearchAcceptedBadPackagesCannotFetchForgeOrSpend',
                     'TestWebPluginResearchLateForgetAndGuardianAtPublicationBoundary',
                     'TestWebPluginResearchBudgetApprovalBeforeAuxiliaryModel',
                     'TestWebPluginResearchPendingModelCannotPublishOrRepeat',
                     'TestWebPluginResearchLargeCompleteEvidenceDoesNotUsePureResultLimit',
                     'TestWebPluginFetchActualUpgradeOriginalRunRollbackAndSafeReplay',
                     'TestWebPluginFetchAcceptedForgedRangeCannotInventPreview',
                     'TestWebPluginFetchLateForgetAndGuardianBeforePublication',
                     'TestWebPluginSourceFormattingActualHTTPUpgradeRawRowsAndRetainedRun',
                     'TestWebPluginRawSourceFactsKeepFullSanitizedRows',
                     'TestWebPluginSourceFormattingAcceptedBadPlanCannotReleaseOrReplay',
                     'TestWebPluginSourceFormattingLargeSanitizedInputUsesOriginalDescriptor',
                     'TestWebPluginSourceFormattingExaOriginalLimitAndIndependentUpgrade',
                     'TestWebPluginSourceFormattingLateForgetBeforeSourceRelease',
                     'TestWebPluginFetchRealReleaseRecoveryKeepsOriginalPreviewAndReceipt',
                     'TestWebPluginHTMLActualUpgradeRetainedRunRollbackAndDisable',
                     'TestWebPluginHTMLCompleteEightMiBSourceAndDerivedText',
                     'TestWebPluginHTMLLateForgetAndGuardianCannotReleaseDerivedText',
                     'TestWebPluginImageActualUpgradeRetainedRunRollbackAndDisable',
                     'TestWebPluginImageCompleteEightMiBSourceAndLargeDerivedOutput',
                     'TestWebPluginImageAcceptedForgedMetadataCannotPublishOrFallback',
                     'TestWebPluginImageLateForgetAndGuardianCannotPublishAttachment',
                     'TestWebPluginImageChildUsesRetainedOriginalParserAndPrivateScope',
                     'TestWebPluginImageRealReleaseRecoveryDoesNotReplayUnknownSource',
                     'TestWebAccessParserBundleDoesNotExecuteSourceAndRetainsCompleteNotices',
                     'TestWebAccessParserBundleRetainsActualOwnerImportsAfterSourceReplacement',
                     'TestWebAccessParserBundleRejectsEscapesUnboundedInputAndNetworkResolution',
                     'TestWebAccessParserBundleRejectsSpecialFilesWithoutBlocking',
                     'TestWebAccessParserBundleKeepsCanvasAbsentAndRejectsEscapingNotice',
                     'TestWebAccessParserResourceActualHTMLPDFMatchOriginalDependencyBytes',
                     'TestWebAccessParserResourceRetainsActualCommandAndModuleAcrossReplacement',
                     'TestWebAccessParserResourceRejectsCorruptionPathsAndUnboundedCapture',
                     'TestWebAccessParserResourceOSBoundaryDeniesAmbientFSNetworkForkAndEnvironment',
                     'TestWebAccessParserResourceOriginalEightMiBInputLargeOutputAndCancellation',
                     'TestWebPluginExtractActualHTMLPDFUpgradeRetainedResourcesRollbackAndDisable',
                     'TestWebPluginExtractGuardianRejectsActualModuleAndForgedScopeOrProof',
                     'TestWebPluginExtractLateForgetAndGuardianBeforePublication',
                     'TestWebPluginExtractChildRetainsOriginalGraphAfterInstallationReplacement',
                     'TestWebPluginExtractRealReleaseRecoveryDoesNotReplayOriginalNeverTool',
                     'TestWebPluginExtractCustomAbsoluteCommandAndScriptKeepFullInputAndLargeResult',
                     'TestWebPluginExtractMissingCatalogAndChangedConfigCannotUseRetainedAuthority'):
            self.assertEqual(selected(root), 1, f'{root} is missing from Web race')
        for source in sqlite.glob('plugin_web*_test.go'):
            for root in re.findall(r'^func (TestWebPlugin\w+)\(', source.read_text(), re.MULTILINE):
                self.assertEqual(selected(root), 1,
                                f'{source.name}: {root} is missing from partitioned Web race')

    def test_default_computer_business_gate_is_a_required_system_lane(self):
        lanes = {lane['lane']: lane for lane in ci.plan('system')['include']}
        self.assertIn('plugin-contracts', lanes)
        command = ci.command('plugin-contracts')
        self.assertIn('make build', command)
        self.assertEqual(command.count('--gate computer-plugins'), 1)
        from runner import REGISTRY
        self.assertEqual(REGISTRY['computer-plugins'], 'verify_computer_plugins.py')
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)

    def test_artifact_round_trips_run_in_required_tools_lane(self):
        self.assertIn('artifacts', CORE)
        self.assertEqual(ci.command('tools-provider').count('--gate artifacts'), 1)

    def test_default_web_business_gate_is_a_required_system_lane(self):
        lanes = {lane['lane']: lane for lane in ci.plan('system')['include']}
        self.assertIn('web-plugins', lanes)
        command = ci.command('web-plugins')
        self.assertIn('make build', command)
        self.assertEqual(command.count('--gate web-plugins'), 1)
        from runner import REGISTRY
        self.assertEqual(REGISTRY['web-plugins'], 'verify_web_plugins.py')
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)

    def test_default_mcp_business_gate_is_a_required_system_lane(self):
        lanes = {lane['lane']: lane for lane in ci.plan('system')['include']}
        self.assertIn('plugin-contracts', lanes)
        self.assertIn('mcp-race', lanes)
        command = ci.command('plugin-contracts')
        build, system = command.splitlines()
        race_command = ci.command('mcp-race')
        packages, batches = race_command.splitlines()
        pattern = '^Test(MCP|ToolUnknown|ArtifactQueryRecovery|TaskControlCancelTreeAndInvocationOutcomes)'
        self.assertEqual(shlex.split(packages), ['go', 'test', '-race', '-p', '1', '-timeout=15m',
            './internal/tool/mcp/...', './internal/plugin/mcpbridge/...', '-run', pattern, '-count=1'])
        sqlite_pattern = race.SQLITE_PATTERNS['mcp-sqlite']
        self.assertEqual(sqlite_pattern, '^Test(MCP|ToolUnknown|TaskControlCancelTreeAndInvocationOutcomes)')
        self.assertIn('artifact-plugins', lanes)
        for name in ('TestArtifactQueryRecoveryCommitsExactReceipt',
                     'TestArtifactQueryRecoveryFrozenDeadline',
                     'TestArtifactQueryRecoveryUnsafeReceiptStaysUnknown'):
            self.assertIsNone(re.search(sqlite_pattern, name))
            self.assertIsNotNone(re.search(race.SQLITE_PATTERNS['artifact-sqlite'], name))
        self.assertEqual(batches, 'python3 tests/system/race.py --part mcp-sqlite --exclude-part memory')
        self.assertEqual(build, 'make build')
        args = shlex.split(system)
        self.assertCountEqual((args[i + 1] for i, arg in enumerate(args) if arg == '--gate'),
                              ('mcp-plugins', 'computer-plugins', 'tool-discovery-plugins'))
        self.assertEqual(args[args.index('--binary') + 1], 'bin/steward')
        self.assertEqual(command.count('--gate mcp-plugins'), 1)
        from runner import REGISTRY
        self.assertEqual(REGISTRY['mcp-plugins'], 'verify_mcp_plugins.py')
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)
        self.assertNotIn('|| true', race_command)
        self.assertNotIn('continue-on-error', race_command)

    def test_default_connected_apps_business_and_namespaces_are_required(self):
        from runner import REGISTRY
        lanes = {lane['lane']: lane for lane in ci.plan('system')['include']}
        self.assertIn('connected-apps-plugins', lanes)
        self.assertEqual(lanes['connected-apps-plugins']['browser'], 'true',
                         'the meeting-preparation gate requires guest-browser and Chromium')
        command = ci.command('connected-apps-plugins')
        self.assertIn('make build', command)
        self.assertIn('entrypoint.py tests/system/verify_connected_apps_plugins.py --bootstrap-only', command)
        self.assertEqual(REGISTRY['connected-apps-plugins'], 'verify_connected_apps_plugins.py')
        self.assertEqual(EXTENDED_GATE_ARGS['connected-apps-plugins'], ('--bootstrap-only',))
        self.assertNotIn('|| true', command)
        self.assertNotIn('continue-on-error', command)
        modes = []
        hosted = {lane: browser for lane, browser in self.extended_product_lanes()
                  if lane.startswith('plugin-lifecycle-')}
        self.assertEqual(hosted, {lane: 'true' for lane in ci.PLUGIN_LIFECYCLE_LANES})
        for lane in hosted:
            self.assertEqual(lanes[lane]['browser'], 'true', lane)
            build, app, ui = ci.command(lane).splitlines()
            self.assertEqual(build, 'make build')
            self.assertTrue(app.startswith('python3 '))
            self.assertTrue(ui.startswith('exec python3 '))
            action = shlex.split(app)
            index = int(action[action.index('--mode-pair') + 1])
            modes.extend(verify_connected_apps_plugins.MODE_PAIRS[index - 1])
        root = Path(__file__).resolve().parents[2]
        go_mode_source = (root / 'internal/app/plugin_apps_default_test.go').read_text()
        go_modes = re.search(r'for _, mode := range \[\]string\{([^}]+)\}', go_mode_source)[1]
        self.assertCountEqual(modes, re.findall(r'"([^"]+)"', go_modes))
        recipe = subprocess.check_output(['make', '-n', 'test-connected-apps'],
            cwd=Path(__file__).resolve().parents[2], text=True)
        import race
        self.assertIn('python3 tests/system/race.py --part apps', recipe)
        self.assertIn('python3 tests/system/race.py --part apps-sqlite', recipe)
        self.assertEqual(race.groups([race.SQLITE, race.BRIDGE, race.RECORDER, race.APP], 'apps-sqlite'), [('remainder', [race.SQLITE])])
        self.assertEqual(race.groups([race.SQLITE, race.BRIDGE, race.RECORDER, race.APP], 'apps'), [('app', [race.APP])])
        self.assertRegex('TestConnectedAppsDefaultProductionCompositionAndColdLifecycle', race.APP_PATTERN)
        self.assertRegex('TestAppsGraphicsActualVersionsRefsColdFrozenEffectsAndReceipts', race.APP_PATTERN)
        self.assertRegex('TestAppsBrowserActualSealedProducerRouteRollbackAndColdReference', race.APP_PATTERN)
        for name in ('TestAppsAccountInventoryActualDefaultPrivateStateAndCold',
                     'TestAppsAccountInventoryActualIndependentVersionsFrozenAndDisable',
                     'TestAppsAccountInventoryActualLargeWindowsAndInterWindowFence',
                     'TestAppsAccountInventoryAcceptedEffectKeepsOriginalLinkWithoutReplay',
                     'TestAppsAccountInventoryOriginalProfileRollbackAndFirstInstall',
                     'TestAppsAccountInventoryOriginalVersionLabelCannotForgeProtocolProfile',
                     'TestAppsAccountInventoryAllRetainedPreServiceProfilesKeepOriginalColdRead'):
            self.assertRegex(name, race.APP_PATTERN)
        tokens = shlex.split(recipe)
        self.assertNotIn('./internal/app', tokens)  # App runs once through the audited batch inventory.
        self.assertNotIn('./internal/agent/sqlite', tokens)
        self.assertEqual(tokens[tokens.index('-run') + 1], race.APPS_SQLITE_PATTERN)
        for package in ('./internal/plugin/appsmethods/...', './internal/plugin/appsdirectory/...', './internal/plugin/appsaccounts/contract', './pkg/rsiplugin', './internal/rsi', './internal/tool/codemode'):
            self.assertIn(package, tokens)
        pattern = tokens[tokens.index('-run') + 1]
        for name in ('TestConnectedAppNamespacesKeepExactAccountBoundary',
                     'TestAppsEditorialActualOwnerHTTPVersionsSnapshotRollbackAndDisable',
                     'TestAppsDirectoryActualSourcePolicyPagesVersionAndColdLifecycle',
                     'TestAppsDirectoryActualDetailMatchesOriginalNativeFixtures',
                     'TestAppsDirectoryActualOrderCompleteSourceVersionColdAndInvalidWindows',
                     'TestAppsDirectoryActualCardStatesOriginalRowsVersionAndRevisionFence',
                     'TestAppsDirectoryActualInventoryOriginalReferencesVersionAndCold',
                     'TestAppsDirectoryActualPrivateOrderLargeOriginalColdAndFences',
                     'TestAppsAccountIntentActualNativeEffectsVersionColdAndPrivateFences',
                     'TestAppsAuthConfigActualOriginalSourceChoiceVersionAndFences',
                     'TestAppsAuthConfigExactPreServiceColdInflightAndOptInBoundary',
                     'TestAppsSessionFlowActualOriginalEffectsVersionColdAndFences',
                     'TestAppsSessionFlowExactPreServiceColdInflightAndOptInBoundary',
                     'TestAppsSessionFlowHostRejectsForgedEffectsAndPreservesAcceptedLease',
                     'TestAppsAccountCheckActualOriginalSourceVersionColdAndFences',
                     'TestAppsAccountCheckExactPreServiceColdInflightAndOptInBoundary',
                     'TestAppsAccountCheckManagedMatchesOriginalCacheAndReceipts',
                     'TestAppsAccountCheckHostRejectsInventedStatusAuthority',
                     'TestAppsAccountCloseActualOriginalEffectsVersionColdAndFences',
                     'TestAppsAccountCloseExactPreServiceColdInflightAndIndependentOwnerBoundary',
                     'TestAppsAccountCloseManagedMatchesOriginalCacheAndReceipts',
                     'TestAppsAccountCloseHostRejectsForgedOrderAndKeepsSourceProof',
                     'TestAppsReconnectActualOriginalEffectsVersionColdAndFences',
                     'TestAppsReconnectExactPreServiceColdInflightAndOptInBoundary',
                     'TestAppsCompositionManagedOriginal224PagesAndSidebar',
                     'TestAppsCompositionRejectsMissingDuplicateAndUnknownSections',
                     'TestAppsCompositionPreservesCopyEscapingAndOriginalFields',
                     'TestAppsGraphicsOriginal28BodiesAndActualOwningResource',
                     'TestAppsGraphicsPassiveVariantAndSharedModelsIndependence',
                     'TestAppsGraphicsRejectsActiveSourcesReflectionAndChangedBindings',
                     'TestAppsGraphicsActualVersionsRefsColdFrozenEffectsAndReceipts',
                     'TestAppsMarkupPassiveSourceAndMeaningfulVariant',
                     'TestAppsMarkupRejectsReflectionExecutionAndChangedBindings',
                     'TestAppsMarkupActualResourceVersionsRefsColdFrozenEffectsAndReceipts',
                     'TestAppsMarkupOnlyNeverRestoresWholeNative',
                     'TestAppsSidebarViewOriginal34BodiesAndActualResource',
                     'TestAppsSidebarViewRejectsMissingOrDuplicateAtoms',
                     'TestAppsSidebarViewActualVersionsRefsColdFrozenEffectsAndReceipts',
                     'TestAppsSidebarViewOnlyNeverRestoresWholeNative',
                     'TestAppsCardViewOriginal512BodiesAndActualSealedResource',
                     'TestAppsCardViewRejectsInvalidScopesAndMissingControls',
                     'TestAppsCardViewActualResourceVersionsRefsColdAndUnavailable',
                     'TestAppsCardViewOnlyNeverRestoresWholeNative',
                     'TestAppsLocalizationActualV2MatchesOriginalHostDisplayText',
                     'TestAppsLocalizationActualOwnedTextV1RefsColdFrozenEffectsAndNoFallback',
                     'TestAppsLocalizationCompositionOnlyNeverRestoresNative',
                     'TestAppsCompositionActualVersionsColdOriginalProfileOnlyAndUnavailable',
                     'TestAppsInterfaceRejectsUnsafePlanWithoutNativeFallback',
                     'TestAppsInterfaceManagedOriginal512TemplatesAnd32Errors',
                     'TestAppsInterfaceActualProfileFrozenEffectsColdAndUnavailable',
                     'TestAppsLogoActualAccountFragmentsKeepOriginalVersionAndAcceptedAction',
                     'TestAppsLogoActualOwnerHTTPOriginal65FrozenReferencesColdAndDisable',
                     'TestAppsLogoManagedOriginalHTTPBytesSourcesAndCache',
                     'TestAppsLogoHostRejectsInventedCacheSourceBytesAndRevocation',
                     'TestAppsSettingsActualOriginalHTTPRowsDraftAndSave',
                     'TestAppsSettingsExactPreServiceColdInflightAndIndependentBoundary',
                     'TestAppsSettingsHostPreservesOriginalRowsAndExplicitDraftAuthority',
                     'TestAppsSettingsFactsExactBytesAndRejectMalformedInput',
                     'TestAppsAuthConfigHostRejectsChangedIntentAndForgedCommands',
                     'TestAppsAuthConfigHostPinsSourceCursorAndOriginalPrior',
                     'TestAppsAuthConfigFactsExactBytesAndRejectInvalidMetadata',
                     'TestAppsConnectIntentScopedFactsAndOriginalPendingIdentity',
                     'TestAppsConnectIntentRejectsForgedAliasReferenceAndManagedFallback',
                     'TestAppsReconnectUnavailableIntentDoesNotCloseOriginalConnection',
                     'TestAppsAccountIntentFactsPreserveExactPrivateAliasBytes',
                     'TestEditorialInventoryOrderCompletePrivateWindowsAndOriginalRevision',
                     'TestEditorialInventoryOrderInvalidPermutationNeverReleasesPartialOrNative',
                     'TestInventoryOrderFactsExactOriginalBytesAndRejectMalformedInput',
                     'TestInputStreamPreservesLargeIdentityAndDoesNotWidenOrdinaryRead',
                     'TestEditorialCardStatesUseOnlyScopedFactsAndOriginalPublicValue',
                     'TestEditorialCardStatesRejectForgedReferencesAndPartialGroups',
                     'TestAppsOriginalInventoryAndStateProjectionRemainExact',
                     'TestAppsBrowserActualSealedProducerRouteRollbackAndColdReference',
                     'TestAppsBrowserSourceHasOpaqueCSPAndEscapesProgram',
                     'TestAppsStylesOriginalAndIndependentLayout',
                     'TestAppsStylesRejectForeignAuthorityAndHiddenDisclosures',
                     'TestAppsBrowserRequiresExactSelectedReferenceAndCannotUseNative',
                     'TestCatalogueOrderFactsUseExactPrivateWireAndRejectCorruption',
                     'TestCatalogueOrderFactsPreserveCapturedNativeNormalizationBeyondInputSize',
                     'TestEditorialOrderCompleteWindowsFreezeOriginalFactsAndLabels',
                     'TestEditorialOrderInvalidOrPartialPermutationNeverFallsBack',
                     'TestEditorialDetailSnapshotCannotChangeSourceAuthority',
                     'TestEditorialLabelsProjectOriginalFieldsWithPresencePlans',
                     'TestEditorialLabelsNeverInferNativeFromInvalidSelection',
                     'TestAppsLabelsProjectBeforeCatalogueOrder',
                     'TestEditorialCaptionsProjectPrivateOriginalSourcesAcrossBatches',
                     'TestEditorialCaptionsRejectInvalidReferencesWithoutPartialOrFallback',
                     'TestEditorialCategoryPlanUsesOnlyOriginalReferences',
                     'TestEditorialCategoryPlanRejectsInvalidMasksAndDuplicateReferences',
                     'TestEditorialLookupCannotInventAuthorityOrAnInterpreter',
                     'TestEditorialRouteCannotInventLiveAuthorityOrRewriteCursorSize',
                     'TestClientCatalogPageKeepsOriginalQueryAndOpaqueContinuation',
                     'TestEditorialManagedFailureNeverRestoresLegacyData',
                     'TestEditorialQuerySnapshotCannotBeReusedForAnotherSearch',
                     'TestConnectedAppsBootstrapVerifiesOfflineAndPreservesOwnerSelection',
                     'TestConnectedAppsGuidanceAndMCPColdProjectionShareOriginalAdmission'):
            self.assertIsNotNone(re.match(pattern, name), name + ' is missing from required race recipe')

    def test_editorial_browser_branch_remains_in_required_software_gate(self):
        root = Path(__file__).resolve().parents[2]
        recipe = subprocess.check_output(['make', '-n', 'test-browser'], cwd=root, text=True)
        commands = [shlex.split(line) for line in recipe.splitlines()]
        app_commands = [tokens for tokens in commands if './internal/app' in tokens]
        owning = [tokens for tokens in app_commands if '-run' in tokens and re.match(
            tokens[tokens.index('-run') + 1], 'TestAppsEditorialActualOwnerHTTPVersionsSnapshotRollbackAndDisable')]
        connect = [tokens for tokens in app_commands if '-run' in tokens and re.match(
            tokens[tokens.index('-run') + 1], 'TestAppsConnectViewActualBrowserAndRecoveryLink')]
        settings_view = [tokens for tokens in app_commands if '-run' in tokens and re.match(
            tokens[tokens.index('-run') + 1], 'TestAppsSettingsViewActualBrowserDraftSave')]
        directory_controls = [tokens for tokens in app_commands if '-run' in tokens and re.match(
            tokens[tokens.index('-run') + 1], 'TestAppsDirectoryControlsActualBrowserNavigationFilterAndPagination')]
        pages = [tokens for tokens in app_commands if '-run' in tokens and re.match(
            tokens[tokens.index('-run') + 1], 'TestAppsPagesActualBrowserOriginalControlsAndViews')]
        self.assertEqual(len(pages), 1)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', pages[0])
        self.assertIn('STEWARD_APP_PAGES_BROWSER_EVIDENCE=', ' '.join(pages[0]))
        self.assertEqual(len(directory_controls), 1)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', directory_controls[0])
        self.assertIn('STEWARD_APP_DIRECTORY_CONTROLS_BROWSER_EVIDENCE=', ' '.join(directory_controls[0]))
        self.assertEqual(len(settings_view), 1)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', settings_view[0])
        self.assertIn('STEWARD_APP_SETTINGS_VIEW_BROWSER_EVIDENCE=', ' '.join(settings_view[0]))
        self.assertEqual(len(connect), 1)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', connect[0])
        self.assertIn('STEWARD_APP_CONNECT_VIEW_BROWSER_EVIDENCE=', ' '.join(connect[0]))
        self.assertEqual(len(owning), 1)
        self.assertIn('STEWARD_TEST_APP_BROWSER=1', owning[0])
        batches = [row for row in commands if any('STEWARD_APP_COMPOSITION_BROWSER_EVIDENCE=' in token for token in row)]
        self.assertEqual(len(batches), 4)
        patterns = [row[row.index('-run') + 1] for row in batches]
        interface = batches[patterns.index('^TestAppsInterfaceActualManagedBrowserLifecycle$')]
        for row in (owning[0], interface):
            self.assertIn('-count=1', row)
            self.assertIn('-timeout=5m', row)
        self.assertEqual(sum(re.match(pattern, 'TestAppsEditorialActualOwnerHTTPVersionsSnapshotRollbackAndDisable') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsSettingsActualOriginalHTTPRowsDraftAndSave') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsLogoActualOwnerHTTPOriginal65FrozenReferencesColdAndDisable') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsInterfaceActualManagedBrowserLifecycle') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsCompositionActualVersionsColdOriginalProfileOnlyAndUnavailable') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsLocalizationActualBrowserOwnedFeedbackAndNative') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsCardViewActualManagedResourceBrowser') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsSidebarViewActualBrowserAndAcceptedLink') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsMarkupActualBrowserAndRecoveryLink') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsGraphicsActualBrowserAndRecoveryLink') is not None for pattern in patterns), 1)
        self.assertEqual(sum(re.match(pattern, 'TestAppsAccountMarkupActualBrowserAndRecoveryLink') is not None for pattern in patterns), 1)
        self.assertIn('STEWARD_APP_SETTINGS_BROWSER_EVIDENCE=', ' '.join(owning[0]))

    def test_partition_step_propagates_each_planner_failure(self):
        workflow = (Path(__file__).resolve().parents[2] / '.github/workflows/ci.yml').read_text()
        partitions = workflow.split('      - name: Check partitions\n', 1)[1]
        partitions = partitions.split('      - name: Documentation links\n', 1)[0]
        self.assertIn('shell: bash', partitions)
        recipe = dedent(partitions.split('        run: |\n', 1)[1])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            plan = root / 'tests/system/ci.py'
            plan.parent.mkdir(parents=True)
            plan.write_text("import os, sys\n"
                            "if sys.argv[-1] == os.environ['BAD_PLAN']:\n"
                            "    raise SystemExit(2)\n"
                            "print(sys.argv[-1])\n")
            receipt = root / 'github-output'
            for invalid in ('', 'priority', 'standard'):
                with self.subTest(invalid=invalid):
                    env = {**os.environ, 'BAD_PLAN': invalid, 'GITHUB_OUTPUT': str(receipt)}
                    result = subprocess.run(['bash', '-eu', '-c', recipe], cwd=root, env=env,
                                            capture_output=True, text=True)
                    if invalid:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertFalse(receipt.exists())
                    else:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertEqual(receipt.read_text(), 'priority=priority\nstandard=standard\n')
                        receipt.unlink()

    def test_scheduled_lanes_keep_original_scope_and_setup(self):
        workflow = (Path(__file__).resolve().parents[2] / '.github/workflows/ci.yml').read_text()
        priority, rest = workflow.split('  release:\n', 1)
        release, standard = rest.split('  standard:\n', 1)
        self.assertIn('steps: &lane_steps', priority)
        self.assertIn('steps: *lane_steps', standard)
        self.assertIn('needs: scope', release)
        self.assertIn('needs: [scope, release]', standard)
        for phase in ('priority', 'standard'):
            self.assertIn(f'fromJSON(needs.scope.outputs.{phase})', workflow)
        self.assertIn('if: matrix.app_race', priority)
        self.assertIn('path: ${{ matrix.evidence }}', priority)
        expected = {row['lane']: (kind, row) for kind in ('software', 'system') for row in ci.plan(kind)['include']}
        schedule = ci.schedule()
        priority_names = {row['lane'] for row in schedule['priority']['include']}
        self.assertEqual(priority_names, ci.PRIORITY_LANES)
        all_rows = schedule['priority']['include'] + schedule['standard']['include']
        self.assertCountEqual([row['lane'] for row in all_rows], expected.keys())
        for row in all_rows:
            kind, original = expected[row['lane']]
            self.assertEqual({key: row[key] for key in original}, original)
            self.assertEqual(row['kind'], kind)
            self.assertEqual(row['name'], f"{kind.title()} / {row['lane']}")
            app_race = row['lane'].startswith('connected-apps-app-') if kind == 'software' else (
                row['lane'].startswith('plugin-lifecycle-') or row['lane'] == 'connected-apps-plugins')
            self.assertEqual(row['app_race'], app_race)
            evidence = 'evidence/\n!evidence/coding-image-inputs/**\n' if kind == 'system' else 'evidence/'
            self.assertEqual(row['evidence'], evidence)
        with patch.object(ci, 'PRIORITY_LANES', {'unknown-lane'}), self.assertRaises(ValueError):
            ci.schedule()

    def test_required_check_rejects_missing_failed_and_cancelled_work(self):
        workflow = (Path(__file__).resolve().parents[2] / '.github/workflows/ci.yml').read_text()
        scope, aggregate = workflow.split('  checks:\n', 1)
        self.assertIn('name: Ubuntu checks', aggregate)
        self.assertIn('needs: [scope, priority, release, standard]', aggregate)
        self.assertIn('if: always()', aggregate)
        self.assertIn('CI_NEEDS: ${{ toJSON(needs) }}', aggregate)
        self.assertNotIn('actions/checkout', aggregate)
        self.assertIn('python3 tests/system/ci.py --plan priority', scope)
        self.assertIn('python3 tests/system/ci.py --plan standard', scope)
        recipe = dedent(aggregate.split('        run: |\n', 1)[1])

        def passes(needs):
            # The hosted job has no checkout in its working directory.
            with tempfile.TemporaryDirectory() as directory:
                result = subprocess.run(['bash', '-eu', '-c', recipe], cwd=directory,
                                        env={**os.environ, 'CI_NEEDS': json.dumps(needs)},
                                        capture_output=True, text=True)
            return result.returncode == 0

        for docs in ('true', 'false'):
            selected = 'skipped' if docs == 'true' else 'success'
            valid = dict(scope=dict(result='success', outputs=dict(docs_only=docs)),
                         priority=dict(result=selected), release=dict(result=selected), standard=dict(result=selected))
            self.assertTrue(passes(valid))
            for name in valid:
                with self.subTest(docs=docs, job=name):
                    self.assertFalse(passes({key: value for key, value in valid.items() if key != name}))
                    for status in ('failure', 'cancelled', 'skipped' if selected == 'success' else 'success'):
                        self.assertFalse(passes({**valid, name: dict(result=status)}))
        self.assertFalse(passes(dict(scope=dict(result='success', outputs={}),
                                       priority=dict(result='success'), release=dict(result='success'),
                                       standard=dict(result='success'))))

    def test_model_menu_actual_lifecycle_is_required(self):
        from runner import REGISTRY
        self.assertEqual(REGISTRY['model-menu-plugins'], 'verify_model_menu_plugins.py')
        self.assertIn('model-menu-plugins', ci.SYSTEM['tools-provider'])
        self.assertIn('model-menu-plugins', CORE)
        self.assertIn('.*ModelMenu.*', ci.RACE)
        self.assertIn('ModelConnection.*', ci.RACE)
        self.assertIn('ModelPicker.*', ci.RACE)
        self.assertIn('TerminalInterface.*', ci.RACE)
        self.assertIn('./internal/tui', ci.RACE)
        self.assertIn('FeishuStatus.*', ci.RACE)
        self.assertIn('--gate feishu-plugins', ci.command('channels-web-1'))
        self.assertNotIn('feishu-plugins', EXTENDED_GATE_ARGS)
        self.assertIn('feishu-plugins', CORE)
        self.assertEqual(REGISTRY['feishu-plugins'], 'verify_feishu_plugins.py')
        gate=(Path(__file__).resolve().parents[2]/'tests/system/verify_feishu_plugins.py').read_text()
        self.assertIn('seed.enable_default_plugins()', gate)
        self.assertIn("scenario(binary, business, selected_data=seed_root / 'data')", gate)
        for scenario in ('feishu_topic_delivery','feishu_task_questions','feishu_artifact_reviews'):
            self.assertIn(scenario,gate)
        self.assertIn('ModelSettings.*', ci.RACE)
        self.assertIn('SettingsDraft.*', ci.RACE)

    def test_managed_capability_forms_remain_required(self):
        from runner import REGISTRY
        self.assertIn('capability-form-plugins',CORE)
        self.assertIn('capability-form-plugins',ci.SYSTEM['startup-ui'])
        self.assertEqual(REGISTRY['capability-form-plugins'],'verify_capability_form_plugins.py')
        self.assertIn('Capability.*',ci.RACE)
        self.assertIn('./internal/config/setup',ci.RACE)

    def test_trace_missing_catalog_recovery_remains_required(self):
        command=ci.command('capabilities-race')
        self.assertIn('./internal/observability/sqlite ./internal/rsi',command)
        for scenario in ('ManagedHistoryWithoutCatalog','ColdMissingCatalog','PartialActivationSchema'):
            self.assertIn(scenario,command)
