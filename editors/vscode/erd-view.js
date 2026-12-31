// The canvas inside the webview.
// Scroll to pan, pinch or Cmd+scroll to zoom, drag boxes to move them.
(() => {
  const host = acquireVsCodeApi();
  const NS = 'http://www.w3.org/2000/svg';
  const WIDTH = 270, HEAD = 34, ROW = 22;

  const style = document.createElement('style');
  style.textContent = `
    html, body { margin: 0; padding: 0; height: 100%; overflow: hidden;
      user-select: none; -webkit-user-select: none;
      background: var(--vscode-editor-background, #1e1e2e);
      color: var(--vscode-editor-foreground, #cdd6f4);
      font: 12px var(--vscode-editor-font-family, monospace); }
    svg { width: 100vw; height: 100vh; display: block; cursor: grab; touch-action: none; }
    .box { cursor: move; }
    .box rect.body { fill: var(--vscode-editorWidget-background, #252537);
      stroke: var(--vscode-editorWidget-border, #585b70); }
    .box.junction rect.body { stroke-dasharray: 5 4; }
    .title { font-weight: bold; font-size: 13px; fill: var(--vscode-textLink-foreground, #89b4fa); }
    text { fill: currentColor; }
    .dim { opacity: 0.6; }
    .key { fill: var(--vscode-charts-orange, #fab387); font-size: 10px; }
    .link { fill: none; stroke: var(--vscode-editorLineNumber-foreground, #7f849c); stroke-width: 1.5; }
    .hit { fill: none; stroke: transparent; stroke-width: 14; cursor: pointer; }
    .chosen .link { stroke: var(--vscode-textLink-foreground, #89b4fa); stroke-width: 3; }
    .about { position: fixed; left: 50%; bottom: 16px; transform: translateX(-50%); display: none;
      padding: 10px 16px; border-radius: 8px; font-size: 13px; line-height: 1.7; white-space: pre;
      background: var(--vscode-editorWidget-background, #252537);
      border: 1px solid var(--vscode-textLink-foreground, #89b4fa); }
    .card { font-size: 11px; fill: var(--vscode-charts-green, #a6e3a1); }
    .tools { position: fixed; right: 12px; top: 12px; display: flex; gap: 6px; }
    button { background: var(--vscode-button-secondaryBackground, #313244);
      color: var(--vscode-button-secondaryForeground, #cdd6f4);
      border: 0; border-radius: 4px; padding: 5px 10px; cursor: pointer; }
    .schemas { position: fixed; left: 12px; top: 12px; display: flex; gap: 6px; }
    .schemas button.on { background: var(--vscode-button-background, #89b4fa);
      color: var(--vscode-button-foreground, #1e1e2e); }
    .box.outside { opacity: 0.5; }
    .error { position: fixed; left: 12px; bottom: 12px; white-space: pre-wrap;
      color: var(--vscode-errorForeground, #f38ba8); }
  `;
  document.head.appendChild(style);

  const make = (tag, attrs = {}, parent, text) => {
    const el = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    if (text !== undefined) el.textContent = text;
    if (parent) parent.appendChild(el);
    return el;
  };
  const svg = make('svg', {}, document.body);
  const world = make('g', {}, svg);
  const tools = document.body.appendChild(Object.assign(document.createElement('div'), { className: 'tools' }));
  const problem = document.body.appendChild(Object.assign(document.createElement('div'), { className: 'error' }));

  const picker = document.body.appendChild(Object.assign(document.createElement('div'), { className: 'schemas' }));
  let schema = null; // the one on screen
  const about = document.body.appendChild(Object.assign(document.createElement('div'), { className: 'about' }));
  let chosen = null; // the link clicked

  let diagram = { tables: [], links: [] }; // what is on screen
  let all = { schemas: [], tables: [], links: [] };
  let places = {};
  let view = { x: 40, y: 40, scale: 1 };

  const height = (t) => HEAD + t.columns.length * ROW + 8;
  const table = (id) => diagram.tables.find((t) => t.id === id);

  // Boxes that point at nothing go left. The rest follow what they point at.
  function arrange() {
    const depth = {};
    const of = (id, seen) => {
      if (id in depth) return depth[id];
      if (seen.has(id)) return 0;
      seen.add(id);
      const targets = diagram.links.filter((l) => l.from === id && l.to !== id);
      depth[id] = targets.length ? 1 + Math.max(...targets.map((l) => of(l.to, seen))) : 0;
      seen.delete(id);
      return depth[id];
    };
    const bottom = [];
    const out = {};
    for (const t of diagram.tables) {
      const column = of(t.id, new Set());
      out[t.id] = { x: column * (WIDTH + 150), y: bottom[column] || 0 };
      bottom[column] = out[t.id].y + height(t) + 60;
    }
    return out;
  }

  // One schema's tables. A table they point to elsewhere shows faded.
  function only(name) {
    const tables = all.tables.filter((t) => t.schema === name);
    const links = all.links.filter((l) => tables.some((t) => t.id === l.from)).map((l) => {
      if (tables.some((t) => t.id === l.to)) return l;
      const target = all.tables.find((t) => t.id === l.to);
      const id = `${target.id}@${name}`;
      if (!tables.some((t) => t.id === id)) {
        tables.push({ id, title: `${target.title} (${target.schema})`, outside: true,
          columns: target.columns.filter((c) => c.key === 'PK') });
      }
      return { ...l, to: id };
    });
    return { tables, links };
  }

  function show(name) {
    schema = name;
    chosen = null;
    diagram = only(name);
    draw();
    fit();
    picker.replaceChildren();
    if (all.schemas.length < 2) return;
    for (const each of all.schemas) {
      const button = picker.appendChild(document.createElement('button'));
      button.textContent = each;
      button.className = each === name ? 'on' : '';
      button.addEventListener('click', () => show(each));
    }
  }

  const transform = () => world.setAttribute('transform', `translate(${view.x} ${view.y}) scale(${view.scale})`);

  function fit() {
    if (!diagram.tables.length) return;
    const xs = diagram.tables.map((t) => places[t.id].x);
    const ys = diagram.tables.map((t) => places[t.id].y);
    const left = Math.min(...xs) - 60, top = Math.min(...ys) - 60;
    const wide = Math.max(...xs) + WIDTH + 60 - left;
    const tall = Math.max(...diagram.tables.map((t) => places[t.id].y + height(t))) + 60 - top;
    const scale = Math.min(1.2, window.innerWidth / wide, window.innerHeight / tall);
    view = { scale, x: (window.innerWidth - wide * scale) / 2 - left * scale,
      y: (window.innerHeight - tall * scale) / 2 - top * scale };
    transform();
  }

  function zoom(factor, x = window.innerWidth / 2, y = window.innerHeight / 2) {
    const scale = Math.min(3, Math.max(0.15, view.scale * factor));
    view = { scale, x: x - (x - view.x) * (scale / view.scale), y: y - (y - view.y) * (scale / view.scale) };
    transform();
  }

  // Each end leaves the side of its box that faces the other one.
  function drawLink(parent, link) {
    const index = diagram.links.indexOf(link);
    const layer = make('g', { class: index === chosen ? 'chosen' : '' }, parent);
    const a = places[link.from], b = places[link.to];
    const from = table(link.from);
    const row = from.columns.findIndex((c) => c.key === 'FK' && c.name === link.label);
    const ay = a.y + HEAD + Math.max(row, 0) * ROW + 12;
    // Ends on one box are spread out, ordered by where they come from.
    const into = diagram.links.filter((l) => l.to === link.to)
      .sort((p, q) => places[p.from].y - places[q.from].y);
    const gap = Math.min(20, (height(table(link.to)) - 24) / Math.max(1, into.length - 1));
    const by = b.y + 16 + into.indexOf(link) * gap;
    let ax, bx, ad, bd;
    if (a.x > b.x + WIDTH) { ax = a.x; ad = -1; bx = b.x + WIDTH; bd = 1; }
    else if (b.x > a.x + WIDTH) { ax = a.x + WIDTH; ad = 1; bx = b.x; bd = -1; }
    else { ax = a.x + WIDTH; ad = 1; bx = b.x + WIDTH; bd = 1; }
    const bend = Math.max(60, Math.abs(bx - ax) / 2);
    const d = `M ${ax} ${ay} C ${ax + ad * bend} ${ay}, ${bx + bd * bend} ${by}, ${bx} ${by}`;
    make('path', { class: 'link', d }, layer);
    // A wider unseen line makes the thin one easy to click.
    make('path', { class: 'hit', d, 'data-link': index }, layer);
    const card = (x, y, side, text) => make('text', { class: 'card', x: x + side * 6, y: y - 5,
      'text-anchor': side > 0 ? 'start' : 'end' }, layer, text);
    card(ax, ay, ad, link.fromMany);
    card(bx, by, bd, link.toOne);
  }

  function draw() {
    world.replaceChildren();
    const links = make('g', {}, world);
    diagram.links.forEach((l) => drawLink(links, l));
    for (const t of diagram.tables) {
      const at = places[t.id];
      const box = make('g', { class: `box${t.junction ? ' junction' : ''}${t.outside ? ' outside' : ''}`,
        transform: `translate(${at.x} ${at.y})`, 'data-id': t.id }, world);
      make('rect', { class: 'body', width: WIDTH, height: height(t), rx: 8 }, box);
      make('text', { class: 'title', x: 12, y: 21 }, box, t.title);
      make('line', { x1: 0, x2: WIDTH, y1: HEAD - 3, y2: HEAD - 3, stroke: 'currentColor', opacity: 0.2 }, box);
      t.columns.forEach((c, i) => {
        const y = HEAD + i * ROW + 16;
        make('text', { class: 'key', x: 10, y }, box, c.key);
        const name = make('text', { x: 34, y }, box, c.name + (c.optional ? '?' : ''));
        const room = Math.max(6, Math.floor((WIDTH - 34 - 24 - c.name.length * 7.3) / 7));
        const kind = c.type.length > room ? c.type.slice(0, room - 1) + '…' : c.type;
        const type = make('text', { class: 'dim', x: WIDTH - 10, y, 'text-anchor': 'end' }, box, kind);
        make('title', {}, type, c.type);
        make('title', {}, name, `${c.name}: ${c.type}`);
      });
    }
    const link = diagram.links[chosen];
    about.textContent = link ? link.about.join('\n') : '';
    about.style.display = link ? 'block' : 'none';
    transform();
  }

  let drag = null;
  svg.addEventListener('pointerdown', (e) => {
    const box = e.target.closest('.box');
    const id = box && box.getAttribute('data-id');
    const link = e.target.getAttribute('data-link');
    drag = { id, link, x: e.clientX, y: e.clientY, moved: false };
    svg.setPointerCapture(e.pointerId);
  });
  svg.addEventListener('pointermove', (e) => {
    if (!drag) return;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    // A small wobble is still a click.
    if (!drag.moved && Math.abs(dx) + Math.abs(dy) < 4) return;
    drag.x = e.clientX; drag.y = e.clientY; drag.moved = true;
    if (drag.id) {
      places[drag.id] = { x: places[drag.id].x + dx / view.scale, y: places[drag.id].y + dy / view.scale };
      draw();
    } else {
      view.x += dx; view.y += dy;
      transform();
    }
  });
  const drop = () => {
    if (drag && drag.id && drag.moved) host.postMessage({ positions: places });
    // Clicking a line shows it. Clicking anywhere else clears it.
    if (drag && !drag.moved) {
      chosen = drag.link === null ? null : Number(drag.link);
      draw();
    }
    drag = null;
  };
  svg.addEventListener('pointerup', drop);
  svg.addEventListener('pointercancel', drop);
  svg.addEventListener('wheel', (e) => {
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) zoom(Math.exp(-e.deltaY * 0.01), e.clientX, e.clientY);
    else { view.x -= e.deltaX; view.y -= e.deltaY; transform(); }
  }, { passive: false });

  for (const [label, act] of [
    ['−', () => zoom(0.8)], ['+', () => zoom(1.25)], ['Fit', fit],
    ['Tidy', () => { Object.assign(places, arrange()); draw(); fit(); host.postMessage({ positions: places }); }],
  ]) {
    const button = tools.appendChild(document.createElement('button'));
    button.textContent = label;
    button.addEventListener('click', act);
  }

  window.addEventListener('message', ({ data }) => {
    if (data?.error) { problem.textContent = data.error; return; }
    if (!data?.diagram) return; // Not ours.
    problem.textContent = '';
    all = data.diagram;
    places = {};
    for (const name of all.schemas) {
      diagram = only(name);
      Object.assign(places, arrange());
      for (const t of diagram.tables) if (data.positions[t.id]) places[t.id] = data.positions[t.id];
    }
    // A redraw keeps your view. The first one fits the boxes.
    const next = all.schemas.includes(schema) ? schema : all.schemas[0];
    if (next !== schema) show(next);
    else { diagram = only(schema); chosen = null; draw(); }
  });
  host.postMessage({ ready: true });
})();
