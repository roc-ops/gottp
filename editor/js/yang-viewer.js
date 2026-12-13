/**
 * The YANG viewer (#870): a read-only view of a YANG module, with a Tree
 * tab (the module's RFC 8340 tree, as `gottp yang tree` and `pyang -f tree`
 * show it: collapsible, each node's details, a search) and a Source tab
 * (the module's text, highlighted, a node's statement scrolled to).
 *
 * The tree is the engine's (wasmBridge.yangTree); nothing here reads YANG
 * but the highlighter. A node a template's group binds (yang=) is marked
 * and links to that group (Template links).
 *
 * Module text and names come from files a person loads, so everything is
 * shown with DOM APIs (textContent), never as HTML.
 *
 * Runs in the browser (as window.YANGViewer) and under Node's test runner.
 */
(function (root) {
    'use strict';

    /**
     * nodeText is a node's tree line as RFC 8340 writes it, in parts:
     * flags ("+--rw", "x--ro", "+--:(case)" has none), name (with "?",
     * "*", "!", or "(choice)"), type, keys ("[name proto]") and features
     * ("{f}?").
     */
    function nodeText(n) {
        const status = n.status === 'deprecated' ? 'x' : n.status === 'obsolete' ? 'o' : '+';
        let name = n.prefix ? `${n.prefix}:${n.name}` : n.name;
        let flags = `${status}--${n.config || ''}`;
        switch (n.kind) {
            case 'list':
                name += '*';
                break;
            case 'container':
                if (n.presence) {
                    name += '!';
                }
                break;
            case 'choice':
                name = `(${name})${n.mandatory ? '' : '?'}`;
                break;
            case 'case':
                flags = `${status}--:`;
                name = `(${name})`;
                break;
            case 'leaf-list':
                name += '*';
                break;
            case 'leaf':
            case 'anydata':
            case 'anyxml':
                if (!n.key && !n.mandatory) {
                    name += '?';
                }
                break;
        }
        return {
            flags,
            name,
            type: n.type || '',
            keys: n.kind === 'list' ? `[${(n.keys || []).join(' ')}]` : '',
            features: n.if_features && n.if_features.length ? `{${n.if_features.join(',')}}?` : '',
        };
    }

    /**
     * sections are the tree's parts, in RFC 8340's order: the module's
     * data nodes, each augment of another module's nodes, its rpcs and its
     * notifications. Each is {title, nodes}.
     */
    function sections(tree) {
        const out = [];
        if (!tree) {
            return out;
        }
        const head = `${tree.keyword}: ${tree.module}${tree.belongs_to ? ` (belongs-to ${tree.belongs_to})` : ''}`;
        out.push({ title: head, nodes: tree.data || [] });
        for (const a of tree.augments || []) {
            out.push({ title: `augment ${a.target}:`, nodes: a.nodes || [] });
        }
        if (tree.rpcs && tree.rpcs.length) {
            out.push({ title: 'rpcs:', nodes: tree.rpcs });
        }
        if (tree.notifications && tree.notifications.length) {
            out.push({ title: 'notifications:', nodes: tree.notifications });
        }
        return out;
    }

    /**
     * rows flattens the tree: one row per node, {id, depth, node, parent
     * (the parent row's id, or null), section (its index)}, in tree order.
     */
    function rows(tree) {
        const out = [];
        sections(tree).forEach((sec, si) => {
            const walk = (nodes, depth, parent) => {
                for (const n of nodes || []) {
                    const id = out.length;
                    out.push({ id, depth, node: n, parent, section: si });
                    walk(n.children, depth + 1, id);
                }
            };
            walk(sec.nodes, 0, null);
        });
        return out;
    }

    /**
     * search returns the rows a query keeps: {match, shown}, sets of row
     * ids. A row matches when its name, type or binding holds the query
     * (case-insensitive); a matching row's ancestors are shown with it.
     * An empty query keeps every row and matches none.
     */
    function search(all, query) {
        const q = String(query || '').trim().toLowerCase();
        const match = new Set();
        const shown = new Set();
        if (!q) {
            all.forEach(r => shown.add(r.id));
            return { match, shown };
        }
        for (const r of all) {
            const n = r.node;
            const hay = [n.name, n.prefix ? `${n.prefix}:${n.name}` : '', n.type || '', n.binding || ''].join('\n').toLowerCase();
            if (!hay.includes(q)) {
                continue;
            }
            match.add(r.id);
            for (let id = r.id; id !== null && !shown.has(id); id = all[id].parent) {
                shown.add(id);
            }
        }
        return { match, shown };
    }

    /**
     * details lists a node's properties to show: [label, value] pairs, the
     * value text (a list joined), only those the node has. inNotification
     * says the node is inside a notification: its config flag (rw, when an
     * augment put the notification under configuration, as pyang prints
     * it) then says nothing about configuration.
     */
    function details(n, inNotification) {
        const out = [];
        const add = (label, v) => {
            if (v === undefined || v === null || v === '' || v === false || (Array.isArray(v) && v.length === 0)) {
                return;
            }
            out.push([label, Array.isArray(v) ? v.join('\n') : v === true ? 'yes' : String(v)]);
        };
        add('Kind', n.kind);
        add('Status', n.status);
        if (inNotification && n.kind !== 'notification') {
            add('Config', n.config ? `notification content (${n.config})` : 'notification content');
        } else {
            add('Config', { rw: 'configuration (rw)', ro: 'state (ro)', '-w': 'input (-w)', '-x': 'rpc or action (-x)', '-n': 'notification (-n)' }[n.config] || n.config);
        }
        add('Type', n.type);
        add('Keys', n.keys && n.keys.join(' '));
        add('List key', n.key);
        add('Mandatory', n.mandatory);
        add('Presence', n.presence);
        add('If-feature', n.if_features);
        add('Range', n.range);
        add('Length', n.length);
        add('Pattern', n.patterns);
        add('Pattern (invert-match: must not match)', n.invert_match_patterns);
        add('Enum', n.enums);
        add('Bits', n.bits);
        add('Min elements', n.min_elements);
        add('Max elements', n.max_elements);
        add('Ordered by', n.ordered_by);
        add('Unique', n.unique);
        add('When', n.when);
        add('Inherited when', n.inherited_when);
        add('Must', n.must);
        add('Default', n.default);
        add('Units', n.units);
        add('yang= path', n.binding);
        add('Defined at', n.line ? `${n.file || ''}${n.file ? ' ' : ''}line ${n.line}` : '');
        add('Description', n.description);
        return out;
    }

    /**
     * templateLinks finds a template's groups bound to a YANG path:
     * Map of yang= value (as written) → [{line (1-based, the line the
     * <group tag starts on), name}], one entry per group. A tag may span
     * lines.
     */
    function templateLinks(text) {
        const links = new Map();
        const s = String(text || '');
        const attr = (attrs, name) => {
            const m = new RegExp(`(?:^|\\s)${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)')`).exec(attrs);
            return m ? (m[1] !== undefined ? m[1] : m[2]) : null;
        };
        const re = /<group\b([^>]*)>?/g;
        let m;
        while ((m = re.exec(s))) {
            const path = attr(m[1], 'yang');
            if (path === null) {
                continue;
            }
            const name = attr(m[1], 'name') || '';
            let line = 1;
            for (let k = s.indexOf('\n'); k !== -1 && k < m.index; k = s.indexOf('\n', k + 1)) {
                line++;
            }
            if (!links.has(path)) {
                links.set(path, []);
            }
            links.get(path).push({ line, name });
        }
        return links;
    }

    /**
     * schemaOf builds, from a tree's nodes, the schema a yang= path
     * resolves in: module name → its root, each schema node {name, choice
     * (a choice or case), binding, dir: Map name → schema node}. Nodes an
     * augment adds hang under their target, found by binding.
     */
    function schemaOf(tree) {
        const mods = new Map();
        const byBinding = new Map();
        const nodeFor = (binding) => {
            if (byBinding.has(binding)) {
                return byBinding.get(binding);
            }
            const colon = binding.indexOf(':');
            const mod = binding.slice(0, colon);
            const slash = binding.lastIndexOf('/');
            let parent;
            if (slash < 0) {
                if (!mods.has(mod)) {
                    mods.set(mod, { name: mod, choice: false, binding: '', dir: new Map() });
                }
                parent = mods.get(mod);
            } else {
                parent = nodeFor(binding.slice(0, slash));
            }
            const name = binding.slice((slash < 0 ? colon : slash) + 1);
            let sn = parent.dir.get(name);
            if (!sn) {
                sn = { name, choice: false, binding, dir: new Map() };
                parent.dir.set(name, sn);
            }
            byBinding.set(binding, sn);
            return sn;
        };
        const all = rows(tree);
        const at = new Map(); // row id → its schema node
        for (const r of all) {
            const n = r.node;
            const choice = n.kind === 'choice' || n.kind === 'case';
            const parent = r.parent !== null ? at.get(r.parent) : undefined;
            if (n.binding && parent && !byBinding.has(n.binding)) {
                // Under its row's parent, which may be a choice or case.
                const sn = { name: n.name, choice: false, binding: n.binding, dir: new Map() };
                parent.dir.set(n.name, sn);
                byBinding.set(n.binding, sn);
                at.set(r.id, sn);
            } else if (n.binding) {
                at.set(r.id, nodeFor(n.binding));
            } else if (choice && parent) {
                let sn = parent.dir.get(n.name);
                if (!sn) {
                    sn = { name: n.name, choice: true, binding: '', dir: new Map() };
                    parent.dir.set(n.name, sn);
                }
                at.set(r.id, sn);
            }
        }
        return mods;
    }

    // lookupData finds the data node name under sn, through its choices
    // and cases, as internal/yang's lookupChild does.
    function lookupData(sn, name) {
        const d = sn.dir.get(name);
        if (d && !d.choice) {
            return d;
        }
        for (const c of sn.dir.values()) {
            if (c.choice) {
                const f = lookupData(c, name);
                if (f) {
                    return f;
                }
            }
        }
        return null;
    }

    // resolveIn resolves path's steps from root as internal/yang's
    // resolvePath does: a step names a data node, or else a choice or case;
    // the path must end on a data node.
    function resolveIn(root, path) {
        let cur = root;
        for (let part of path.replace(/^\/+|\/+$/g, '').split('/')) {
            part = part.trim();
            if (!part) {
                continue;
            }
            let c = lookupData(cur, part);
            if (!c) {
                const d = cur.dir.get(part);
                c = d && d.choice ? d : null;
            }
            if (!c) {
                return null;
            }
            cur = c;
        }
        return cur === root || cur.choice ? null : cur;
    }

    /**
     * bindLinks resolves templateLinks' yang= paths against tree as
     * FindSchemaByPath does: "<module or prefix>:<path>" with the path's
     * dots as slashes, a trailing * and per-step prefixes dropped; a path
     * with no colon resolves only when it does in exactly one module.
     * Returns Map of node binding → [{line, name}]; a path that resolves
     * nowhere (or in several modules) binds nothing.
     */
    function bindLinks(tree, links) {
        const out = new Map();
        if (!links || !tree) {
            return out;
        }
        const mods = schemaOf(tree);
        const prefixes = tree.prefixes || {};
        for (const [raw, ls] of links) {
            let hit = null;
            const idx = raw.indexOf(':');
            if (idx > 0) {
                const head = raw.slice(0, idx);
                const mod = mods.has(head) ? head : Object.prototype.hasOwnProperty.call(prefixes, head) ? prefixes[head] : null;
                const root = mod && mods.get(mod);
                if (root) {
                    const norm = raw.slice(idx + 1).trim().replace(/\*$/, '').replace(/\./g, '/').split('/')
                        .map(p => p.trim()).filter(Boolean)
                        .map(p => { const c = p.indexOf(':'); return c > 0 ? p.slice(c + 1).trim() : p; })
                        .join('/');
                    hit = resolveIn(root, norm);
                }
            } else {
                const found = [];
                for (const root of mods.values()) {
                    const f = resolveIn(root, raw);
                    if (f) {
                        found.push(f);
                    }
                }
                hit = found.length === 1 ? found[0] : null;
            }
            if (hit && hit.binding) {
                if (!out.has(hit.binding)) {
                    out.set(hit.binding, []);
                }
                out.get(hit.binding).push(...ls);
            }
        }
        for (const ls of out.values()) {
            ls.sort((a, b) => a.line - b.line);
        }
        return out;
    }

    // The YANG statement keywords the highlighter marks (RFC 7950 section 14).
    const KEYWORDS = new Set(('action anydata anyxml argument augment base belongs-to bit case choice config contact container ' +
        'default description deviate deviation enum error-app-tag error-message extension feature fraction-digits grouping ' +
        'identity if-feature import include input key leaf leaf-list length list mandatory max-elements min-elements modifier ' +
        'module must namespace notification ordered-by organization output path pattern position prefix presence range ' +
        'reference refine require-instance revision revision-date rpc status submodule type typedef unique units uses value ' +
        'when yang-version yin-element').split(' '));

    /**
     * highlight splits YANG text into lines of tokens, [{cls, text}]: cls
     * is "kw" (a statement keyword), "str" (a quoted string), "cmt" (a
     * comment) or "" (anything else). The tokens of a line join to the
     * line's text.
     */
    function highlight(text) {
        const s = String(text || '');
        const lines = [[]];
        const push = (cls, t) => {
            const parts = t.split('\n');
            parts.forEach((p, i) => {
                if (i > 0) {
                    lines.push([]);
                }
                if (p) {
                    const line = lines[lines.length - 1];
                    const last = line[line.length - 1];
                    if (last && last.cls === cls) {
                        last.text += p;
                    } else {
                        line.push({ cls, text: p });
                    }
                }
            });
        };
        let i = 0;
        let stmtStart = true; // the next word starts a statement
        while (i < s.length) {
            const c = s[i];
            if (c === '/' && s[i + 1] === '/') {
                let j = s.indexOf('\n', i);
                j = j < 0 ? s.length : j;
                push('cmt', s.slice(i, j));
                i = j;
            } else if (c === '/' && s[i + 1] === '*') {
                let j = s.indexOf('*/', i + 2);
                j = j < 0 ? s.length : j + 2;
                push('cmt', s.slice(i, j));
                i = j;
            } else if (c === '"' || c === "'") {
                let j = i + 1;
                while (j < s.length && s[j] !== c) {
                    j += c === '"' && s[j] === '\\' ? 2 : 1;
                }
                j = Math.min(j + 1, s.length);
                push('str', s.slice(i, j));
                stmtStart = false;
                i = j;
            } else if (c === '{' || c === '}' || c === ';') {
                push('', c);
                stmtStart = true;
                i++;
            } else if (/\s/.test(c)) {
                let j = i;
                while (j < s.length && /\s/.test(s[j])) {
                    j++;
                }
                push('', s.slice(i, j));
                i = j;
            } else {
                let j = i;
                while (j < s.length && !/[\s{};"']/.test(s[j]) && !(s[j] === '/' && (s[j + 1] === '/' || s[j + 1] === '*'))) {
                    j++;
                }
                j = Math.max(j, i + 1);
                const word = s.slice(i, j);
                // A keyword starts a statement; an extension (prefix:name) too.
                push(stmtStart && (KEYWORDS.has(word) || /^[A-Za-z_][\w.-]*:[A-Za-z_][\w.-]*$/.test(word)) ? 'kw' : '', word);
                stmtStart = false;
                i = j;
            }
        }
        return lines;
    }

    /**
     * render draws the viewer into container. opts: {tree, text (the tree
     * as text), sources (module or submodule name → its text, the main
     * one's at least), links (templateLinks of the open template, or
     * null), onLink(link) (go to a bound group)}. Returns {select(id),
     * search(q), showTab(name)} for tests and callers.
     */
    function render(container, opts) {
        const doc = container.ownerDocument;
        const el = (tag, cls, text) => {
            const e = doc.createElement(tag);
            if (cls) {
                e.className = cls;
            }
            if (text !== undefined) {
                e.textContent = text;
            }
            return e;
        };
        const tree = opts.tree;
        const all = rows(tree);
        const links = opts.links ? bindLinks(tree, opts.links) : null;
        // inNote: the rows inside a notification.
        const inNote = new Set();
        for (const r of all) {
            if (r.parent !== null && (inNote.has(r.parent) || all[r.parent].node.kind === 'notification')) {
                inNote.add(r.id);
            }
        }
        const sources = opts.sources || {};
        const collapsed = new Set();
        let selected = null;
        let shownFile = null;

        const tabs = el('div', 'yv-tabs');
        tabs.setAttribute('role', 'tablist');
        const tabTree = el('button', 'yv-tab', 'Tree');
        const tabSource = el('button', 'yv-tab', 'Source');
        const tabText = el('button', 'yv-tab', 'Text');
        tabText.title = 'The tree as `gottp yang tree` and `pyang -f tree` print it';
        [tabTree, tabSource, tabText].forEach(b => {
            b.type = 'button';
            b.setAttribute('role', 'tab');
            tabs.append(b);
        });

        const treePane = el('div', 'yv-pane yv-tree-pane');
        const find = el('input', 'yv-search');
        find.type = 'search';
        find.placeholder = 'Search nodes (name, type, yang= path)';
        find.setAttribute('aria-label', 'Search the tree');
        const count = el('span', 'yv-count');
        const list = el('div', 'yv-tree');
        list.setAttribute('role', 'tree');
        const info = el('div', 'yv-details');
        const searchBar = el('div', 'yv-searchbar');
        searchBar.append(find, count);
        const split = el('div', 'yv-split');
        split.append(list, info);
        treePane.append(searchBar, split);

        const sourcePane = el('div', 'yv-pane yv-source-pane');
        const sourceHead = el('div', 'yv-source-head');
        const source = el('pre', 'yv-source');
        sourcePane.append(sourceHead, source);

        const textPane = el('div', 'yv-pane yv-text-pane');
        textPane.append(el('pre', 'yv-text', opts.text || ''));

        container.replaceChildren(tabs, treePane, sourcePane, textPane);

        const showTab = (name) => {
            const panes = { tree: [tabTree, treePane], source: [tabSource, sourcePane], text: [tabText, textPane] };
            for (const [k, [tab, pane]] of Object.entries(panes)) {
                tab.setAttribute('aria-selected', String(k === name));
                tab.classList.toggle('active', k === name);
                pane.hidden = k !== name;
            }
        };
        tabTree.addEventListener('click', () => showTab('tree'));
        tabSource.addEventListener('click', () => showTab('source'));
        tabText.addEventListener('click', () => showTab('text'));

        // The source of a file: one line element per line.
        const lineEls = [];
        const showFile = (file) => {
            if (file === shownFile) {
                return;
            }
            shownFile = file;
            lineEls.length = 0;
            const text = sources[file];
            sourceHead.textContent = text === undefined ? `${file}: its text isn't loaded` : file;
            const out = [];
            if (text !== undefined) {
                highlight(text).forEach((toks, i) => {
                    const line = el('span', 'yv-line');
                    line.append(el('span', 'yv-lineno', String(i + 1)));
                    for (const t of toks) {
                        line.append(t.cls ? el('span', `yv-${t.cls}`, t.text) : doc.createTextNode(t.text));
                    }
                    line.append(doc.createTextNode('\n'));
                    lineEls.push(line);
                    out.push(line);
                });
            }
            source.replaceChildren(...out);
        };

        const goToSource = (n) => {
            showFile(n.file || tree.module);
            showTab('source');
            lineEls.forEach(l => l.classList.remove('yv-current'));
            const line = lineEls[(n.line || 1) - 1];
            if (line) {
                line.classList.add('yv-current');
                if (line.scrollIntoView) {
                    line.scrollIntoView({ block: 'center' });
                }
            }
        };

        const showDetails = (r) => {
            if (!r) {
                info.replaceChildren(el('div', 'yv-muted', 'Select a node to see its details.'));
                return;
            }
            const n = r.node;
            const t = nodeText(n);
            const parts = [el('div', 'yv-details-title', `${t.flags} ${t.name}`)];
            const dl = el('dl', 'yv-props');
            for (const [k, v] of details(n, inNote.has(r.id))) {
                dl.append(el('dt', '', k), el('dd', '', v));
            }
            parts.push(dl);
            if (n.line) {
                const b = el('button', 'button-secondary yv-goto', 'Show in source');
                b.type = 'button';
                b.addEventListener('click', () => goToSource(n));
                parts.push(b);
            }
            const bound = links && n.binding ? links.get(n.binding) || [] : [];
            for (const l of bound) {
                const b = el('button', 'button-secondary yv-link', `Bound by group ${l.name || '(unnamed)'}, template line ${l.line}`);
                b.type = 'button';
                b.addEventListener('click', () => opts.onLink && opts.onLink(l));
                parts.push(b);
            }
            info.replaceChildren(...parts);
        };

        let filter = search(all, '');
        const draw = () => {
            const out = [];
            const secs = sections(tree);
            let lastSection = -1;
            const hiddenBy = new Set(); // rows under a collapsed row
            for (const r of all) {
                if (r.parent !== null && (collapsed.has(r.parent) || hiddenBy.has(r.parent))) {
                    hiddenBy.add(r.id);
                    continue;
                }
                if (!filter.shown.has(r.id)) {
                    continue;
                }
                if (r.section !== lastSection) {
                    lastSection = r.section;
                    out.push(el('div', 'yv-section', secs[r.section].title));
                }
                const n = r.node;
                const t = nodeText(n);
                const row = el('div', 'yv-row');
                row.setAttribute('role', 'treeitem');
                row.dataset.id = String(r.id);
                row.style.paddingLeft = `${r.depth * 18 + 4}px`;
                const hasKids = n.children && n.children.length > 0;
                const twisty = el('button', 'yv-twisty', hasKids ? (collapsed.has(r.id) ? '▸' : '▾') : '');
                twisty.type = 'button';
                if (hasKids) {
                    row.setAttribute('aria-expanded', String(!collapsed.has(r.id)));
                    twisty.setAttribute('aria-label', collapsed.has(r.id) ? `Expand ${n.name}` : `Collapse ${n.name}`);
                    twisty.addEventListener('click', (e) => {
                        e.stopPropagation();
                        if (collapsed.has(r.id)) {
                            collapsed.delete(r.id);
                        } else {
                            collapsed.add(r.id);
                        }
                        draw();
                    });
                } else {
                    twisty.disabled = true;
                    twisty.setAttribute('aria-hidden', 'true');
                }
                row.append(twisty, el('span', 'yv-flags', t.flags), el('span', 'yv-name', t.name));
                if (t.type) {
                    row.append(el('span', 'yv-type', t.type));
                }
                if (t.keys) {
                    row.append(el('span', 'yv-keys', t.keys));
                }
                if (t.features) {
                    row.append(el('span', 'yv-features', t.features));
                }
                const bound = links && n.binding ? links.get(n.binding) : null;
                if (bound && bound.length) {
                    const mark = el('span', 'yv-bound', 'bound');
                    mark.title = bound.map(l => `group ${l.name || '(unnamed)'} at template line ${l.line}`).join('\n');
                    row.append(mark);
                    row.classList.add('yv-is-bound');
                }
                if (filter.match.has(r.id)) {
                    row.classList.add('yv-match');
                }
                if (selected === r.id) {
                    row.classList.add('yv-selected');
                    row.setAttribute('aria-selected', 'true');
                }
                row.addEventListener('click', () => select(r.id));
                row.addEventListener('dblclick', () => n.line && goToSource(n));
                out.push(row);
            }
            if (out.length === 0) {
                out.push(el('div', 'yv-muted', all.length ? 'No node matches the search.' : `The ${tree.keyword} has no schema nodes to show.`));
            }
            list.replaceChildren(...out);
            count.textContent = find.value.trim() ? `${filter.match.size} match${filter.match.size === 1 ? '' : 'es'}` : '';
        };

        const select = (id) => {
            selected = id;
            draw();
            showDetails(id === null ? null : all[id]);
        };
        const doSearch = (q) => {
            find.value = q;
            filter = search(all, q);
            // A match under a collapsed node is shown: open its ancestors.
            for (const id of filter.match) {
                for (let p = all[id].parent; p !== null; p = all[p].parent) {
                    collapsed.delete(p);
                }
            }
            draw();
        };
        find.addEventListener('input', () => doSearch(find.value));

        showFile(tree.module);
        showDetails(null);
        draw();
        showTab('tree');
        return {
            select,
            search: doSearch,
            showTab,
            goToSource,
            toggle: (id) => {
                if (collapsed.has(id)) {
                    collapsed.delete(id);
                } else {
                    collapsed.add(id);
                }
                draw();
            },
            rows: all,
        };
    }

    const api = { nodeText, sections, rows, search, details, templateLinks, bindLinks, highlight, render };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.YANGViewer = api;
    }
})(typeof window !== 'undefined' ? window : this);
