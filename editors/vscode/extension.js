// Suggestions and error underlines, both read from the voc program.
const vscode = require('vscode');
const { execFile } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const diagram = require('./erd');

const known = new Map(); // project folder to its last good entities

function program() {
  const chosen = vscode.workspace.getConfiguration('voc').get('path');
  if (chosen) return chosen;
  const installed = path.join(os.homedir(), 'go', 'bin', 'voc');
  return fs.existsSync(installed) ? installed : 'voc';
}

// The project is the folder that holds "entities" and "scenarios".
// A file kept anywhere else belongs to its own folder.
function project(file) {
  const folder = path.dirname(file);
  return ['entities', 'scenarios'].includes(path.basename(folder)) ? path.dirname(folder) : folder;
}

function run(args) {
  return new Promise((resolve) => {
    execFile(program(), args, { timeout: 5000 }, (error, stdout, stderr) =>
      resolve({ error, stdout, stderr }));
  });
}

async function entities(root) {
  const before = known.get(root) || [];
  const { error, stdout } = await run(['symbols', root]);
  if (error) return before;
  const now = JSON.parse(stdout);
  for (const entity of now) {
    // A half-typed sentence hides its names, so keep the ones seen before.
    const old = before.find((e) => e.name === entity.name);
    if (entity.broken && old) {
      const missing = old.members.filter((m) => !entity.members.some((n) => n.name === m.name));
      entity.members.push(...missing);
    }
  }
  known.set(root, now);
  return now;
}

const completion = {
  async provideCompletionItems(document, position) {
    const before = document.lineAt(position).text.slice(0, position.character);
    const found = before.match(/\bentity\.(?:([a-z0-9-]+)\.)?([a-z0-9-]*)$/);
    if (!found) return undefined;
    const [, owner, typed] = found;
    const range = new vscode.Range(position.translate(0, -typed.length), position);
    const item = (label, kind, detail) =>
      Object.assign(new vscode.CompletionItem(label, kind), { detail, range });
    const list = await entities(project(document.uri.fsPath));

    if (owner) {
      const entity = list.find((e) => e.name === owner || e.plural === owner);
      return (entity ? entity.members : []).map((m) => item(m.name,
        m.kind === 'link' ? vscode.CompletionItemKind.Reference : vscode.CompletionItemKind.Field,
        `${m.kind} of entity.${entity.name}`));
    }
    // "has many" and "its" name several records, so they take the plural.
    const plural = /\b(many|its)\s+entity\.[a-z0-9-]*$/.test(before);
    return list.map((e) => item(plural ? e.plural : e.name, vscode.CompletionItemKind.Class, 'entity'));
  },
};

// report turns the output of "voc check" into underlines.
async function report(document, problems) {
  if (document.languageId !== 'vof' || path.basename(document.uri.fsPath) === 'erd.vf') return;
  const root = project(document.uri.fsPath);
  const { error, stderr } = await run(['check', root]);
  if (error && error.code === 'ENOENT') {
    vscode.window.setStatusBarMessage('VOF: program not found, set "voc.path"', 8000);
    return;
  }

  const byFile = new Map();
  for (const text of stderr.split('\n')) {
    if (!text.trim()) continue;
    const warning = text.startsWith('warning: ');
    const message = warning ? text.slice('warning: '.length) : text;
    const found = message.match(/^(.*?\.vf)(?::(\d+))?(?::(\d+))?: (.*)$/);
    // A problem with no file of its own goes on the saved file.
    const [file, line, column, what] = found
      ? [path.resolve(found[1]), Number(found[2] || 1), Number(found[3] || 1), found[4]]
      : [document.uri.fsPath, 1, 1, message];
    const range = new vscode.Range(line - 1, column - 1, line - 1, 1000);
    const diagnostic = new vscode.Diagnostic(range, what, warning
      ? vscode.DiagnosticSeverity.Warning : vscode.DiagnosticSeverity.Error);
    diagnostic.source = 'voc';
    if (!byFile.has(file)) byFile.set(file, []);
    byFile.get(file).push(diagnostic);
  }

  // Clear the old underlines of this project only.
  problems.forEach((uri) => {
    if (uri.fsPath.startsWith(root + path.sep)) problems.delete(uri);
  });
  for (const [file, list] of byFile) problems.set(vscode.Uri.file(file), list);
}

function activate(context) {
  const problems = vscode.languages.createDiagnosticCollection('vof');
  const check = (document) => report(document, problems);
  context.subscriptions.push(
    problems,
    diagram.register(context, run, project),
    vscode.languages.registerCompletionItemProvider('vof', completion, '.'),
    vscode.workspace.onDidSaveTextDocument(check),
    vscode.workspace.onDidOpenTextDocument(check),
  );
  vscode.workspace.textDocuments.forEach(check);
}

module.exports = { activate };
