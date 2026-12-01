#!/usr/bin/env python3
"""Deterministic application regressions; no model evaluation or release grading."""
import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import nullcontext
import errno
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import signal
import subprocess
import sys
import threading
import time

ROOT = Path(__file__).resolve().parents[2]

CORE = ('startup', 'main', 'tasks', 'children', 'tools', 'artifacts', 'code-recovery',
        'local-provider', 'account', 'model-menu-plugins', 'feishu-plugins', 'capability-form-plugins', 'channels', 'intelligent-ui', 'ui-interactions')
GATE_NAMES = (
    'capability-form-plugins',
    'feishu-plugins',
    'model-menu-plugins',
    'ui-interactions',
    'intelligent-ui',
    'foundation',
    'account',
    'artifacts',
    'automation',
    'capabilities',
    'capacity',
    'channels',
    'children',
    'code-recovery',
    'codemode',
    'computer',
    'computer-use',
    'computer-plugins',
    'web-plugins',
    'mcp-plugins',
    'connected-apps-plugins',
    'tool-discovery-plugins',
    'github-plugins',
    'artifact-plugins',
    'delivery',
    'local-provider',
    'main',
    'memory-maintenance',
    'operations',
    'recall',
    'scheduling',
    'spend',
    'startup',
    'task-control',
    'tasks',
    'terminal-input',
    'tools',
    'tui',
)
REGISTRY = {name: 'verify_' + name.replace('-', '_') + '.py' for name in GATE_NAMES}
REGISTRY['foundation'] = 'verify.py'
EXTENDED_GATE_ARGS = {'channels': ('--group', 'transport'),
                      'connected-apps-plugins': ('--bootstrap-only',),
                      'intelligent-ui': ('--visual-only',)}

JOURNEYS = {
    'first-reply': ('startup',),
    'delegated-work': ('main', 'tasks', 'children', 'artifacts'),
    'approved-effects': ('tools', 'codemode', 'code-recovery'),
    'coding-handoff': ('capabilities',),
    'model-recovery': ('model-menu-plugins',),
    'forget': ('memory-maintenance', 'recall'),
}


def source_state():
    source = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT).strip().decode()
    diff = subprocess.check_output(['git', 'diff', 'HEAD', '--binary'], cwd=ROOT)
    untracked = subprocess.check_output(['git', 'ls-files', '--others', '--exclude-standard', '-z'], cwd=ROOT).decode().split('\0')
    digest = hashlib.sha256(diff)
    for name in sorted(n for n in untracked if n):
        path = ROOT / name
        digest.update(name.encode() + b'\0')
        if path.is_symlink():
            digest.update(b'link\0' + os.fsencode(os.readlink(path)) + b'\0')
        else:
            digest.update(b'executable\0' if path.stat().st_mode & 0o111 else b'file\0')
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    return dict(source_sha=source, source_dirty=bool(diff or any(untracked)), source_diff_sha256=digest.hexdigest())


def runner_hardware():
    info = dict(logical_cpus=os.cpu_count(), affinity_cpus=None, cpu_model=platform.processor() or None)
    try:
        if hasattr(os, 'sched_getaffinity'):
            info['affinity_cpus'] = len(os.sched_getaffinity(0))
        if sys.platform == 'linux':
            for line in Path('/proc/cpuinfo').read_text().splitlines():
                key, separator, value = line.partition(':')
                if separator and key.strip() == 'model name':
                    info['cpu_model'] = value.strip()
                    break
        elif sys.platform == 'darwin':
            info['cpu_model'] = subprocess.check_output(['sysctl', '-n', 'machdep.cpu.brand_string'], text=True).strip()
    except (OSError, subprocess.CalledProcessError) as error:
        info['unavailable'] = type(error).__name__
    return info


def cpu_budget(*, ceiling=4):
    limits = [ceiling, os.cpu_count() or 1]
    if hasattr(os, 'sched_getaffinity'):
        limits.append(len(os.sched_getaffinity(0)))
    if os.environ.get('GOMAXPROCS'):
        limits.append(int(os.environ['GOMAXPROCS']))
    if min(limits) < 1:
        raise ValueError('invalid CPU budget')
    return min(limits)


def group_alive(pgid):
    """Ignore exited zombies; they own no running work or listening sockets."""
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        # Darwin can return EPERM as an orphaned group disappears. Confirm
        # absence/zombie state with ps; an unreadable process table still fails
        # closed in run_command. Other platforms retain their strict error.
        if sys.platform != 'darwin':
            raise
    rows = subprocess.check_output(['ps', '-axo', 'pgid=,stat='], text=True)
    if not rows.strip():
        raise OSError(errno.EIO, 'process table is empty')
    return any(int(parts[0]) == pgid and not parts[1].startswith('Z')
               for row in rows.splitlines() if len(parts := row.split()) == 2)


def signal_group(pgid, sig):
    try:
        os.killpg(pgid, sig)
    except ProcessLookupError:
        pass
    except PermissionError:
        if sys.platform != 'darwin' or group_alive(pgid):
            raise


def run_command(args, env, output, stopped, metrics=None, *, stderr_path=None):
    """Reap owned groups on interruption; Python harnesses unwind cleanup."""
    metrics = metrics if metrics is not None else {}
    metrics.update(cpu_seconds=None, cancel_cleanup_seconds=None)
    if stopped.is_set():
        return 130
    interrupted = None
    with output.open("a") as log, (stderr_path.open("a") if stderr_path else nullcontext(subprocess.STDOUT)) as diagnostics:
        with subprocess.Popen(args, cwd=ROOT, env=env, stdout=log,
                              stderr=diagnostics, start_new_session=True) as child:
            try:
                while True:
                    pid, status, usage = os.wait4(child.pid, os.WNOHANG)
                    if pid:
                        child.returncode = os.waitstatus_to_exitcode(status)
                        metrics['cpu_seconds'] = usage.ru_utime + usage.ru_stime
                        break
                    if stopped.is_set() and interrupted is None:
                        interrupted = time.monotonic()
                        signal_group(child.pid, signal.SIGTERM)
                    # Leave time to drain and retain evidence before Actions'
                    # 7.5-second SIGINT grace expires at the entry process.
                    if interrupted is not None and time.monotonic() - interrupted > 5:
                        signal_group(child.pid, signal.SIGKILL)
                    time.sleep(.05)
            finally:
                # The group leader can exit before an uncooperative child.
                # Waiting only for the leader used to leave that child alive.
                signal_group(child.pid, signal.SIGKILL)
                deadline = time.monotonic() + 2
                try:
                    while group_alive(child.pid) and time.monotonic() < deadline:
                        time.sleep(.02)
                    metrics['owned_group_drained'] = not group_alive(child.pid)
                except (OSError, subprocess.CalledProcessError):
                    metrics['owned_group_drained'] = False
                if interrupted is not None:
                    metrics['cancel_cleanup_seconds'] = time.monotonic() - interrupted
            if not metrics['owned_group_drained']:
                return 125
            return child.returncode if interrupted is None else 130



def parse_shard(spec):
    if spec is None:
        return None
    if not isinstance(spec, str) or not re.fullmatch(r'[1-9][0-9]*/[1-9][0-9]*', spec):
        raise ValueError('invalid shard specification: ' + repr(spec))
    index, total = (int(part) for part in spec.split('/', 1))
    if index > total:
        raise ValueError('shard index out of range: ' + spec)
    return index, total


def parse_gate_group(spec):
    count, delimiter, names = spec.partition(':')
    if not delimiter or count not in ('1', '2', '3', '4') or not names:
        raise argparse.ArgumentTypeError('expected CPUS:GATE[,GATE...]')
    return int(count), names.split(',')


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--suite', choices=('core', 'full'), default='core')
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument('--gate', action='append')
    selection.add_argument('--journey', choices=JOURNEYS, help='run the gates for a documented user journey')
    selection.add_argument('--parallel-group', action='append', type=parse_gate_group,
                           help='Run CPUS:GATE[,GATE...] in one independent fixture group')
    parser.add_argument('--shard', help='Optional K/N shard (1-indexed) for the full suite')
    parser.add_argument('--split-product-gates', action='store_true',
                        help='Use the cases assigned to the product matrix')
    parser.add_argument('--repeat', type=int, choices=range(1, 6), default=1)
    parser.add_argument('--list', action='store_true')
    parser.add_argument('--binary', type=Path, default=Path('bin/steward'))
    parser.add_argument('--evidence', type=Path, default=Path('evidence/e2e'))
    args = parser.parse_args(argv)
    if args.split_product_gates and not (args.gate or args.parallel_group or (args.suite == 'full' and args.shard)):
        parser.error('--split-product-gates requires explicit gates or a full-suite shard')
    if args.journey:
        names = JOURNEYS[args.journey]
    elif args.parallel_group:
        names = [name for _, group in args.parallel_group for name in group]
    else:
        names = args.gate or (CORE if args.suite == 'core' else tuple(REGISTRY))
    if args.shard is not None:
        if args.suite != 'full' or args.gate or args.journey or args.parallel_group:
            parser.error('--shard requires the full suite without explicit gates or a journey')
        try:
            index, total = parse_shard(args.shard)
        except ValueError as error:
            parser.error(str(error))
        if total > len(names):
            parser.error('cannot create more shards than gates')
        names = names[index - 1::total]
    if not names or len(names) != len(set(names)) or set(names) - REGISTRY.keys():
        parser.error('select distinct registered gates')
    if args.list:
        print(json.dumps([dict(name=n, script=REGISTRY[n], repetitions=args.repeat) for n in names], indent=2))
        return 0
    binary, evidence = args.binary.resolve(), args.evidence.resolve()
    if not binary.is_file():
        parser.error('binary missing; run make build')
    if evidence.exists() and any(evidence.iterdir()):
        parser.error('choose a fresh evidence directory to retain prior results')
    evidence.mkdir(parents=True, exist_ok=True)
    before = source_state()
    binary_hash = hashlib.sha256(binary.read_bytes()).hexdigest()
    stopped = threading.Event()
    handlers = {sig: signal.signal(sig, lambda *_: stopped.set()) for sig in (signal.SIGINT, signal.SIGTERM)}
    started = time.monotonic()
    groups = args.parallel_group or [(None, names)]
    if args.parallel_group and sum(cpus for cpus, _ in groups) > cpu_budget():
        groups = [(None, names)]

    def run_group(group):
        cpus, gates = group
        directory = evidence if len(groups) == 1 else evidence / gates[0]
        (directory / 'logs').mkdir(parents=True, exist_ok=True)
        env = os.environ.copy()
        if cpus is not None:
            env['GOMAXPROCS'] = str(cpus)
        rows = []
        for name in gates:
            for attempt in range(1, args.repeat + 1):
                if stopped.is_set():
                    break
                output = directory / 'logs' / f'{name}-{attempt}.log'
                report = directory / f'{name}-{attempt}.json'
                command = [sys.executable, str(ROOT / 'tests/system/entrypoint.py'),
                           str(ROOT / 'tests/system' / REGISTRY[name]),
                           '--binary', str(binary), '--evidence', str(report)]
                if args.split_product_gates:
                    command.extend(EXTENDED_GATE_ARGS.get(name, ()))
                metrics = {}
                tick = time.monotonic()
                try:
                    code = run_command(command, env, output, stopped, metrics)
                except OSError as error:
                    output.write_text(str(error) + '\n')
                    code = 127
                # A successful launcher must have produced this run's report.
                if code == 0 and not report.is_file():
                    code = 125
                rows.append(dict(gate=name, attempt=attempt, returncode=code,
                                 elapsed_seconds=time.monotonic()-tick, log=str(output), **metrics))
                print(f'{name} {attempt}/{args.repeat}: exit {code}', flush=True)
                if code:
                    if output.exists(): print(output.read_text()[-8000:], file=sys.stderr)
                    stopped.set()
                    break
            if stopped.is_set(): break
        return rows

    try:
        if len(groups) == 1:
            rows = run_group(groups[0])
        else:
            with ThreadPoolExecutor(max_workers=len(groups)) as pool:
                rows = [row for results in pool.map(run_group, groups) for row in results]
    finally:
        for sig, handler in handlers.items(): signal.signal(sig, handler)
    stable = before == source_state() and binary_hash == hashlib.sha256(binary.read_bytes()).hexdigest()
    passed = (not stopped.is_set() and stable and len(rows) == len(names) * args.repeat
              and all(r['returncode'] == 0 for r in rows))
    result = dict(version=1, selected=names, repetitions=args.repeat, results=rows,
                  source=before, source_stable=stable, binary_sha256=binary_hash,
                  elapsed_seconds=time.monotonic()-started, passed=passed,
                  scope='deterministic software regression; no Agent quality score')
    (evidence / 'summary.json').write_text(json.dumps(result, indent=2) + '\n')
    return 0 if passed else 1

if __name__ == '__main__':
    raise SystemExit(main())
