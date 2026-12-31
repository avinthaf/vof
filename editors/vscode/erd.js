// Draws "erd.vf" as a canvas. The diagram comes from the entity files.
// The file itself only keeps where you put each box.
const vscode = require('vscode');
const crypto = require('crypto');
const path = require('path');

const header = [
  '# VOF diagram. Open it to zoom, pan and drag the boxes.',
  '# The tables come from your entity files. Only positions are kept here.',
];

function positions(text) {
  const out = {};
  for (const line of text.split('\n')) {
    const found = line.match(/^(\S+) at (-?\d+) (-?\d+)\s*$/);
    if (found) out[found[1]] = { x: Number(found[2]), y: Number(found[3]) };
  }
  return out;
}

function written(places) {
  const lines = Object.keys(places).sort()
    .map((id) => `${id} at ${Math.round(places[id].x)} ${Math.round(places[id].y)}`);
  return [...header, '', ...lines, ''].join('\n');
}

function page(webview, extensionUri) {
  const script = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'erd-view.js'));
  const nonce = crypto.randomBytes(16).toString('hex');
  return `<!doctype html>
<html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy"
  content="default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}';">
</head><body><script nonce="${nonce}" src="${script}"></script></body></html>`;
}

function register(context, run, project) {
  const provider = {
    async resolveCustomTextEditor(document, panel) {
      const root = project(document.uri.fsPath);
      panel.webview.options = { enableScripts: true };

      const send = async () => {
        const { error, stdout, stderr } = await run(['erd', root]);
        panel.webview.postMessage(error
          ? { error: stderr || error.message }
          : { diagram: JSON.parse(stdout), positions: positions(document.getText()) });
      };

      const listeners = [
        panel.webview.onDidReceiveMessage(async (message) => {
          if (message.ready) return send();
          if (!message.positions) return;
          const edit = new vscode.WorkspaceEdit();
          edit.replace(document.uri, new vscode.Range(0, 0, document.lineCount, 0),
            written(message.positions));
          await vscode.workspace.applyEdit(edit);
        }),
        // Saving a spec file redraws the diagram.
        vscode.workspace.onDidSaveTextDocument((saved) => {
          if (/\.(entity|scenario)\.vf$/.test(saved.uri.fsPath) && saved.uri.fsPath.startsWith(root + path.sep)) send();
        }),
      ];
      panel.onDidDispose(() => listeners.forEach((l) => l.dispose()));
      panel.webview.html = page(panel.webview, context.extensionUri);
    },
  };
  return vscode.window.registerCustomEditorProvider('vof.erd', provider,
    { webviewOptions: { retainContextWhenHidden: true } });
}

module.exports = { register };
