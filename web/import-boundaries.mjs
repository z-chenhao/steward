import {join,relative,sep} from 'node:path';
import {API} from 'typescript/unstable/sync';

export function assertAcyclicImports(root) {
  const config = join(root, 'tsconfig.json');
  const api = new API({cwd: root});
  try {
    const snapshot = api.updateSnapshot({openProjects: [config]});
    try {
      const project = snapshot.getProject(config);
      if (!project) throw Error('Could not load the Web TypeScript project for import validation.');
      const {program, checker} = project;
      const files = program.getSourceFileNames().filter(file => relative(root, file).startsWith('src' + sep));
      const projectFiles = new Set(files);
      const dependencies = new Map();
      for (const file of files) {
        const source = program.getSourceFile(file);
        const targets = new Set();
        if (source.imports.length) {
          for (const symbol of checker.getSymbolAtLocation(source.imports)) {
            for (const declaration of symbol?.declarations ?? []) {
              const target = declaration.resolve()?.getSourceFile().fileName;
              if (projectFiles.has(target)) targets.add(target);
            }
          }
        }
        dependencies.set(file, targets);
      }
      const complete = new Set();
      const path = [];
      function visit(file) {
        if (complete.has(file)) return;
        const cycleStart = path.indexOf(file);
        if (cycleStart !== -1) {
          const cycle = [...path.slice(cycleStart), file].map(item => relative(root, item)).join(' → ');
          throw Error(`Circular Web import\n${cycle}\nMove shared types or data to the module that owns their contract.`);
        }
        path.push(file);
        for (const target of dependencies.get(file)) visit(target);
        path.pop();
        complete.add(file);
      }
      for (const file of files) visit(file);
    } finally {
      snapshot.dispose();
    }
  } finally {
    api.close();
  }
}
