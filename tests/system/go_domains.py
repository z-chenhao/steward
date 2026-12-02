#!/usr/bin/env python3
"""Distribute the ordinary Go recipes and audit their actual test roots."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess
import tempfile
import threading
import time

from ci import command as ci_command
from race import (
    APP, APP_PATTERN, BRIDGE, MEMORY_PATTERN, RECORDER, SERIAL_SQLITE, SQLITE,
    SQLITE_MIGRATION_HISTORY, SQLITE_PATTERNS, TOOL_DISCOVERY_PATTERN, cpu_budget, partitions, timing_hints,
)
from runner import parse_shard, run_command, source_state

ROOT = Path(__file__).resolve().parents[2]
PACKAGES = {'app': APP, 'sqlite': SQLITE, 'web': APP.rsplit('/', 1)[0] + '/interaction/web'}
RSI = APP.removesuffix('/app') + '/rsi'
STEWARD_CLI = APP.removesuffix('/internal/app') + '/cmd/steward'
RACE_OWNERS = {
    'core': {
        ('memory-context', APP): ('TestMemoryInspectorActualOwnerPageGraphPinDisableAndFirstColdReference',),
        ('memory-context', RSI): (
            'TestMemoryInspectorActualIsolatedPresentationMatchesOriginalWithoutLedgerWrites',
            'TestMemoryInspectorBootstrapIndependentOwnerCasesAndRetainedSelection',
        ),
        ('artifact-plugins', RSI): (
            'TestArtifactWorkbenchIndependentPoliciesAndVersionLifecycle',
            'TestArtifactWorkbenchStreamFullCatalogueAndRejectPartialMetadata',
        ),
        ('github-plugins', RSI): ('TestGitHubBootstrapIndependentOracleAndOriginalSelection',),
        ('github-plugins', STEWARD_CLI): (
            'TestGitHubCLIControlPersistsWithoutExecutionReadiness',
            'TestGitHubCLISelectsOnlyExplicitPRWhenTwoWatchesAreConfigured',
            'TestGitHubCLISuccessfulPollPersistsDedupAndFailureBoundary',
        ),
    },
    'domains': {
        ('connected-apps', RSI): (
            'TestAppsBootstrapIndependentOwnerResourcesAndColdSelection',
            'TestConnectedAppsBootstrapVerifiesOfflineAndPreservesOwnerSelection',
        ),
    },
}
OTHER_DEADLINE_PACKAGES = (BRIDGE, RECORDER, APP.rsplit('/', 1)[0] + '/computer/environment')
RECIPE_COUNTS = {'core': 4, 'domains': 3}
REQUIRED_RACE_PATTERNS = {
    'app': (APP_PATTERN,),
    'sqlite': (MEMORY_PATTERN, TOOL_DISCOVERY_PATTERN, *(SQLITE_PATTERNS[part] for part in
                                ('apps-sqlite', 'artifact-sqlite', 'capabilities-sqlite',
                                 'github-sqlite', 'mcp-sqlite'))),
}


def go_test(workers=1):
    return ['go', 'test', '-p', str(workers), '-timeout=15m']


def recipes(suite='domains'):
    output = subprocess.check_output(['make', '--no-print-directory', '-n', f'test-go-{suite}'], cwd=ROOT, text=True)
    commands = [shlex.split(line) for line in output.splitlines() if line.startswith('go test ')]
    for command in commands:
        selector = command[6:-1]
        if (command[:6] != [*go_test(), './...'] or command[-1] != '-count=1'
                or selector[::2] not in (['-run'], ['-skip'], ['-run', '-skip'])
                or len(selector) % 2
                or any(not re.fullmatch(r'\^Test(?:\([A-Za-z|]+\)|[A-Za-z]+)', pattern)
                       for pattern in selector[1::2])):
            raise ValueError('unsupported ordinary Go domain recipe: ' + shlex.join(command))
    if len(commands) != RECIPE_COUNTS[suite]:
        raise ValueError(f'unexpected number of ordinary Go {suite} recipes')
    return [command[6:-1] for command in commands]


def matches(name, selector):
    if selector[0] == '-skip':
        return not re.search(selector[1], name)
    return re.search(selector[1], name) and (len(selector) == 2 or not re.search(selector[3], name))


def sqlite_make_race_recipes():
    # The required Web jobs split test-web-access. Their Memory exclusions
    # already have an owner in REQUIRED_RACE_PATTERNS.
    output = subprocess.check_output(['make', '--no-print-directory', '-n',
                                      'test-web-access', 'WEB_MEMORY_RACE_SKIP='],
                                     cwd=ROOT, text=True)
    selectors = []
    for line in output.splitlines():
        if not line.startswith('go test '):
            continue
        command = shlex.split(line)
        if './internal/agent/sqlite' not in command:
            continue
        if command[:3] != ['go', 'test', '-race'] or '-run' not in command or command[-1] != '-count=1':
            raise ValueError('unsupported SQLite race recipe: ' + line)
        selector = command[command.index('-run'):-1]
        if len(selector) % 2 or selector[::2] not in (['-run'], ['-run', '-skip']):
            raise ValueError('unsupported SQLite race selector: ' + line)
        selectors.append(selector)
    return selectors


def web_bootstrap_race():
    recipe = shlex.split(ci_command('web-bootstrap-race'))
    output = subprocess.check_output([recipe[0], '--no-print-directory', '-n', *recipe[1:]],
                                     cwd=ROOT, text=True)
    tests = (shlex.split(line) for line in output.splitlines() if line.startswith('go test '))
    command, = (tokens for tokens in tests if './internal/rsi' in tokens)
    selector = command[command.index('-run'):-1]
    locations = command[3:command.index('-run')]
    if (command[:3] != ['go', 'test', '-race'] or command[-1] != '-count=1'
            or sorted(locations) != ['./internal/app', './internal/rsi']
            or len(selector) != 4 or selector[::2] != ['-run', '-skip']):
        raise ValueError('unsupported required Web bootstrap race: ' + shlex.join(command))
    module = APP.removesuffix('/internal/app')
    return {module + path[1:]: selector for path in locations}


def delegate_required_races(selected, selector, race_recipes):
    covered = {(package, name) for package, names in selected.items() if package in race_recipes
               for name in names if matches(name, race_recipes[package])}
    ordinary_names = {name for package, names in selected.items()
                      for name in names if (package, name) not in covered}
    # A Go skip expression is global to this invocation. Keep colliding names
    # when another package still needs the ordinary execution.
    excluded = sorted({name for _, name in covered} - ordinary_names)
    if not excluded:
        return selected, selector, []
    skipped = set(excluded)
    ordinary = {package: [name for name in names if name not in skipped] for package, names in selected.items()}
    extra = '^(' + '|'.join(re.escape(name) for name in excluded) + ')$'
    flags = list(selector)
    if '-skip' in flags:
        index = flags.index('-skip') + 1
        flags[index] = f'({flags[index]})|({extra})'
    else:
        flags.extend(('-skip', extra))
    delegated = sorted(f'{package}/{name}' for package, name in covered if name in skipped)
    return ordinary, flags, delegated


def connected_apps_web_race():
    recipe = shlex.split(ci_command('connected-apps'))
    output = subprocess.check_output([recipe[0], '--no-print-directory', '-n', *recipe[1:]],
                                     cwd=ROOT, text=True)
    commands = [shlex.split(line) for line in output.splitlines()]
    command, = (args for args in commands if './internal/interaction/web' in args and '-race' in args)
    go_index = command.index('go')
    selector = command[command.index('-run'):-1]
    if (command[go_index:go_index + 3] != ['go', 'test', '-race'] or command[-1] != '-count=1' or
            len(selector) % 2 or selector[::2] not in (['-run'], ['-run', '-skip'])):
        raise ValueError('unsupported required Connected Apps Web race: ' + shlex.join(command))
    return selector


def delegated_roots(part, names):
    if part == 'web':
        selector = connected_apps_web_race()
        if any('/' in pattern for pattern in selector[1::2]):
            return set()
        return {name for name in names if matches(name, selector)}
    patterns = REQUIRED_RACE_PATTERNS[part]
    direct_races = sqlite_make_race_recipes() if part == 'sqlite' else ()
    return {name for name in names if any(re.search(pattern, name) for pattern in patterns)
            or any(matches(name, selector) for selector in direct_races)}


def json_events(log):
    return (json.loads(row) for row in log.read_text().splitlines())


def package_results(events, packages):
    terminal = Counter(event['Package'] for event in events
                       if not event.get('Test') and event.get('Action') in ('pass', 'skip'))
    if terminal != Counter(iter(packages)):
        raise ValueError('missing, duplicate or unexpected Go package completion')


def discover(log, packages):
    inventory = {package: [] for package in packages}
    events = list(json_events(log))
    package_results(events, packages)
    for event in events:
        if event.get('Action') != 'output':
            continue
        for line in event['Output'].splitlines():
            if line.startswith(('Test', 'Fuzz', 'Example')) and line.isidentifier():
                inventory[event['Package']].append(line)
    if any(len(names) != len(set(names)) for names in inventory.values()):
        raise ValueError('duplicate Go roots in discovery')
    return inventory


def results(log, expected):
    events = list(json_events(log))
    package_results(events, expected)
    found = Counter()
    outcomes = {package: {} for package in expected}
    for event in events:
        name, action = event.get('Test'), event.get('Action')
        if name and '/' not in name and action in ('pass', 'skip', 'fail'):
            package = event['Package']
            found[package, name] += 1
            outcomes[package][name] = dict(outcome=action, elapsed_seconds=event.get('Elapsed'))
    if (found != Counter((package, name) for package, names in expected.items() for name in names)
            or any(r['outcome'] == 'fail' for roots in outcomes.values() for r in roots.values())):
        raise ValueError('missing, duplicate, unexpected or failed Go roots')
    return outcomes


def root_groups(names, shard, workers, isolated, costs):
    # Split for runner placement first. CPU isolation within a runner never
    # changes that partition, and measured weights never select a test.
    if shard:
        index, total = shard
        if total > len(names):
            raise ValueError('more Go domain shards than roots')
        names = partitions(names, total, costs)[index - 1]
    serial = [name for name in names if name in isolated]
    parallel = [name for name in names if name not in isolated]
    return serial, partitions(parallel, workers, costs) if parallel else []


def main(part, shard, workers, folder, suite='domains', *, exclude_required_races=False):
    try:
        folder.mkdir(parents=True)
    except FileExistsError:
        raise SystemExit(f'choose a fresh Go domain evidence directory: {folder}') from None
    source = source_state()
    stopped = threading.Event()
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, lambda *_: stopped.set())
    env = os.environ.copy()
    with tempfile.TemporaryDirectory(prefix='steward-go-domains-') as cache:
        env.setdefault('STEWARD_TEST_BUILD_CACHE_DIR', cache)
        commands = recipes(suite)
        required_race_roots = []
        if part == 'other':
            modules = subprocess.check_output(['go', 'list', './...'], text=True).splitlines()
            separate = {SQLITE} if suite == 'core' else set(PACKAGES.values())
            if not separate <= set(modules):
                raise ValueError('ordinary Go domain package inventory changed')
            packages = [package for package in modules if package not in separate]
            if shard:
                index, total = shard
                packages = packages[index - 1::total]
        else:
            packages = [PACKAGES[part]]
        if not packages or len(set(packages)) != len(packages):
            raise ValueError('empty or duplicate Go domain package inventory')
        budget = cpu_budget()
        workers = min(workers, budget)
        reporting = ['-count=1', '-json']
        flags = [*go_test(), *reporting]

        def run(name, command, cpus=None):
            path = folder / (name + '.jsonl')
            diagnostics = folder / (name + '.stderr.log')
            metrics = {}
            worker_env = dict(env, GOMAXPROCS=str(cpus)) if cpus is not None else env
            started = time.monotonic()
            code = run_command(command, worker_env, path, stopped, metrics, stderr_path=diagnostics)
            if code or not metrics.get('owned_group_drained'):
                stopped.set()
                for log in (path, diagnostics):
                    if log.is_file():
                        print(log.read_text(errors='replace')[-8000:], flush=True)
                raise RuntimeError(f'{name} failed or did not drain its process group')
            return path, dict(name=name, command=command, gomaxprocs=worker_env.get('GOMAXPROCS'),
                              wall_seconds=time.monotonic() - started, **metrics)

        discovery_flags = [*go_test(workers), *reporting] if part == 'sqlite' else flags
        listing, discovery = run('discovery', [*discovery_flags, '-list', '.', *packages])
        inventory = discover(listing, packages)
        selections = [{package: [name for name in names if matches(name, selector)]
                       for package, names in inventory.items()} for selector in commands]

        def audit(name, command, expected, cpus=None):
            path, result = run(name, command, cpus)
            try:
                return dict(result, expected=expected, results=results(path, expected))
            except ValueError:
                stopped.set()
                raise

        if part == 'other':
            races = [web_bootstrap_race()] if exclude_required_races else []
            if exclude_required_races:
                races.extend({package: ['-run', '^(' + '|'.join(map(re.escape, names)) + ')$']}
                             for (_, package), names in RACE_OWNERS[suite].items())
            package_flags = [*go_test(workers), *reporting]
            worker_cpus = 1 if workers > 1 else None
            rows = []
            for i, (selector, selected) in enumerate(zip(commands, selections), start=1):
                for owner in races:
                    selected, selector, delegated = delegate_required_races(selected, selector, owner)
                    required_race_roots.extend(delegated)
                active = {package: roots for package, roots in selected.items() if roots}
                if workers > 1:
                    # These packages check short real-time deadlines.
                    for package in OTHER_DEADLINE_PACKAGES:
                        if package in active:
                            isolated = {package: active.pop(package)}
                            name = f'other-{i}-{package.rsplit("/", 1)[-1]}'
                            rows.append(audit(name, [*flags, *selector, package], isolated, budget))
                if active:
                    rows.append(audit(f'other-{i}', [*package_flags, *selector, *active], active, worker_cpus))
        else:
            package, = packages
            names = [name for selected in selections for name in selected[package]]
            if exclude_required_races:
                delegated = delegated_roots(part, names)
                required_race_roots = sorted(delegated)
                names = [name for name in names if name not in delegated]
            isolated = [*SERIAL_SQLITE, SQLITE_MIGRATION_HISTORY] if part == 'sqlite' else ()
            if part == 'app':
                weights = Path(__file__).with_name('go-app-timings.json')
                costs = json.loads(weights.read_text())['seconds']
            else:
                costs = timing_hints()
            serial, groups = root_groups(names, shard, workers, isolated, costs)

            def drive(name, selected, cpus):
                return audit(name, [*flags, '-run', '^(' + '|'.join(selected) + ')$', package], {package: selected}, cpus)

            rows = [drive(part + '-isolated', serial, budget)] if serial else []
            with ThreadPoolExecutor(max_workers=workers) as pool:
                rows.extend(pool.map(lambda pair: drive(f'{part}-{pair[0]}', pair[1], 1 if workers > 1 else None),
                                     enumerate(groups, start=1)))
        stable = source == source_state()
        passed = stable and not stopped.is_set()
        (folder / 'inventory.json').write_text(json.dumps(dict(
            version=1, **source, source_stable=stable, suite=suite, part=part, shard=shard,
            packages=packages, selectors=commands, discovery=discovery, required_race_roots=required_race_roots,
            stages=rows, passed=passed), indent=2) + '\n')
        return 0 if passed else 1


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--suite', choices=tuple(RECIPE_COUNTS), default='domains')
    parser.add_argument('--package', choices=(*PACKAGES, 'other'), required=True)
    parser.add_argument('--shard', help='Run partition K/N (1-indexed)')
    parser.add_argument('--workers', type=int, default=1)
    parser.add_argument('--exclude-required-races', action='store_true', help='Run overlapping roots in their required race jobs')
    parser.add_argument('--evidence', type=Path)
    args = parser.parse_args()
    if args.workers < 1:
        parser.error('a positive worker count is required')
    part = args.package
    if args.suite == 'core' and part not in ('sqlite', 'other'):
        parser.error('the core suite separates SQLite from the remaining packages')
    shard = parse_shard(args.shard)
    suffix = f'-{shard[0]}-of-{shard[1]}' if shard else ''
    folder = args.evidence or Path(f'evidence/go-{args.suite}-{part}{suffix}')
    raise SystemExit(main(part, shard, args.workers, folder, args.suite, exclude_required_races=args.exclude_required_races))
