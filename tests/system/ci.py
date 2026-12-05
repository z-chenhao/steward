#!/usr/bin/env python3
"""The private PR check partition; each lane owns its checkout and processes."""
import argparse
import json
import os
import shlex
import sys

from runner import CORE, REGISTRY
from race import CAPABILITIES_SQLITE_PATTERN, MEMORY_PATTERN
from verify_artifact_plugins import APP_TESTS as ARTIFACT_APP_TESTS
from verify_connected_apps_plugins import MODE_PAIRS
from verify_intelligent_ui import MANAGED_SHARDS

# Keep the public local Make targets intact. CI gives each partition its own
# checkout and runner. GitHub controls when each partition starts.
APPS_RACE_SHARDS = 3
APPS_RACE_LANES = {f'connected-apps-app-{index}': f'{index}/{APPS_RACE_SHARDS}'
                   for index in range(1, APPS_RACE_SHARDS + 1)}
# Longer lanes can request a runner while the rest of the matrix is released.
PRIORITY_LANES = {
    'github-plugins',
    'browser-apps',
    'startup-ui',
    'plugin-lifecycle-2',
    'channels-web-1',
    'connected-apps-app-2',
    'lint',
    'go-domains-sqlite',
    'artifact-plugins',
    'plugin-lifecycle-3',
    'channels-web-4',
    'plugin-lifecycle-1',
    'tools-provider',
}
MEMORY_RACE_SHARDS = 3
MEMORY_TOOL_RACE_SKIP = (
    '^Test(RegistryGroupReplacementKeepsSnapshotsAndOtherGroups|'
    'ToolSearchFindsSchemaAndNamespaceDescriptions|'
    'ToolSearchRanksCapabilitiesWithoutExecutingOrGrantingAccess)$'
)
MEMORY_WEB_RACE_SKIP = '^TestAppsStyles(OriginalAndIndependentLayout|RejectForeignAuthorityAndHiddenDisclosures)$'
WEB_MEMORY_RACE_SKIP = f'^TestWebPlugin.*({MEMORY_PATTERN})'
WEB_MEMORY_RACE_FLAG = 'WEB_MEMORY_RACE_SKIP=' + shlex.quote(WEB_MEMORY_RACE_SKIP)
WEB_BOOTSTRAP_RACE_SKIP = (
    '^Test(ConnectedAppsBootstrapVerifiesOfflineAndPreservesOwnerSelection|'
    'AppsBootstrapIndependentOwnerResourcesAndColdSelection|'
    'ShippedPluginDistributionRejectsPartialNativeFallback)$'
)
SOFTWARE = {
    'go-domains-sqlite': 'python3 tests/system/go_domains.py --package sqlite --workers 4 --exclude-required-races',
    'go-domains-app': ('python3 tests/system/go_domains.py --package app --workers 4 --exclude-required-races\n'
                       f'exec python3 tests/system/race.py --part memory --shard 1/{MEMORY_RACE_SHARDS}'),
    'go-domains': ('python3 tests/system/go_domains.py --package other --exclude-required-races --workers 4\n'
                   'python3 tests/system/go_domains.py --package web --exclude-required-races'),
    'go-core-sqlite': 'python3 tests/system/go_domains.py --suite core --package sqlite --workers 3 --exclude-required-races',
    'go': 'python3 tests/system/go_domains.py --suite core --package other --exclude-required-races --workers 4',
    **{lane: f'python3 tests/system/race.py --part apps --shard {shard}'
       for lane, shard in APPS_RACE_LANES.items()},
    'browser-apps': ('make -j2 test-browser-apps-owner-http test-browser-apps-pages '
                     'test-browser-apps-directory-controls test-browser-apps-memory-inspector'),
    'tool-discovery': "make test-tool-discovery TOOL_DISCOVERY_RACE_ARGS='--exclude-part memory'",
    'connected-apps': ('make -j2 test-connected-apps-race test-connected-apps-sqlite '
                       "APPS_RACE_CPUS=1 APPS_SQLITE_RACE_ARGS='--exclude-part memory --exclude-part capabilities-sqlite'"),
    'browser-infra': 'GOMAXPROCS=2 make -j3 test-browser-web test-infra WEB_BROWSER_GO_CPUS=1',
    'lint': """\
(
    export GOMAXPROCS=2
    make lint
    npm run check --prefix web
    npm test --prefix web
    npm test --prefix runtime/javascript
) &
software=$!
GOMAXPROCS=2 make -j2 test-browser-apps-client test-browser-apps-composition test-browser-apps-resources \\
    test-browser-apps-settings-view test-browser-apps-connect-view &
browser=$!
result=0
wait "$software" || result=$?
wait "$browser" || result=$?
exit "$result"
""",
}
SYSTEM = {
    'startup-ui': ('startup', 'intelligent-ui', 'ui-interactions', 'capability-form-plugins'),
    'tools-provider': ('tools', 'artifacts', 'code-recovery', 'model-menu-plugins'),
    'connected-apps-plugins': ('local-provider', 'account'),
    'channels-web-1': ('feishu-plugins',),
    'main-tasks': ('main', 'tasks', 'task-branch', 'children'),
}
PLUGIN_CONTRACTS = ('mcp-plugins', 'computer-plugins', 'tool-discovery-plugins')
ARTIFACT_RACE_LANES = {f'artifact-race-{index}': f'{index}/3' for index in range(1, 4)}
CHANNEL_WEB_SHARDS = 4
CHANNEL_LANES = {f'channels-web-{index}': f'--web-shard {index}/{CHANNEL_WEB_SHARDS}'
                 for index in range(1, CHANNEL_WEB_SHARDS + 1)}
CHANNEL_TRANSPORT_PR_LANE = 'channels-web-3'
PLUGIN_LIFECYCLE_LANES = {f'plugin-lifecycle-{index}': index for index in range(1, len(MODE_PAIRS) + 1)}
# Balance the recorded product gate durations across the existing jobs. The
# channel and lifecycle checks stay on their current jobs and share the build.
EXTENDED_PRODUCT_GATES = {
    'full-1': ('connected-apps-plugins', 'computer-plugins', 'artifacts', 'task-control'),
    'full-2': ('feishu-plugins', 'intelligent-ui', 'tools', 'recall'),
    'full-3': ('tasks', 'local-provider', 'mcp-plugins', 'automation', 'operations'),
    'channels-web-1': ('capacity', 'main', 'web-plugins'),
    'channels-web-2': ('artifact-plugins', 'capability-form-plugins', 'spend', 'account'),
    'channels-web-3': ('capabilities', 'memory-maintenance', 'startup', 'tool-discovery-plugins', 'task-branch'),
    'channels-web-4': ('channels', 'delivery', 'ui-interactions', 'terminal-input'),
    'plugin-lifecycle-1': ('children', 'foundation'),
    'plugin-lifecycle-2': ('computer', 'codemode'),
    'plugin-lifecycle-3': ('model-menu-plugins', 'computer-use', 'github-plugins', 'tui'),
    'plugin-lifecycle-4': ('code-recovery', 'scheduling'),
}
MEMORY_GATES = ('memory-maintenance', 'recall')
CAPABILITIES = ('task-code-environments', 'task-code-recovery', 'task-code-exact-report', 'tool-loading', 'main-business')
RACE = "go test -race -p 1 ./internal/agent ./internal/coding ./internal/computer/projectcontainer ./internal/config/setup ./internal/interaction/web ./internal/interaction/feishu ./internal/llm/bridge ./internal/app ./internal/llm/secret ./internal/tui -run '" + CAPABILITIES_SQLITE_PATTERN + "' -count=1"
SQLITE_RACE_CACHE_LANES = {
    'go-domains-app', 'connected-apps', 'tool-discovery', 'memory-context', 'memory-race', 'capabilities-race',
    'mcp-race', 'artifact-plugins', 'github-plugins', 'web-access-race', 'web-plugins',
    'coding-environment', 'coding-development',
    *ARTIFACT_RACE_LANES, 'web-extract-race',
}


def plan(kind):
    if kind == 'software':
        names = tuple(SOFTWARE)
    else:
        names = (
            'coding-environment',
            'coding-development',
            'memory-context',
            'memory-race',
            'artifact-plugins',
            *ARTIFACT_RACE_LANES,
            'capabilities-race',
            'web-plugins',
            'web-bootstrap-race',
            'web-extract-race',
            'web-access-race',
            'mcp-race',
            'plugin-contracts',
            'github-plugins',
            'connected-apps-plugins',
            *PLUGIN_LIFECYCLE_LANES,
            'startup-ui',
            'tools-provider',
            *CHANNEL_LANES,
            'main-tasks',
        )
    return dict(include=[dict(
        lane=name,
        sqlite_race_cache=str(name in SQLITE_RACE_CACHE_LANES).lower(),
        ocr=str(name not in APPS_RACE_LANES and name not in ARTIFACT_RACE_LANES
                and name not in ('mcp-race', 'web-extract-race')).lower(),
        frontend=str(name in ('browser-infra', 'lint')).lower(),
        browser=str(name in ('browser-infra', 'browser-apps', 'lint', 'tools-provider', 'startup-ui', 'main-tasks', 'connected-apps-plugins')
                    or name in CHANNEL_LANES or name in PLUGIN_LIFECYCLE_LANES).lower(),
    ) for name in names])


def schedule():
    rows = []
    for kind in ('software', 'system'):
        for entry in plan(kind)['include']:
            lane = entry['lane']
            app_race = lane.startswith(('connected-apps-app-', 'plugin-lifecycle-')) or lane == 'connected-apps-plugins'
            evidence = 'evidence/\n!evidence/coding-image-inputs/**\n' if kind == 'system' else 'evidence/'
            rows.append(dict(entry, kind=kind, name=f'{kind.title()} / {lane}', app_race=app_race, evidence=evidence))
    names = {row['lane'] for row in rows}
    if len(names) != len(rows) or not PRIORITY_LANES or not PRIORITY_LANES < names:
        raise ValueError('CI schedule must partition all required lanes exactly once')
    return {group: {'include': [row for row in rows if (row['lane'] in PRIORITY_LANES) == (group == 'priority')]}
            for group in ('priority', 'standard')}


def product_checks(lane, gates):
    selection = ' '.join('--gate ' + gate for gate in gates)
    if lane in ('startup-ui', 'tools-provider'):
        selection += ' --split-product-gates'
    cap_gate_cpus = lane in ('tools-provider', 'channels-web-4')
    if lane in ('main-tasks', 'startup-ui') or cap_gate_cpus:
        selection += ' --gate-jobs 2'
    cpu_limit = 'GOMAXPROCS=2 ' if cap_gate_cpus else ''
    return f'{cpu_limit}python3 tests/system/runner.py {selection} --binary bin/steward --evidence evidence/e2e-{lane}'


def channel_checks(lane, *, transport=False):
    also_transport = ' --transport-evidence evidence/channels-transport/report.json' if transport else ''
    return (f'make build\npython3 tests/system/entrypoint.py tests/system/verify_channels.py '
            f'{CHANNEL_LANES[lane]} --binary bin/steward --evidence evidence/{lane}/report.json{also_transport}')


def command(lane):
    if lane in SOFTWARE:
        return SOFTWARE[lane]
    if lane in CHANNEL_LANES:
        preparation = channel_checks(lane, transport=lane == CHANNEL_TRANSPORT_PR_LANE)
        gates = MEMORY_GATES if lane == 'channels-web-4' else SYSTEM.get(lane)
        return f'{preparation}\n{product_checks(lane, gates)}' if gates else preparation
    if lane == 'connected-apps-plugins':
        return ('make build\npython3 tests/system/entrypoint.py tests/system/verify_connected_apps_plugins.py '
                '--bootstrap-only --binary bin/steward --evidence evidence/connected-apps-plugins/report.json\n'
                + product_checks(lane, SYSTEM[lane]))
    if lane in SYSTEM or lane == 'plugin-contracts':
        build = 'make build\n'
        if lane == 'tools-provider':
            build += 'npm run test:node --prefix provider-bridge\n'
        return build + product_checks(lane, SYSTEM.get(lane, PLUGIN_CONTRACTS))
    if lane == 'web-access-race':
        return (f'make test-web-core-search-read {WEB_MEMORY_RACE_FLAG}\n'
                'GOMAXPROCS=2 make -j2 test-web-core-contracts test-web-core-fetch '
                f'test-web-core-research test-web-core-html {WEB_MEMORY_RACE_FLAG}')
    if lane == 'web-plugins':
        return (f'make build\nmake test-web-extract-image {WEB_MEMORY_RACE_FLAG}\n'
                'python3 tests/system/runner.py --gate web-plugins --binary bin/steward --evidence evidence/e2e-web-plugins')
    if lane == 'web-bootstrap-race':
        return f'make test-web-extract-bootstrap WEB_BOOTSTRAP_RACE_SKIP={shlex.quote(WEB_BOOTSTRAP_RACE_SKIP)}'
    if lane == 'web-extract-race':
        return 'python3 tests/system/race.py --part web-extract-sqlite --exclude-part memory'
    if lane == 'mcp-race':
        return ("go test -race -p 1 -timeout=15m ./internal/tool/mcp/... ./internal/plugin/mcpbridge/... -run '^Test(MCP|ToolUnknown|ArtifactQueryRecovery|TaskControlCancelTreeAndInvocationOutcomes)' -count=1\n"
                'python3 tests/system/race.py --part mcp-sqlite --exclude-part memory')
    if lane in PLUGIN_LIFECYCLE_LANES:
        index = PLUGIN_LIFECYCLE_LANES[lane]
        return ('make build\npython3 tests/system/entrypoint.py tests/system/verify_connected_apps_plugins.py '
                f'--mode-pair {index} --binary bin/steward --evidence evidence/{lane}/connected-apps/report.json\n'
                'exec python3 tests/system/entrypoint.py tests/system/verify_intelligent_ui.py '
                f'--managed-shard {index} --binary bin/steward --evidence evidence/{lane}/intelligent-ui/report.json')
    if lane == 'github-plugins':
        return ('make build\n'
                'make test-github-plugins-watcher\n'
                'make -j2 test-github-plugins-bundle test-github-plugins-sqlite '
                "GITHUB_BUNDLE_RACE_CPUS=1 GITHUB_SQLITE_RACE_ARGS='--exclude-part memory --exclude-part migration-catalog'\n"
                'python3 tests/system/runner.py --gate github-plugins --binary bin/steward --evidence evidence/e2e-github-plugins')
    if lane == 'artifact-plugins':
        delegated = shlex.quote('^(' + '|'.join(ARTIFACT_APP_TESTS) + ')$')
        return (f'make test-artifact-plugins-core ARTIFACT_APP_RACE_SKIP={delegated}\n'
                'STEWARD_TEST_ARTIFACT_APP_RACE=1 python3 tests/system/runner.py --gate artifact-plugins '
                '--binary bin/steward --evidence evidence/e2e-artifact-plugins')
    if lane in ARTIFACT_RACE_LANES:
        shard = ARTIFACT_RACE_LANES[lane]
        return (f'python3 tests/system/race.py --part artifact-sqlite --shard {shard} --exclude-part memory --exclude-part migration-catalog\n'
                f'exec python3 tests/system/race.py --part capabilities-sqlite --shard {shard} --exclude-part memory')
    if lane == 'coding-environment':
        return 'GOMAXPROCS=2 make test-coding-environment CODING_ENV_EVIDENCE=evidence/coding-environment'
    if lane == 'coding-development':
        return 'GOMAXPROCS=2 make test-coding-development CODING_DEVELOPMENT_EVIDENCE=evidence/coding-development'
    if lane == 'memory-context':
        return (f"make test-memory MEMORY_RACE_ARGS='--shard 3/{MEMORY_RACE_SHARDS}' "
                f'MEMORY_TOOL_RACE_SKIP={shlex.quote(MEMORY_TOOL_RACE_SKIP)} '
                f'MEMORY_WEB_RACE_SKIP={shlex.quote(MEMORY_WEB_RACE_SKIP)}')
    if lane == 'memory-race':
        return f'python3 tests/system/race.py --part memory --shard 2/{MEMORY_RACE_SHARDS}'
    if lane == 'capabilities-race':
        commands = ['make build', RACE,
                    "go test -race ./internal/observability/sqlite ./internal/rsi -run '^TestTrace(ManagedHistoryWithoutCatalog|ColdMissingCatalog|PartialActivationSchema)' -count=1"]
        commands.extend(f'python3 tests/system/verify_capabilities.py --binary bin/steward --scenario {scenario} --evidence evidence/{scenario}.json'
                        for scenario in CAPABILITIES)
        return '\n'.join(commands)
    raise ValueError('unknown CI lane: ' + lane)



def extended_product_command(lane):
    gates = [gate for group in EXTENDED_PRODUCT_GATES.values() for gate in group]
    if len(gates) != len(set(gates)) or set(gates) != set(REGISTRY):
        raise ValueError('extended CI must run every product gate exactly once')
    if lane.startswith('full-'):
        build = 'make build'
    else:
        preparation = channel_checks(lane) if lane in CHANNEL_LANES else command(lane)
        build = 'bash -eu -c ' + shlex.quote(preparation)
    selection = ' '.join('--gate ' + gate for gate in EXTENDED_PRODUCT_GATES[lane])
    runner = 'exec python3 tests/system/runner.py'
    if lane in ('channels-web-1', 'channels-web-2', 'channels-web-4', 'full-3'):
        runner = 'exec env GOMAXPROCS=2 python3 tests/system/runner.py'
        selection += ' --gate-jobs 2'
    return (f'{build}\n{runner} {selection} --split-product-gates '
            '--binary bin/steward --evidence evidence/e2e')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    action = parser.add_mutually_exclusive_group(required=True)
    action.add_argument('--plan', choices=('software', 'system', 'priority', 'standard'))
    action.add_argument('--lane')
    action.add_argument('--extended-product', choices=EXTENDED_PRODUCT_GATES)
    parser.add_argument('--print-command', action='store_true',
                        help='Print the selected lane command without running it')
    args = parser.parse_args()
    if args.print_command and args.plan:
        parser.error('--print-command requires --lane or --extended-product')
    gates = [gate for group in SYSTEM.values() for gate in group]
    if len(gates) != len(set(gates)) or set(gates) != set(CORE) - {'channels'}:
        parser.error('CI must run every core gate exactly once')
    if len(PLUGIN_LIFECYCLE_LANES) != MANAGED_SHARDS:
        parser.error('CI must have one lifecycle job per Connected Apps pair and managed UI shard')
    if args.plan:
        selected = schedule()[args.plan] if args.plan in ('priority', 'standard') else plan(args.plan)
        print(json.dumps(selected))
        return 0
    lane = args.extended_product or args.lane
    try:
        shell = extended_product_command(lane) if args.extended_product else command(lane)
    except ValueError as error:
        parser.error(str(error))
    if args.print_command:
        print(shell)
        return 0
    # Reuse the existing cancellation owner and source-stability evidence.
    os.execv(sys.executable, [sys.executable, 'tests/system/process_step.py',
        '--name', lane, '--phase', 'test', '--', 'bash', '-eu', '-c', shell])


if __name__ == '__main__':
    raise SystemExit(main())
