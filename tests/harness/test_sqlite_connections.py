"""SQLite transaction context managers leave the connection open."""

import ast
from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[1]


def unmanaged_connections(source):
    tree = ast.parse(source)
    sqlite_modules = set()
    contextlib_modules = set()
    connect_functions = set()
    closing_functions = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            for name in node.names:
                if name.name == 'sqlite3':
                    sqlite_modules.add(name.asname or name.name)
                if name.name == 'contextlib':
                    contextlib_modules.add(name.asname or name.name)
        elif isinstance(node, ast.ImportFrom) and node.level == 0:
            for name in node.names:
                if node.module == 'sqlite3' and name.name == 'connect':
                    connect_functions.add(name.asname or name.name)
                if node.module == 'contextlib' and name.name == 'closing':
                    closing_functions.add(name.asname or name.name)

    def matches(node, modules, functions, method):
        if isinstance(node, ast.Name):
            return node.id in functions
        return (isinstance(node, ast.Attribute) and node.attr == method
                and isinstance(node.value, ast.Name) and node.value.id in modules)

    calls = [node for node in ast.walk(tree) if isinstance(node, ast.Call)]
    scopes = [node.context_expr for node in ast.walk(tree) if isinstance(node, ast.withitem)]
    scopes.extend(node.value for node in ast.walk(tree) if isinstance(node, ast.Return))
    managed = {arg for expression in scopes if isinstance(expression, ast.Call)
               and matches(expression.func, contextlib_modules, closing_functions, 'closing')
               for arg in expression.args}
    return sorted(call.lineno for call in calls if call not in managed
                  and matches(call.func, sqlite_modules, connect_functions, 'connect'))


class SQLiteConnectionTests(unittest.TestCase):
    def test_system_and_harness_connections_are_closed(self):
        failures = []
        for directory in ('system', 'harness'):
            for path in sorted((ROOT / directory).rglob('*.py')):
                failures.extend(f'{path.relative_to(ROOT)}:{line}'
                                for line in unmanaged_connections(path.read_text(encoding='utf-8')))
        self.assertFalse(failures, 'Wrap sqlite3.connect(...) in contextlib.closing(...):\n'
                         + '\n'.join(failures))

    def test_transaction_context_alone_leaks_connection(self):
        source = '''
import sqlite3 as sql
from sqlite3 import connect as open_db
import contextlib as scope
from contextlib import closing as close_after
with sql.connect(path) as connection:
    connection.execute('SELECT 1')
with scope.closing(sql.connect(path)) as connection:
    with connection:
        connection.execute('SELECT 1')
with close_after(open_db(path)) as connection:
    pass
connection = open_db(path)
wrapper = close_after(open_db(path))
'''
        self.assertEqual(unmanaged_connections(source), [6, 13, 14])
