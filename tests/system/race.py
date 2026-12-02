#!/usr/bin/env python3
"""Run every race package; isolate tight deadlines and audit SQLite partitions.

SQLite tests own separate stores/temp roots. Separate processes also isolate
test globals and environment. Every discovered root runs exactly once, with
unchanged race/count/deadline flags and bounded CPU admission.
"""
from collections import Counter
from functools import partial
from concurrent.futures import ThreadPoolExecutor
import argparse
import json
import math
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import threading
import time

from runner import parse_shard, run_command, source_state

BRIDGE = 'github.com/z-chenhao/assistant/internal/llm/bridge'
RECORDER = 'github.com/z-chenhao/assistant/internal/observability/sqlite'
SQLITE = 'github.com/z-chenhao/assistant/internal/agent/sqlite'
APP = 'github.com/z-chenhao/assistant/internal/app'
RSI = 'github.com/z-chenhao/assistant/internal/rsi'
TOOL_DISCOVERY_PATTERN = (
    r'^Test(ToolDiscovery.*|ChildStorage.*|ToolSearch.*|LegacyMainLoadsOneOf500.*|'
    r'LoadedToolSurvivesApproval.*|MigrationCatalogContainsEveryForwardSource|Skill.*)$'
)
TOOL_DISCOVERY_PACKAGE_TREES = ('internal/plugin/tooldiscovery',)
TOOL_DISCOVERY_PACKAGES = ('internal/skill', 'internal/tool')
APP_PATTERN = '^Test(ConnectedApps|Apps)'
APPS_SQLITE_PATTERN = r'^Test(ConnectedApps|ConnectedAppNamespaces|Apps|Editorial|CatalogueOrder|InventoryOrder|Input(Stream|Chunks|Rejects)|AppLogo|ToolDescriptor|RegistryGroup|Client)'
GITHUB_SQLITE_PATTERN = r'^Test(GitHub.*|StartupReconcilesRemovedOrChangedGitHubScopeBeforeActor|MigrationCatalogContainsEveryForwardSource)$'
MCP_SQLITE_PATTERN = r'^Test(MCP|ToolUnknown|TaskControlCancelTreeAndInvocationOutcomes)'
ARTIFACT_SQLITE_PATTERN = r'^Test(Artifact.*|V68Artifact.*|ShippedPluginDistributionRejectsPartialNativeFallback|MigrationCatalogContainsEveryForwardSource)$'
CAPABILITIES_SQLITE_PATTERN = 'Test(MainQueuesSecondRequest|SerialMain|Recall.*|ConversationalRecall.*|.*UI.*|ReplyStream.*|InboundAdmission|Files|AccountFiles|.*Refresh.*|.*ModelMenu.*|Capability.*|Guided.*|FeishuStatus.*|FeedbackProjection.*|FeedbackUnavailableProjection.*|DeliveryProjection.*|FrozenDelivery.*|ManagedCard.*|CardPresentation.*|TerminalInterface.*|ModelPicker.*|ModelConnection.*|ModelSettings.*|SettingsDraft.*|Coding(Check|Project|Environment|Container|Architecture|Development).*|TaskCode.*|TaskChildInheritsWorkScopeAndOwnerReportIsTaskBound|CodingPluginActualImportAndReportPreserveSourceAndOriginalFacts|CandidateSnapshot.*|ReviewSnapshot.*)'
WEB_EXTRACT_SQLITE_PATTERN = r'WebPlugin(Extract|Route)'
SQLITE_PATTERNS = {'apps-sqlite': APPS_SQLITE_PATTERN, 'github-sqlite': GITHUB_SQLITE_PATTERN,
                   'mcp-sqlite': MCP_SQLITE_PATTERN, 'artifact-sqlite': ARTIFACT_SQLITE_PATTERN,
                   'capabilities-sqlite': CAPABILITIES_SQLITE_PATTERN,
                   'web-extract-sqlite': WEB_EXTRACT_SQLITE_PATTERN}
PACKAGE_BATCH_SIZE = 12
APP_DEADLINE_TESTS = {
    'TestAppsDirectoryActualSourcePolicyPagesVersionAndColdLifecycle',
    'TestGitHubDefaultProductionControlPollAndColdLifecycle',
}
PACKAGE_TIMEOUT_MINUTES = 15
RACE = ['go', 'test', '-race', '-count=1', f'-timeout={PACKAGE_TIMEOUT_MINUTES}m']
MEMORY_PATTERN = 'Memory|Layered|Semantic|AutomaticRecall|Recall|Forget|Evidence|ObjectIDs|RootFailureNotice|ExperienceApproved'
TEN_MINUTE_RACE = ['go', 'test', '-race', '-count=1', '-timeout=10m']
# The approval roots share a five-second context across three Drain phases.
# Preserve the original placement of these isolated roots in extended shard 1.
SHARD_ONE_SQLITE = ['TestChildApprovalIsPerInvocationAndWaitingTreeReleasesLeases',
                    'TestDelegationPluginApprovalIsPerInvocationAndWaitingTreeReleasesLeases',
                    'TestMCPPluginOriginalFrameWithFortyThousandTextBlocks']
# Give checks with tight fixture deadlines the full CPU budget in their shards.
SERIAL_SQLITE = [*SHARD_ONE_SQLITE, 'TestMCPPluginActualPagedFiveHundredToolsUseCompleteFrozenCatalog',
                 'TestMCPPluginOriginalSixteenPageFourThousandNinetySixEntryCatalog',
                 'TestTaskControlAppendWaitsOutsideTransactionForPauseBoundary',
                 'TestMainQueuesSecondRequestUntilFirstTaskHandoffReply',
                 'TestTasksRunConcurrentlyAndMainRetainsReservedSlot',
                 'TestEvidencePluginLinksBoundedPagesAndOldCatalogSelection',
                 'TestToolDiscoveryActualFrozenMetadataBeyondOrdinaryInputLimit',
                 'TestWebPluginReadMainCodeModeUsesScopedPersistedDocument',
                 'TestUIFormViewSnapshotReceiptRecoveryRetainsOriginalGraphAndForgetFence']
ARTIFACT_DEADLINE_SQLITE = [
    'TestArtifactWorkbenchSearchDoesNotReserveWriter',
    'TestArtifactQueryRecoveryFrozenDeadline',
    'TestArtifactQueryRecoveryUnsafeReceiptStaysUnknown',
    'TestArtifactDeadlineClosesBlockedStream',
    'TestArtifactBinaryOutputHonorsFrozenToolDeadline',
    'TestArtifactExternalStreamTimeoutRetainsUnknownWithoutRetry',
]
# The full migration history needs its own deadline and native Go parallelism.
SQLITE_MIGRATION_HISTORY = 'TestTaskMigrationFromEveryPriorVersion'
# Independently compiled plugin and retained-version cases have enlarged this
# package. Bound process batches rather than relaxing its aggregate alarm.
SQLITE_BATCH_SIZE = 8


def show_failure(path, code):
    # Keep the initiating failure visible in CI; cancelled siblings must not
    # bury it in their partial Go JSON output. Full logs remain in artifacts.
    if code not in (0, 130) and path.is_file():
        print(path.read_text(errors='replace')[-8000:], file=sys.stderr, flush=True)


def groups(packages, part=None, *, exclude_rsi=False, include_rsi=False):
    if (not packages or len(set(packages)) != len(packages) or
            not {BRIDGE, RECORDER, SQLITE} <= set(packages) or
            any(not isinstance(p, str) or not p.startswith('github.com/z-chenhao/assistant/') or
                any(c.isspace() for c in p) for p in packages)):
        raise ValueError('invalid or incomplete Go package inventory')
    if part == 'tool-discovery':
        module = SQLITE.removesuffix('/internal/agent/sqlite')
        roots = tuple(f'{module}/{path}' for path in TOOL_DISCOVERY_PACKAGE_TREES)
        exact = {f'{module}/{path}' for path in TOOL_DISCOVERY_PACKAGES}
        if not (set(roots) | exact) <= set(packages):
            raise ValueError('missing tool-discovery race package inventory')
        related = [package for package in packages
                   if package in exact or any(package == root or package.startswith(root + '/') for root in roots)]
        return [('remainder', [SQLITE]), ('tool-discovery-packages', related)]
    if part in ('app', 'apps'):
        if APP not in packages:
            raise ValueError('missing App package inventory')
        return [('app', [APP])]
    if part == 'sqlite-history' and include_rsi:
        if RSI not in packages:
            raise ValueError('missing RSI package inventory')
        return [('remainder', [SQLITE]), ('rsi', [RSI])]
    if part in ('sqlite', 'sqlite-history', 'memory') or part in SQLITE_PATTERNS:
        return [('remainder', [SQLITE])]
    # The recorder intentionally drops diagnostics after 100 ms. Its 60 ms
    # lock-release contract needs CPU time, just like Bridge's RPC deadlines;
    # do not overlap either package with the instrumented SQLite partitions.
    isolated = [('bridge', [BRIDGE]), ('recorder', [RECORDER])]
    if part != 'other-packages' and APP in packages:
        isolated.append(('app', [APP]))
    if RSI in packages and not exclude_rsi:
        isolated.append(('rsi', [RSI]))
    if part in ('packages', 'other-packages'):
        others = [p for p in packages if p not in (BRIDGE, RECORDER, SQLITE, APP, RSI)]
        return isolated + ([('other-packages', others)] if others else [])
    if part is not None:
        raise ValueError('unknown race part')
    return isolated + [('remainder', [p for p in packages if p not in (BRIDGE, RECORDER, APP, RSI)])]


def cpu_budget(*, ceiling=4):
    limits = [ceiling, os.cpu_count() or 1]
    if hasattr(os, 'sched_getaffinity'):
        limits.append(len(os.sched_getaffinity(0)))
    if os.environ.get('GOMAXPROCS'):
        limits.append(int(os.environ['GOMAXPROCS']))
    if min(limits) < 1:
        raise ValueError('invalid race CPU budget')
    return min(limits)


def test_names(text, package=SQLITE):
    names, summaries = [], 0
    for line in text.splitlines():
        if re.fullmatch(r'(Test|Example|Fuzz)[A-Za-z0-9_]*', line):
            if summaries:
                raise ValueError('tests follow the discovery terminator')
            names.append(line)
        elif re.fullmatch(r'Benchmark[A-Za-z0-9_]*', line):
            continue  # Ordinary go test does not execute benchmarks.
        elif line.split()[:2] == ['ok', package]:
            summaries += 1
        elif not line.strip():
            continue
        else:
            raise ValueError('unrecognized Go test discovery output')
    if not names or len(names) != len(set(names)) or summaries != 1:
        raise ValueError('missing or duplicate Go root inventory')
    return names


def timing_hints(package=SQLITE):
    data = json.loads(Path(__file__).with_name('race_timings.json').read_text())
    if package == SQLITE:
        return data['seconds']
    return data['package_seconds'][package.rsplit('/', 1)[-1]]


def partitions(names, workers, seconds=None, maximum_size=None):
    if not names or len(names) != len(set(names)) or workers < 1:
        raise ValueError('invalid test partition inventory')
    if maximum_size is not None and (maximum_size < 1 or workers * maximum_size < len(names)):
        raise ValueError('invalid test maximum batch size')
    count = min(workers, len(names))
    if seconds is None:
        return [names[i::workers] for i in range(count)]
    if any(isinstance(value, bool) or not isinstance(value, (int, float)) or
           not math.isfinite(value) or value <= 0 for value in seconds.values()):
        raise ValueError('invalid test timing hint')
    known = [seconds[name] for name in names if name in seconds]
    fallback = sum(known) / len(known) if known else 1
    # Hints affect placement only. Discovery admits every new Test/Example/Fuzz
    # root; removed names in historical measurements cannot enter execution.
    costs = {name: seconds.get(name, fallback) for name in names}
    slices, loads = [[] for _ in range(count)], [0] * count
    for name in sorted(names, key=lambda name: (-costs[name], name)):
        eligible = [i for i in range(count) if maximum_size is None or len(slices[i]) < maximum_size]
        target = min(eligible, key=lambda i: (loads[i], len(slices[i]), i))
        slices[target].append(name)
        loads[target] += costs[name]
    return slices


def root_verdict(path, expected, package):
    observed, packages, outcomes = Counter(), [], {}
    for line in path.read_text().splitlines():
        event = json.loads(line)
        if not isinstance(event, dict):
            raise ValueError('malformed Go test event')
        name, action = event.get('Test'), event.get('Action')
        if name and '/' not in name and action in ('pass', 'skip', 'fail'):
            if event.get('Package') != package:
                raise ValueError('foreign Go root evidence')
            observed[name] += 1
            outcomes[name] = dict(outcome=action, elapsed_seconds=event.get('Elapsed'))
        elif not name and event.get('Package') == package and action in ('pass', 'skip', 'fail'):
            packages.append(event)
    if (observed != Counter(expected) or len(packages) != 1 or packages[0]['Action'] != 'pass' or
            any(row['outcome'] == 'fail' for row in outcomes.values())):
        raise ValueError('missing, duplicate, unexpected or failed Go roots')
    return dict(tests=outcomes, package_test_seconds=packages[0].get('Elapsed'))


def drive_batch(job, folder, stopped, package, *, fail_fast=True):
    name, command, expected, cpus = job
    output, metrics = folder / (name + '.log'), {}
    diagnostics = folder / (name + '.stderr.log')
    env = os.environ.copy()
    if cpus is not None:
        env['GOMAXPROCS'] = str(cpus)
    began = time.monotonic()
    code = run_command(command, env, output, stopped, metrics, stderr_path=diagnostics)
    result = dict(name=name, command=command, returncode=code,
                  wall_seconds=time.monotonic() - began, gomaxprocs=cpus if cpus is not None else env.get('GOMAXPROCS'), **metrics)
    if expected is not None:
        result['expected_tests'] = expected
        if code == 0:
            try:
                result.update(root_verdict(output, expected, package))
            except (ValueError, OSError, KeyError) as error:
                result.update(returncode=125, evidence_error=str(error))
    if result['returncode']:
        if fail_fast:
            stopped.set()
        show_failure(output, result['returncode'])
        show_failure(diagnostics, result['returncode'])
    print(f"[race] {name}: {result['wall_seconds']:.2f}s (exit {result['returncode']})", flush=True)
    return result


def shard_names(names, shard, seconds=None):
    if shard is None:
        return names
    index, total = shard
    serial = [name for name in SHARD_ONE_SQLITE if name in names]
    regular = [name for name in names if name not in serial]
    buckets = partitions(regular, total, seconds) if regular else []
    while len(buckets) < total:
        buckets.append([])
    if serial:
        buckets[0] = serial + buckets[0]
    return buckets[index - 1]


def run_migration_history(folder, stopped, shard):
    catalog = Path(__file__).resolve().parents[2] / 'internal/agent/sqlite/migrations'
    filenames = sorted(path.name for path in catalog.glob('*.sql'))
    if not filenames or any(not name.startswith(f'{i:03d}_') for i, name in enumerate(filenames, start=1)):
        raise ValueError('incomplete historical migration catalog')
    index, total = shard
    versions = [str(version) for version in range(index - 1, len(filenames), total)]
    if not versions:
        raise ValueError('empty historical migration shard')
    root = SQLITE_MIGRATION_HISTORY
    name = 'sqlite-migrations'
    selector = f'^{root}$/^(' + '|'.join(versions) + ')$'
    command = [*RACE, '-json', '-run', selector, SQLITE]
    row = drive_batch((name, command, [root], cpu_budget()), folder, stopped, SQLITE)
    if row['returncode'] == 0:
        events = (json.loads(line) for line in (folder / (name + '.log')).read_text().splitlines())
        cases = Counter((event['Test'], event['Action']) for event in events
                        if event.get('Action') in ('pass', 'skip', 'fail') and event.get('Package') == SQLITE
                        and event.get('Test', '').startswith(root + '/'))
        expected = Counter((f'{root}/{version}', 'pass') for version in versions)
        if cases != expected:
            row.update(returncode=125, evidence_error='missing, duplicate or unexpected migration cases')
            print(row['evidence_error'], file=sys.stderr)
        row['migration_versions'] = versions
        row['migration_outcomes'] = sorted(cases.elements())
    return dict(row, packages=[SQLITE])


def run_remainder(selected, folder, stopped, memory=False, pattern=None, shard=None, exclude_parts=()):
    started = time.monotonic()
    flags = TEN_MINUTE_RACE if memory or pattern == CAPABILITIES_SQLITE_PATTERN else RACE
    artifact = pattern == ARTIFACT_SQLITE_PATTERN
    if artifact or pattern in (MCP_SQLITE_PATTERN, TOOL_DISCOVERY_PATTERN):
        flags = [*flags, '-p=1']
    discovery, metrics = flags + ['-list', '.', SQLITE], {}
    listing = folder / 'sqlite-list.log'
    diagnostics = folder / 'sqlite-list.stderr.log'
    code = run_command(discovery, os.environ.copy(), listing, stopped, metrics, stderr_path=diagnostics)
    row = dict(name='remainder', packages=selected, discovery=discovery,
               discovery_metrics=metrics, returncode=code, workers=[])
    if shard is not None:
        row['shard'] = f'{shard[0]}/{shard[1]}'
    if code:
        show_failure(listing, code)
        show_failure(diagnostics, code)
        return dict(row, wall_seconds=time.monotonic() - started)
    names = test_names(listing.read_text())
    if not set(SERIAL_SQLITE) <= set(names):
        raise ValueError('timing-sensitive SQLite inventory changed')
    if memory or pattern:
        names = [name for name in names if re.search(MEMORY_PATTERN if memory else pattern, name)]
        if not names:
            raise ValueError('missing selected SQLite race inventory')
    if exclude_parts:
        if 'sqlite-history' in exclude_parts and SQLITE_MIGRATION_HISTORY not in names:
            raise ValueError('historical SQLite migration root missing')
        patterns = {'memory': MEMORY_PATTERN, 'capabilities-sqlite': CAPABILITIES_SQLITE_PATTERN,
                    'sqlite-history': f'^{SQLITE_MIGRATION_HISTORY}$',
                    'migration-catalog': r'^TestMigrationCatalogContainsEveryForwardSource$'}
        delegated = re.compile('|'.join(f'(?:{patterns[part]})' for part in exclude_parts))
        row['excluded_tests'] = [name for name in names if delegated.search(name)]
        names = [name for name in names if not delegated.search(name)]
    seconds = timing_hints()
    names = shard_names(names, shard, None if artifact else seconds)
    if not names:
        drained = metrics.get('owned_group_drained') is True
        return dict(row, expected_tests=[], isolated_tests=[], cpu_budget=cpu_budget(), workers=[],
                    selection_complete=True, returncode=0 if drained else 1, owned_group_drained=drained,
                    cpu_seconds=metrics.get('cpu_seconds'), wall_seconds=time.monotonic() - started)
    sharded_artifact = artifact and shard is not None
    isolated = [*SERIAL_SQLITE, *ARTIFACT_DEADLINE_SQLITE] if sharded_artifact else SERIAL_SQLITE
    serial = [name for name in isolated if name in names]
    budget = cpu_budget()
    native_parallelism = artifact or pattern == WEB_EXTRACT_SQLITE_PATTERN
    sqlite_workers = 1 if native_parallelism else max(1, min(3, budget - 1))
    if selected == [SQLITE] and (
            (memory and shard is not None)
            or (not memory and pattern is None and 'sqlite-history' in exclude_parts)
            or (pattern == CAPABILITIES_SQLITE_PATTERN and shard is not None)
            or pattern == TOOL_DISCOVERY_PATTERN):
        sqlite_workers = budget
    worker_cpus = None if native_parallelism else 1
    shared_web_extract = pattern == WEB_EXTRACT_SQLITE_PATTERN and shard is None
    if sharded_artifact or shared_web_extract:
        sqlite_workers = min(2, budget)
        worker_cpus = budget // sqlite_workers
    history = [SQLITE_MIGRATION_HISTORY] if SQLITE_MIGRATION_HISTORY in names else []
    remaining = [n for n in names if n not in serial and n not in history]
    if not remaining:
        slices = []
    elif artifact:
        slices = [group[start:start + SQLITE_BATCH_SIZE]
                  for group in partitions(remaining, sqlite_workers, None)
                  for start in range(0, len(group), SQLITE_BATCH_SIZE)]
    else:
        batch_count = max(sqlite_workers, math.ceil(len(remaining) / SQLITE_BATCH_SIZE))
        slices = partitions(remaining, batch_count, seconds, maximum_size=SQLITE_BATCH_SIZE)
    row.update(partition_strategy='discovery_order' if artifact else 'longest_measured_first',
               timing_hints=seconds,
               unmeasured_tests=[n for n in names if n not in seconds],
               sqlite_workers=sqlite_workers, maximum_batch_roots=SQLITE_BATCH_SIZE)
    jobs = [(f'sqlite-{i + 1}', flags + ['-json', '-run', '^(' + '|'.join(group) + ')$', SQLITE], group, worker_cpus)
            for i, group in enumerate(slices)]
    others = [p for p in selected if p != SQLITE]
    if others:
        jobs.append(('other-packages', flags + ['-p=1', *others], None, 1))
    drive = partial(drive_batch, folder=folder, stopped=stopped, package=SQLITE, fail_fast=not shared_web_extract)
    workers = []
    for name, roots in (('sqlite-serial', serial), ('sqlite-migrations', history)):
        if roots:
            workers.append(drive((name, flags + ['-json', '-run', '^(' + '|'.join(roots) + ')$', SQLITE],
                                  roots, budget)))
            if workers[-1]['returncode']:
                break
    if all(worker['returncode'] == 0 for worker in workers):
        with ThreadPoolExecutor(max_workers=min(budget, sqlite_workers + bool(others))) as pool:
            workers.extend(pool.map(drive, jobs))
    observed = Counter(name for worker in workers for name in worker.get('tests', {}))
    drained = metrics.get('owned_group_drained') is True and all(
        worker.get('owned_group_drained') is True for worker in workers)
    # wait4 in run_command measures each owned child independently, so summing
    # concurrent workers does not double-count global RUSAGE_CHILDREN deltas.
    costs = [metrics.get('cpu_seconds'), *[w.get('cpu_seconds') for w in workers]]
    if pattern == TOOL_DISCOVERY_PATTERN and all(w['returncode'] == 0 for w in workers):
        elapsed = [worker.get('package_test_seconds') for worker in workers]
        if not all(type(seconds) in (float, int) and math.isfinite(seconds) and seconds >= 0 for seconds in elapsed):
            row['evidence_error'] = 'missing tool-discovery package runtimes'
        else:
            row['package_test_seconds'] = sum(elapsed)
            if row['package_test_seconds'] >= PACKAGE_TIMEOUT_MINUTES * 60:
                row['evidence_error'] = 'combined tool-discovery tests exceeded the original package timeout'
        if 'evidence_error' in row:
            print(row['evidence_error'], file=sys.stderr, flush=True)
    return dict(row, expected_tests=names, isolated_tests=serial + history, cpu_budget=budget, workers=workers,
                selection_complete=observed == Counter(names),
                returncode=0 if (drained and 'evidence_error' not in row and observed == Counter(names)
                                 and all(w['returncode'] == 0 for w in workers)) else 1,
                owned_group_drained=drained,
                cpu_seconds=sum(costs) if all(c is not None for c in costs) else None,
                wall_seconds=time.monotonic() - started)



def run_batched_package(package, folder, stopped, pattern='.', shard=None):
    started = time.monotonic()
    name = package.rsplit('/', 1)[-1]
    discovery = RACE + ['-list', pattern, package]
    listing, metrics = folder / (name + '-list.log'), {}
    diagnostics = folder / (name + '-list.stderr.log')
    code = run_command(discovery, os.environ.copy(), listing, stopped, metrics, stderr_path=diagnostics)
    row = dict(name=name, packages=[package], discovery=discovery, discovery_metrics=metrics)
    if code:
        show_failure(listing, code)
        show_failure(diagnostics, code)
        return dict(row, returncode=code, wall_seconds=time.monotonic() - started)
    names = test_names(listing.read_text(), package)
    seconds = timing_hints(package)
    if shard is not None:
        index, total = shard
        if total > len(names):
            raise ValueError('more race shards than discovered package roots')
        row.update(shard=f'{index}/{total}', discovered_test_count=len(names))
        names = partitions(names, total, seconds)[index - 1]
    dedicated_app = package == APP and shard is not None
    budget = cpu_budget() if dedicated_app else min(2, cpu_budget())
    isolated = [test for test in names if test in APP_DEADLINE_TESTS] if dedicated_app else []
    ordinary = [test for test in names if test not in isolated]
    batch_count = min(len(ordinary), budget * math.ceil(len(ordinary) / (PACKAGE_BATCH_SIZE * budget)))
    batches = partitions(ordinary, batch_count, seconds, maximum_size=PACKAGE_BATCH_SIZE) if ordinary else []
    flags = RACE + ['-p=1', '-json', '-run']
    jobs = [(f'{name}-{i + 1}', [*flags, '^(' + '|'.join(batch) + ')$', package], batch, 1)
            for i, batch in enumerate(batches)]
    drive = partial(drive_batch, folder=folder, stopped=stopped, package=package)
    workers = []
    if isolated:
        command = [*flags, '^(' + '|'.join(isolated) + ')$', package]
        workers.append(drive((name + '-serial', command, isolated, budget)))
        row['isolated_tests'] = isolated
    if all(worker['returncode'] == 0 for worker in workers):
        with ThreadPoolExecutor(max_workers=budget) as pool:
            workers.extend(pool.map(drive, jobs))
    observed = Counter(name for worker in workers for name in worker.get('tests', {}))
    drained = metrics.get('owned_group_drained') is True and all(
        worker.get('owned_group_drained') is True for worker in workers)
    costs = [metrics.get('cpu_seconds'), *[w.get('cpu_seconds') for w in workers]]
    return dict(row, expected_tests=names, maximum_batch_roots=PACKAGE_BATCH_SIZE, cpu_budget=budget, workers=workers,
                selection_complete=observed == Counter(names), owned_group_drained=drained,
                returncode=0 if drained and observed == Counter(names) and all(w['returncode'] == 0 for w in workers) else 1,
                cpu_seconds=sum(costs) if all(c is not None for c in costs) else None,
                wall_seconds=time.monotonic() - started)


def main(part=None, shard=None, exclude_parts=(), *, include_rsi=False):
    excluded_by_part = {**dict.fromkeys(SQLITE_PATTERNS, ('memory',)),
                        'apps-sqlite': ('memory', 'capabilities-sqlite'), 'tool-discovery': ('memory',),
                        'artifact-sqlite': ('memory', 'migration-catalog'),
                        'github-sqlite': ('memory', 'migration-catalog'),
                        'sqlite': ('sqlite-history',), 'other-packages': ('rsi',)}
    if include_rsi and part != 'sqlite-history':
        raise ValueError('--include-rsi requires a historical SQLite shard')
    if len(set(exclude_parts)) != len(exclude_parts) or not set(exclude_parts) <= set(excluded_by_part.get(part, ())):
        raise ValueError('--exclude-part requires distinct owners allowed by its race part')
    parsed_shard = parse_shard(shard)
    if part == 'sqlite-history' and parsed_shard is None:
        raise ValueError('--part sqlite-history requires --shard')
    if parsed_shard is not None and part not in ('app', 'apps', 'sqlite', 'sqlite-history', 'memory', *SQLITE_PATTERNS):
        raise ValueError('sharding is only supported for App and SQLite race parts')
    source = source_state()
    list_command = ['go', 'list']
    if part == 'tool-discovery':
        list_command.append('-race')
    packages = subprocess.check_output([*list_command, './...'], text=True).splitlines()
    plan = groups(packages, part, exclude_rsi='rsi' in exclude_parts, include_rsi=include_rsi)
    selected_packages = [p for _, selected in plan for p in selected]
    if parsed_shard is not None:
        folder = Path(f'evidence/race-{part}-shard-{parsed_shard[0]}-of-{parsed_shard[1]}')
    else:
        folder = Path(f'evidence/race-{part}' if part in ('app', 'apps', 'tool-discovery') else 'evidence/race')
    folder.mkdir(parents=True, exist_ok=True)
    for name in ('bridge', 'recorder', 'remainder', 'other-packages', 'tool-discovery-packages'):
        (folder / (name + '.log')).unlink(missing_ok=True)
    for pattern in ('sqlite-*.log', 'app-*.log', 'rsi-*.log'):
        for path in folder.glob(pattern):
            path.unlink()
    (folder / 'inventory.json').unlink(missing_ok=True)
    stopped = threading.Event()
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, lambda *_: stopped.set())
    rows = []
    passed = True
    owned_cache = None
    previous_cache = os.environ.get('STEWARD_TEST_BUILD_CACHE_DIR')
    if not previous_cache:
        owned_cache = tempfile.TemporaryDirectory(prefix='steward-race-bins-')
        os.environ['STEWARD_TEST_BUILD_CACHE_DIR'] = owned_cache.name
    try:
        for name, selected in plan:
            if not selected:
                continue
            if part == 'sqlite-history' and name == 'remainder':
                row = run_migration_history(folder, stopped, parsed_shard)
            elif name == 'remainder':
                row = run_remainder(selected, folder, stopped, memory=part == 'memory',
                                    pattern=(TOOL_DISCOVERY_PATTERN if part == 'tool-discovery' else SQLITE_PATTERNS.get(part)),
                                    shard=parsed_shard,
                                    exclude_parts=exclude_parts)
            elif name in ('app', 'rsi'):
                row = run_batched_package(selected[0], folder, stopped, APP_PATTERN if part == 'apps' else '.',
                                          shard=parsed_shard)
            else:
                command, metrics, env = RACE + selected, {}, os.environ.copy()
                if name == 'tool-discovery-packages':
                    command = RACE + ['-json', '-p', '1', '-run', TOOL_DISCOVERY_PATTERN, *selected]
                elif name == 'other-packages':
                    command.insert(len(RACE), f'-p={max(1, cpu_budget() - 1)}')
                    env['GOMAXPROCS'] = '1'
                started = time.monotonic()
                code = run_command(command, env, folder / (name + '.log'), stopped, metrics)
                row = dict(name=name, packages=selected, command=command, returncode=code,
                           wall_seconds=time.monotonic() - started, **metrics)
                show_failure(folder / (name + '.log'), code)
            rows.append(row)
            if row['returncode']:
                passed = False
                break
    finally:
        if owned_cache is not None:
            os.environ.pop('STEWARD_TEST_BUILD_CACHE_DIR', None)
            owned_cache.cleanup()
        stable = source == source_state()
        executed = [p for row in rows if row['returncode'] == 0 for p in row['packages']]
        passed = (passed and stable and not stopped.is_set() and sorted(executed) == sorted(selected_packages)
                  and all(row.get('owned_group_drained') is True for row in rows))
        report = dict(version=1, **source, source_stable=stable, packages=packages,
                      part=part, shard=shard, selected_packages=selected_packages, stages=rows, passed=passed)
        (folder / 'inventory.json').write_text(json.dumps(report, indent=2) + '\n')
    return 0 if passed else 1


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--part', choices=['packages', 'app', 'other-packages', 'sqlite', 'sqlite-history', 'memory', 'apps', 'tool-discovery', *SQLITE_PATTERNS])
    parser.add_argument('--shard', help='Optional deterministic K/N shard (1-indexed) for App and SQLite race parts')
    parser.add_argument('--exclude-part', action='append', default=[],
                        choices=['memory', 'capabilities-sqlite', 'sqlite-history', 'migration-catalog', 'rsi'],
                        help='Omit roots covered by a separate required race part')
    parser.add_argument('--include-rsi', action='store_true',
                        help='Run the corresponding RSI shard after historical upgrades')
    parsed = parser.parse_args()
    raise SystemExit(main(parsed.part, parsed.shard, parsed.exclude_part, include_rsi=parsed.include_rsi))
