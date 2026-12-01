/*
 * PROTOTYPE (throwaway) for wayfinder ticket roc-ops/gottp#48
 * "Editor integration: where generation lives in the existing editor".
 *
 * Three structurally different variants of template generation, mounted on the
 * existing editor route and switchable with ?variant=A|B|C (floating bar, or the
 * left/right arrow keys). The existing editor is untouched; everything here is
 * added on top. Open index.html?variant=A (or ?proto=0 to see the plain editor).
 *
 * Real: gottp (WASM) runs every candidate on every sample; gate 1 (unmatched lines,
 * catch-all captures, digit-token capture, allowlist) is computed from the source map.
 * Stubbed: the model (a canned delay around a heuristic / scripted refine) and the
 * schema inferrer (a tiny JS walk of the output, not the planned Go inferrer).
 */
(function () {
    'use strict';
    const params = new URLSearchParams(location.search);
    if (params.get('proto') === '0') return;
    const VARIANTS = [
        { key: 'A', name: 'Generate side panel' },
        { key: 'B', name: 'Menu wizard + problems strip' },
        { key: 'C', name: 'Inline: key bar, sample tabs, chat in template pane' },
    ];

    // ------------------------------------------------------------ demo data
    // Synthetic samples (documentation address ranges only).
    const DEMO = {
        platform: 'cisco_ios',
        version: '15.2(4)E10',
        command: 'show ip interface brief',
        samples: [
            { name: 'sample-1 (lab switch)', text:
`Interface              IP-Address      OK? Method Status                Protocol
Vlan1                  unassigned      YES NVRAM  administratively down down
Vlan10                 192.0.2.10      YES NVRAM  up                    up
GigabitEthernet0/1     unassigned      YES unset  up                    up
GigabitEthernet0/2     unassigned      YES unset  down                  down
Loopback0              198.51.100.1    YES NVRAM  up                    up` },
            { name: 'sample-2 (edge router)', text:
`Interface              IP-Address      OK? Method Status                Protocol
GigabitEthernet0/0/0   203.0.113.2     YES manual up                    up
GigabitEthernet0/0/1   unassigned      YES unset  administratively down down
Tunnel100              10.255.0.1      YES manual up                    up` },
        ],
    };
    const GOOD_TEMPLATE = `<group void="">
Interface IP-Address OK? Method Status Protocol {{ _start_ }}
</group>

<group name="interfaces*">
{{ interface | exclude("Interface") }} {{ ip_address }} {{ ok }} {{ method }} {{ status | ORPHRASE }} {{ protocol }}
</group>`;

    // ------------------------------------------------------------ shared model (not layout)
    const S = {
        key: { platform: '', version: '', command: '' },
        samples: [{ name: 'sample-1', text: '' }],
        active: 0,
        candidates: [],     // {label, source, template, gate}
        chosen: -1,
        gate: null,         // gate result for the template pane
        feedback: [],       // {who, text}
        schema: '',
        busy: '',
        listeners: [],
    };
    const emit = () => S.listeners.forEach(f => { try { f(); } catch (e) { console.error(e); } });
    const esc = s => String(s).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
    const sleep = ms => new Promise(r => setTimeout(r, ms));
    const tplEd = () => getTemplateEditor();
    const inEd = () => getInputEditor();

    function syncActiveFromEditor() { if (inEd()) S.samples[S.active].text = inEd().getValue(); }
    function showSample(i) {
        syncActiveFromEditor();
        S.active = i;
        inEd().setValue(S.samples[i].text);
        app.state.inputs.Default_Input = S.samples[i].text;
        emit();
        recheck();
    }
    function loadDemo() {
        S.key = { platform: DEMO.platform, version: DEMO.version, command: DEMO.command };
        S.samples = DEMO.samples.map(s => ({ ...s }));
        S.active = 0; S.candidates = []; S.chosen = -1; S.feedback = []; S.schema = ''; S.gate = null;
        inEd().setValue(S.samples[0].text);
        app.state.inputs.Default_Input = S.samples[0].text;
        tplEd().setValue('');
        emit();
    }

    // ------------------------------------------------------------ gate 1 (real, via gottp source map)
    const SEP = /^[\s\-=*+_|.~!#:]*$/;
    async function runOn(template, text) {
        const c = await wasmBridge.compileTemplate(template);
        const mods = app.state.yangModules || {};
        const yangJSON = Object.keys(mods).length ? JSON.stringify({ Modules: mods }) : null;
        const p = await wasmBridge.parseTemplate(c.compiledJSON, JSON.stringify({ Default_Input: text }), null, yangJSON, c.cacheKey, true, null);
        return p;
    }
    function allowlist(template) {
        const out = [];
        const tags = [...template.matchAll(/<\s*(\w+)/g)].map(m => m[1]);
        tags.filter(t => t !== 'group').forEach(t => out.push(`<${t}> is not on the template allowlist`));
        if (/\|\s*_line_/.test(template) || /{{\s*_line_/.test(template)) out.push('catch-all capture: _line_');
        template.split('\n').forEach((l, i) => {
            if (/^\s*{{\s*\w+\s*\|\s*(ROW|PHRASE|ORPHRASE)\s*}}\s*$/.test(l)) out.push(`template line ${i + 1}: lone ${l.match(/(ROW|PHRASE|ORPHRASE)/)[1]} capture is a catch-all`);
            if (/{{[^}]*\b(macro|set|lookup|rlookup|replaceall|resub)\b/.test(l)) out.push(`template line ${i + 1}: rewriting/filtering function not allowed`);
        });
        return out;
    }
    async function gate1(template) {
        const res = { pass: false, compileError: '', allow: allowlist(template), samples: [], output: null,
            gate2: { on: /\byang\s*=\s*"/.test(template), problems: [] } };
        for (let si = 0; si < S.samples.length; si++) {
            const text = S.samples[si].text;
            const r = { unmatched: [], uncaptured: [], lines: text.split('\n').length };
            try {
                const p = await runOn(template, text);
                if (si === S.active) res.output = p.data;
                // gate 2: gottp's YANG validation results; warnings count too (a too-high path only warns)
                Object.entries(p.validationResults || {}).forEach(([where, v]) => {
                    (v && v.Errors || []).forEach(e => res.gate2.problems.push({ sample: si, kind: 'error', text: `${where}: ${e.Message || e.message || JSON.stringify(e)}` }));
                    (v && v.Warnings || []).forEach(e => res.gate2.problems.push({ sample: si, kind: 'warning', text: `${where}: ${e.Message || e.message || JSON.stringify(e)}` }));
                });
                const sm = p.sourceMap && p.sourceMap.Inputs && p.sourceMap.Inputs.Default_Input;
                const lines = text.split('\n');
                lines.forEach((line, i) => {
                    if (!line.trim()) return; // blank lines exempt
                    const lm = sm && sm.Lines && sm.Lines[i];
                    if (!lm || !lm.Matched) { r.unmatched.push({ line: i + 1, text: line, why: SEP.test(line) ? 'separator not in a void group' : 'no template line matches' }); return; }
                    const ranges = [];
                    (lm.Matches || []).forEach(m => Object.values(m.Variables || {}).forEach(v => ranges.push(v)));
                    const ms = lm.Matches || [];
                    if (ms.some(m => !m.GroupName) && ms.some(m => m.GroupName)) {
                        r.unmatched.push({ line: i + 1, text: line, why: `ignored line also matched by data group ${ms.find(m => m.GroupName).GroupName} (fake record)` });
                        return;
                    }
                    const isVoid = ranges.length === 0;
                    if (isVoid) return;
                    const re = /\S+/g; let m;
                    while ((m = re.exec(line))) {
                        if (!/\d/.test(m[0])) continue;
                        const a = m.index, b = m.index + m[0].length;
                        if (!ranges.some(x => x.StartCol <= a && x.EndCol >= b - 1)) r.uncaptured.push({ line: i + 1, token: m[0] });
                    }
                });
            } catch (e) {
                res.compileError = e.message;
            }
            res.samples.push(r);
        }
        const fails = res.samples.reduce((n, s) => n + s.unmatched.length + s.uncaptured.length, 0);
        res.failCount = fails + res.allow.length + (res.compileError ? 1 : 0);
        res.pass = res.failCount === 0;
        res.gate2.pass = res.gate2.on && !res.compileError && res.gate2.problems.length === 0;
        res.singleSample = S.samples.filter(s => s.text.trim()).length < 2;
        return res;
    }
    function failureList(g) {
        if (!g) return [];
        const out = [];
        if (g.compileError) out.push({ kind: 'compile', text: g.compileError });
        g.allow.forEach(t => out.push({ kind: 'allowlist', text: t }));
        g.samples.forEach((s, si) => {
            s.unmatched.forEach(u => out.push({ kind: 'unmatched', sample: si, line: u.line, text: `${u.why}: "${u.text.trim()}"` }));
            s.uncaptured.forEach(u => out.push({ kind: 'uncaptured', sample: si, line: u.line, text: `value "${u.token}" not captured` }));
        });
        return out;
    }

    // unmatched-line flags in the input pane, on top of the existing source-map decorations
    let flagIds = [];
    function paintFlags() {
        const ed = inEd(); if (!ed) return;
        const g = S.gate; const decs = [];
        if (g && g.samples[S.active]) {
            const s = g.samples[S.active];
            s.unmatched.forEach(u => decs.push({ range: new monaco.Range(u.line, 1, u.line, 1), options: {
                isWholeLine: true, className: 'proto-unmatched-line', glyphMarginClassName: 'proto-unmatched-glyph', glyphMarginLane: monaco.editor.GlyphMarginLane.Right,
                hoverMessage: { value: `**Gate 1:** unmatched line (${u.why})` },
                overviewRuler: { color: '#f48771', position: monaco.editor.OverviewRulerLane.Right } } }));
            s.uncaptured.forEach(u => {
                const col = ed.getModel().getLineContent(u.line).indexOf(u.token) + 1;
                decs.push({ range: new monaco.Range(u.line, col, u.line, col + u.token.length), options: {
                    inlineClassName: 'proto-uncaptured', hoverMessage: { value: `**Gate 1:** value \`${u.token}\` is not captured` } } });
            });
        }
        flagIds = ed.deltaDecorations(flagIds, decs);
    }
    function reveal(sample, line) {
        if (sample !== S.active) showSample(sample);
        setTimeout(() => { inEd().revealLineInCenter(line); inEd().setPosition({ lineNumber: line, column: 1 }); inEd().focus(); }, 50);
    }

    let recheckTimer = null;
    function recheck() {
        clearTimeout(recheckTimer);
        recheckTimer = setTimeout(async () => {
            syncActiveFromEditor();
            const t = tplEd().getValue();
            if (!t.trim()) { S.gate = null; emit(); paintFlags(); return; }
            S.gate = await gate1(t);
            emit(); paintFlags();
        }, 250);
    }

    // ------------------------------------------------------------ stubbed model + inferrer
    function heuristicTemplate(input) {   // from the spike (editor/spike/core.js), trimmed
        const isData = l => l.trim() && !SEP.test(l);
        const tt = t => /^-?\d+$/.test(t) ? 'int' : /^\d+\.\d+\.\d+\.\d+(\/\d+)?$/.test(t) ? 'ip' : /\d/.test(t) ? 'mixed' : 'word';
        const snake = s => s.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '') || 'field';
        const rows = input.split('\n').filter(isData);
        const sigs = new Map();
        rows.forEach(l => { const t = l.trim().split(/\s+/); const k = t.map(tt).join(','); (sigs.get(k) || sigs.set(k, []).get(k)).push(t); });
        const hdr = n => { const h = rows.find(l => { const t = l.trim().split(/\s+/); return t.length === n && t.every(x => tt(x) === 'word'); }); return h ? h.trim().split(/\s+/).map(snake) : null; };
        const parts = []; let gi = 0;
        [...sigs.entries()].filter(([, v]) => v.length >= 2).forEach(([sig, toks]) => {
            const types = sig.split(','); if (types.every(t => t === 'word')) return;
            const h = hdr(types.length); const used = new Set();
            const cells = types.map((t, i) => { let n = (h && h[i]) || `col${i + 1}`; while (used.has(n)) n += '_'; used.add(n); return `{{ ${n}${t === 'int' ? ' | to_int' : ''} }}`; });
            parts.push(`<group name="table${++gi}*">\n${cells.join(' ')}\n</group>`);
        });
        return parts.join('\n\n') || '<group name="lines*">\n{{ line | _line_ }}\n</group>';
    }
    async function fakeModel(label, ms) { S.busy = `${label}…`; emit(); await sleep(ms); S.busy = ''; }
    function isDemo() { return S.key.command === DEMO.command && S.samples[0].text === DEMO.samples[0].text; }

    async function generateAll() {
        syncActiveFromEditor();
        S.candidates = []; S.chosen = -1; emit();
        const head = S.samples[0].text.split('\n').slice(0, 40).join('\n');
        const heur = heuristicTemplate(head);
        S.candidates.push({ label: 'heuristic', template: heur, gate: await gate1(heur) }); emit();
        await fakeModel('model drafting', 900);
        const model = isDemo() ? GOOD_TEMPLATE.replace('{{ status | ORPHRASE }}', '{{ status }}') : heur.replace(/table1\*/, 'rows*');
        S.candidates.push({ label: 'model', template: model, gate: await gate1(model) }); emit();
        await fakeModel('model refining heuristic draft', 900);
        const hyb = isDemo() ? GOOD_TEMPLATE : heur;
        S.candidates.push({ label: 'hybrid', template: hyb, gate: await gate1(hyb) });
        const best = S.candidates.map((c, i) => [c.gate.failCount, i]).sort((a, b) => a[0] - b[0])[0][1];
        choose(best);
    }
    function choose(i) {
        S.chosen = i;
        tplEd().setValue(S.candidates[i].template);
        S.gate = S.candidates[i].gate;
        emit(); paintFlags();
        app.process();
    }
    async function refine(note) {
        syncActiveFromEditor();
        const fails = failureList(S.gate);
        S.feedback.push({ who: 'you', text: note || '(no note — gate-1 failures only)' });
        S.feedback.push({ who: 'gate 1', text: fails.length ? fails.slice(0, 6).map(f => `• ${f.text}`).join('\n') + (fails.length > 6 ? `\n• …${fails.length - 6} more` : '') : 'passing' });
        emit();
        await fakeModel('model refining', 1100);
        let t = tplEd().getValue();
        // scripted refine: put unmatched all-word header/separator lines in a void group
        const lits = new Set();
        (S.gate ? S.gate.samples : []).forEach(s => s.unmatched.forEach(u => { if (!/\d/.test(u.text)) lits.add(u.text.trim()); }));
        // (a void line needs at least one variable, or it never matches: {{ _start_ }} keeps every word literal)
        if (lits.size && !/void=/.test(t)) t = `<group void="">\n${[...lits].map(l => l.replace(/\s+/g, ' ') + ' {{ _start_ }}').join('\n')}\n</group>\n\n` + t;
        if (/\{\{ status \}\}/.test(t)) t = t.replace('{{ status }}', '{{ status | ORPHRASE }}');
        tplEd().setValue(t);
        S.feedback.push({ who: 'model', text: 'Updated the template (diff in the template pane).' });
        recheck();
        app.process();
    }
    function inferSchema() {
        const out = S.gate && S.gate.output;
        const lists = {};
        (function walk(v, name) {
            if (Array.isArray(v)) { v.forEach(x => walk(x, name)); return; }
            if (v && typeof v === 'object') {
                Object.entries(v).forEach(([k, x]) => {
                    if (Array.isArray(x) || (x && typeof x === 'object' && Object.values(x).some(y => y === null || typeof y !== 'object'))) {
                        const recs = Array.isArray(x) ? x : [x];
                        const l = lists[k] || (lists[k] = { n: 0, fields: {} });
                        recs.forEach(r => { l.n++; Object.entries(r).forEach(([f, y]) => { if (y === null || typeof y !== 'object') { const F = l.fields[f] || (l.fields[f] = { n: 0, int: true }); F.n++; if (!Number.isInteger(y)) F.int = false; } }); });
                    } else walk(x, k);
                });
            }
        })(out, 'root');
        // naming rule from the artifact decision (gottp#43): module <platform>-<software_version>-<command_stem>,
        // namespace <base>:<platform>:<software_version>:<command_stem>, base urn:gottp:parser
        const clean = v => String(v || '').trim().toLowerCase().replace(/[^a-z0-9_.]+/g, '-').replace(/^-+|-+$/g, '');
        const k = { platform: clean(S.key.platform) || 'unknown-platform', version: clean(S.key.version) || 'unknown', command: clean(S.key.command) || 'command' };
        let mod = `${k.platform}-${k.version}-${k.command}`;
        if (!/^[a-z_]/.test(mod)) mod = '_' + mod;
        const ns = `urn:gottp:parser:${k.platform}:${k.version}:${k.command}`;
        let y = `module ${mod} {\n  yang-version 1.1;\n  namespace "${ns}";\n  prefix p;\n\n  description\n    "Inferred by gottp from ${S.samples.length} sample(s) of '${String(S.key.command).replace(/"/g, "'")}'\n     on ${String(S.key.platform).replace(/"/g, "'")} ${String(S.key.version).replace(/"/g, "'")}.";\n`;
        Object.entries(lists).forEach(([k, l]) => {
            y += `\n  list ${k} {\n    config false;\n`;
            Object.entries(l.fields).forEach(([f, F]) => { y += `    leaf ${f} {\n      type ${F.int ? 'int64' : 'string'};${F.n === l.n ? '\n      mandatory true;' : ''}\n    }\n`; });
            y += '  }\n';
        });
        S.schema = y + '}\n';
        emit();
    }
    async function addSchemaToYang() {
        if (!S.schema) inferSchema();
        const name = S.schema.match(/module (\S+)/)[1];
        try { await app.tryLoadYANGModule(name, S.schema); }
        catch (e) { app.showNotification(`Schema did not load: ${e.message}`, 'error'); return; }
        // bind: each data group whose name is a list in the schema gets yang="<module>:<list>"
        const lists = [...S.schema.matchAll(/^\s*list (\S+) \{/gm)].map(m => m[1]);
        let t = tplEd().getValue(), bound = [];
        t = t.replace(/<group\b([^>]*?)\bname="([^"*]+)\*?"([^>]*)>/g, (all, a, n, b) => {
            if (!lists.includes(n) || /\byang=/.test(all)) return all;
            bound.push(n);
            return all.replace(/>$/, ` yang="${name}:${n}">`);
        });
        if (bound.length) tplEd().setValue(t);
        app.showNotification(bound.length ? `Schema "${name}" loaded; bound to group(s) ${bound.join(', ')}. Gate 2 is on.` : `Schema "${name}" loaded, but no group name matches its lists, so gate 2 is still off.`, bound.length ? 'success' : 'warning');
        recheck();
        app.process();
    }
    function accept() {
        const g = S.gate;
        if (!g || !g.pass) { app.showNotification('Gate 1 must pass before the parser can be saved', 'error'); return; }
        if (g.gate2.on && !g.gate2.pass) { app.showNotification('Gate 2 must pass: the output does not validate against the schema', 'error'); return; }
        const k = S.key;
        app.showNotification(`Prototype: would save self-validating parser ${k.platform}/${k.version}/${k.command} (${S.samples.length} samples${S.schema ? ', schema' : ''})`, 'success');
    }

    // ------------------------------------------------------------ small shared widgets
    function keyFields(cls = '') {
        return ['platform', 'version', 'command'].map(f => `<label class="proto-field ${cls}"><span>${f === 'version' ? 'software version' : f}</span><input data-key="${f}" value="${esc(S.key[f])}" placeholder="${f === 'platform' ? 'cisco_ios' : f === 'version' ? '15.2(4)E10' : 'show ip interface brief'}"></label>`).join('');
    }
    function bindKeyFields(root) {
        root.querySelectorAll('input[data-key]').forEach(i => i.addEventListener('input', e => { S.key[e.target.dataset.key] = e.target.value; }));
    }
    function gateSummary(g) {
        if (!g) return '<span class="proto-pill">gate 1: not run</span>';
        const pill = g.pass ? '<span class="proto-pill ok">gate 1 ✓</span>' : `<span class="proto-pill bad">gate 1 ✗ ${g.failCount}</span>`;
        const pill2 = !g.gate2.on ? '' : g.gate2.pass ? ' <span class="proto-pill ok">gate 2 ✓</span>' : ` <span class="proto-pill bad">gate 2 ✗ ${g.gate2.problems.length}</span>`;
        return pill + pill2 + (g.singleSample ? ' <span class="proto-pill warn" title="Only one sample: the template is not checked against other outputs">generalization unverified</span>' : '');
    }
    function candRows(onPick) {
        return S.candidates.map((c, i) => `<tr class="${i === S.chosen ? 'sel' : ''}" data-cand="${i}"><td>${c.label}</td><td>${c.gate.pass ? '✓' : '✗ ' + c.gate.failCount}</td><td>${c.gate.samples.map(s => s.unmatched.length).join(' / ')}</td><td><button class="proto-link" data-pick="${i}">use</button></td></tr>`).join('');
    }

    // ============================================================ Variant A: side panel
    function mountA() {
        const main = document.querySelector('.main-content');
        const pane = document.createElement('div');
        pane.className = 'pane-container proto-side';
        main.appendChild(pane);
        // sample selector in input pane header
        let collapsed = false;
        try { collapsed = localStorage.getItem('proto-gen-collapsed') === '1'; } catch (e) { /* no storage */ }
        const relayout = () => requestAnimationFrame(() => [inEd(), tplEd(), getOutputEditor()].forEach(e => e && e.layout()));
        const setCollapsed = v => { collapsed = v; try { localStorage.setItem('proto-gen-collapsed', v ? '1' : '0'); } catch (e) { /* no storage */ } render(); relayout(); };
        const render = () => {
            const fails = failureList(S.gate);
            pane.classList.toggle('collapsed', collapsed);
            if (collapsed) {
                // collapsed rail: gate status at a glance, one-click generate, click anywhere else to expand
                const g = S.gate;
                pane.innerHTML = `<button class="proto-rail-btn" id="pA-open" title="Expand Generate panel">«</button>
                  <div class="proto-rail-gate ${g ? (g.pass ? 'ok' : 'bad') : ''}" title="${g ? (g.pass ? 'gate 1 passes' : `gate 1: ${g.failCount} failures`) : 'gate 1 not run'}">${g ? (g.pass ? '✓' : g.failCount) : '·'}</div>
                  ${g && g.gate2.on ? `<div class="proto-rail-gate g2 ${g.gate2.pass ? 'ok' : 'bad'}" title="${g.gate2.pass ? 'gate 2 passes' : `gate 2: ${g.gate2.problems.length} problems`}">${g.gate2.pass ? '✓' : g.gate2.problems.length}</div>` : ''}
                  <button class="proto-rail-btn" id="pA-gen-mini" title="Generate" ${S.busy ? 'disabled' : ''}>✨</button>
                  <div class="proto-rail-label" id="pA-open2">Generate${S.busy ? ' …' : ''}</div>`;
                pane.querySelector('#pA-open').onclick = pane.querySelector('#pA-open2').onclick = () => setCollapsed(false);
                pane.querySelector('#pA-gen-mini').onclick = generateAll;
                return;
            }
            pane.innerHTML = `
            <div class="pane-header"><span class="pane-title">Generate</span><span>${gateSummary(S.gate)} <button class="proto-link" id="pA-close" title="Collapse to a thin rail">»</button></span></div>
            <div class="proto-scroll">
              <section><h4>Parser key</h4>${keyFields()}</section>
              <section><h4>Samples <button class="proto-link" id="pA-add">+ add</button></h4>
                <ul class="proto-samples">${S.samples.map((s, i) => `<li class="${i === S.active ? 'sel' : ''}" data-s="${i}">${esc(s.name)} <small>${s.text.split('\n').length} lines${S.gate && S.gate.samples[i] ? ` · ${S.gate.samples[i].unmatched.length} unmatched` : ''}</small></li>`).join('')}</ul>
                <p class="proto-hint">Click a sample to show it in the Input pane. The model sees a head excerpt of sample 1; gate 1 checks every sample in full.</p>
              </section>
              <section><h4>Reference doc (optional)</h4><textarea rows="2" placeholder="Paste vendor docs for this command"></textarea></section>
              <section><button class="button-primary" id="pA-gen" ${S.busy ? 'disabled' : ''}>Generate</button> <span class="proto-busy">${esc(S.busy)}</span>
                ${S.candidates.length ? `<table class="proto-table"><tr><th>candidate</th><th>gate 1</th><th>unmatched per sample</th><th></th></tr>${candRows()}</table>` : ''}
              </section>
              <section><h4>Gate 1 ${S.gate ? (S.gate.pass ? '✓' : `✗ (${fails.length})`) : ''}</h4>
                <ul class="proto-fails">${fails.map(f => `<li class="k-${f.kind}" ${f.line ? `data-jump="${f.sample},${f.line}"` : ''}>${f.line ? `<b>s${f.sample + 1}:${f.line}</b> ` : ''}${esc(f.text)}</li>`).join('') || '<li class="none">—</li>'}</ul>
              </section>
              <section><h4>Gate 2 (schema) ${!S.gate || !S.gate.gate2.on ? '<small class="proto-hint">off</small>' : S.gate.gate2.pass ? '✓' : `✗ (${S.gate.gate2.problems.length})`}</h4>
                ${!S.gate || !S.gate.gate2.on ? '<p class="proto-hint">Turns on when a group has yang="module:list" (use "load schema and bind" below).</p>'
                  : `<ul class="proto-fails">${S.gate.gate2.problems.map(f => `<li class="k-${f.kind === 'error' ? 'unmatched' : 'uncaptured'}"><b>s${f.sample + 1}</b> ${f.kind}: ${esc(f.text)}</li>`).join('') || '<li class="none">output validates against the schema on every sample</li>'}</ul>`}
              </section>
              <section><h4>Refine with feedback</h4>
                <div class="proto-chat">${S.feedback.map(m => `<div class="m ${m.who.replace(' ', '')}"><b>${m.who}</b><pre>${esc(m.text)}</pre></div>`).join('')}</div>
                <textarea id="pA-note" rows="2" placeholder="e.g. status can be two words; name the list interfaces"></textarea>
                <button class="button-secondary" id="pA-refine" ${S.busy || !tplEd().getValue().trim() ? 'disabled' : ''}>Refine</button>
              </section>
              <section><h4>Schema (optional) <button class="proto-link" id="pA-infer">infer from output</button></h4>
                ${S.schema ? `<pre class="proto-code">${esc(S.schema)}</pre><button class="proto-link" id="pA-yang">load schema and bind to template (turns on gate 2)</button>` : '<p class="proto-hint">Off. Only needed if you want gate 2 (output validates against a schema).</p>'}
              </section>
              <section><button class="button-primary" id="pA-accept" ${S.gate && S.gate.pass && (!S.gate.gate2.on || S.gate.gate2.pass) ? '' : 'disabled'}>Save parser</button></section>
            </div>`;
            bindKeyFields(pane);
            pane.querySelector('#pA-close').onclick = () => setCollapsed(true);
            pane.querySelectorAll('[data-s]').forEach(li => li.onclick = () => showSample(+li.dataset.s));
            pane.querySelectorAll('[data-pick]').forEach(b => b.onclick = () => choose(+b.dataset.pick));
            pane.querySelectorAll('[data-jump]').forEach(li => li.onclick = () => { const [s, l] = li.dataset.jump.split(','); reveal(+s, +l); });
            pane.querySelector('#pA-add').onclick = () => { syncActiveFromEditor(); S.samples.push({ name: `sample-${S.samples.length + 1}`, text: '' }); showSample(S.samples.length - 1); };
            pane.querySelector('#pA-gen').onclick = generateAll;
            pane.querySelector('#pA-refine').onclick = () => refine(pane.querySelector('#pA-note').value);
            pane.querySelector('#pA-infer').onclick = inferSchema;
            const y = pane.querySelector('#pA-yang'); if (y) y.onclick = addSchemaToYang;
            pane.querySelector('#pA-accept').onclick = accept;
        };
        S.listeners.push(render); render();
        return () => { pane.remove(); };
    }

    // ============================================================ Variant B: menu wizard + problems strip
    function mountB() {
        const bar = document.querySelector('.menu-bar');
        const item = document.createElement('div');
        item.className = 'menu-item';
        item.innerHTML = '<button class="menu-button proto-accent" id="pB-menu">✨ Generate</button>';
        bar.insertBefore(item, bar.querySelector('.menu-spacer'));
        const modal = document.createElement('div');
        modal.className = 'modal'; modal.id = 'proto-gen-modal';
        document.body.appendChild(modal);
        const strip = document.createElement('div');
        strip.className = 'proto-strip';
        document.querySelector('.app-container').appendChild(strip);
        // schema tab in the YANG modules modal
        const ymBody = document.querySelector('#yang-modules-modal .modal-body');
        const ytab = document.createElement('div');
        ytab.className = 'proto-yang-inferred';
        ymBody.prepend(ytab);
        let step = 1;
        const renderModal = () => {
            modal.innerHTML = `<div class="modal-content" style="max-width:900px"><div class="modal-header"><h2>Generate template — step ${step} of 3</h2><button class="modal-close" id="pB-x">&times;</button></div>
            <div class="modal-body">
             <ol class="proto-steps"><li class="${step === 1 ? 'on' : ''}">Key &amp; samples</li><li class="${step === 2 ? 'on' : ''}">Candidates</li><li class="${step === 3 ? 'on' : ''}">Schema (optional)</li></ol>
             ${step === 1 ? `<div class="proto-grid3">${keyFields()}</div>
               ${S.samples.map((s, i) => `<label class="proto-field wide"><span>${esc(s.name)}</span><textarea data-sample="${i}" rows="6">${esc(s.text)}</textarea></label>`).join('')}
               <button class="proto-link" id="pB-add">+ another sample (recommended: 2 or more)</button>
               <label class="proto-field wide"><span>reference doc (optional)</span><textarea rows="2" placeholder="Paste vendor docs"></textarea></label>
               <div class="modal-actions"><button class="button-primary" id="pB-next">Generate candidates →</button></div>`
             : step === 2 ? `<p class="proto-busy">${esc(S.busy)}</p>
               <table class="proto-table"><tr><th>candidate</th><th>gate 1</th><th>unmatched per sample</th><th></th></tr>${candRows()}</table>
               ${S.chosen >= 0 ? `<pre class="proto-code">${esc(S.candidates[S.chosen].template)}</pre>` : ''}
               <div class="modal-actions"><button class="button-secondary" id="pB-back">← back</button><button class="button-primary" id="pB-next" ${S.busy ? 'disabled' : ''}>Next →</button><button class="button-secondary" id="pB-done">Open in editor</button></div>`
             : `<p class="proto-hint">A schema is optional. Infer one from the output to turn on gate 2.</p><button class="button-secondary" id="pB-infer">Infer schema</button>
               ${S.schema ? `<pre class="proto-code">${esc(S.schema)}</pre>` : ''}
               <div class="modal-actions"><button class="button-secondary" id="pB-back">← back</button><button class="button-primary" id="pB-done">${S.schema ? 'Add schema &amp; open in editor' : 'Skip &amp; open in editor'}</button></div>`}
            </div></div>`;
            modal.querySelector('#pB-x').onclick = () => modal.classList.remove('active');
            bindKeyFields(modal);
            modal.querySelectorAll('[data-sample]').forEach(t => t.oninput = e => { S.samples[+e.target.dataset.sample].text = e.target.value; });
            modal.querySelectorAll('[data-pick]').forEach(b => b.onclick = () => choose(+b.dataset.pick));
            const q = id => modal.querySelector(id);
            if (q('#pB-add')) q('#pB-add').onclick = () => { S.samples.push({ name: `sample-${S.samples.length + 1}`, text: '' }); renderModal(); };
            if (q('#pB-next')) q('#pB-next').onclick = () => { if (step === 1) { step = 2; inEd().setValue(S.samples[0].text); S.active = 0; generateAll(); } else step = 3; renderModal(); };
            if (q('#pB-back')) q('#pB-back').onclick = () => { step--; renderModal(); };
            if (q('#pB-infer')) q('#pB-infer').onclick = inferSchema;
            if (q('#pB-done')) q('#pB-done').onclick = () => { if (step === 3 && S.schema) addSchemaToYang(); modal.classList.remove('active'); };
        };
        const renderStrip = () => {
            const fails = failureList(S.gate);
            strip.innerHTML = `<div class="proto-strip-head">
                <b>Problems</b> ${gateSummary(S.gate)}
                <span class="proto-strip-key">${S.key.platform ? esc(`${S.key.platform} · ${S.key.version} · ${S.key.command}`) : '<i>no parser key — use ✨ Generate</i>'}</span>
                <span class="proto-strip-samples">${S.samples.map((s, i) => `<button class="proto-chip ${i === S.active ? 'sel' : ''}" data-s="${i}">${esc(s.name)}${S.gate && S.gate.samples[i] ? ` (${S.gate.samples[i].unmatched.length})` : ''}</button>`).join('')}</span>
                <span class="proto-busy">${esc(S.busy)}</span>
                <input id="pB-note" placeholder="Refine with feedback… (Enter)">
                <button class="button-primary" id="pB-accept" ${S.gate && S.gate.pass ? '' : 'disabled'}>Save parser</button></div>
              <ul class="proto-fails">${fails.map(f => `<li class="k-${f.kind}" ${f.line ? `data-jump="${f.sample},${f.line}"` : ''}><span class="kind">${f.kind}</span> ${f.line ? `sample ${f.sample + 1}, line ${f.line}: ` : ''}${esc(f.text)}</li>`).join('')}</ul>`;
            strip.querySelectorAll('[data-s]').forEach(b => b.onclick = () => showSample(+b.dataset.s));
            strip.querySelectorAll('[data-jump]').forEach(li => li.onclick = () => { const [s, l] = li.dataset.jump.split(','); reveal(+s, +l); });
            strip.querySelector('#pB-note').onkeydown = e => { if (e.key === 'Enter') refine(e.target.value); };
            strip.querySelector('#pB-accept').onclick = accept;
            ytab.innerHTML = `<h3 style="margin-bottom:10px">Inferred schema <small class="proto-hint">(optional; from the current template's output)</small></h3>
              ${S.schema ? `<pre class="proto-code">${esc(S.schema)}</pre>` : '<p class="proto-hint">None yet.</p>'}
              <button class="button-secondary" id="pB-yinfer">Infer from output</button> ${S.schema ? '<button class="button-primary" id="pB-yadd">Load as module</button>' : ''}<hr style="margin:16px 0;border-color:var(--border-color)">`;
            ytab.querySelector('#pB-yinfer').onclick = inferSchema;
            if (ytab.querySelector('#pB-yadd')) ytab.querySelector('#pB-yadd').onclick = addSchemaToYang;
            if (modal.classList.contains('active')) renderModal();
        };
        item.querySelector('#pB-menu').onclick = () => { step = 1; syncActiveFromEditor(); renderModal(); modal.classList.add('active'); };
        S.listeners.push(renderStrip); renderStrip();
        return () => { item.remove(); modal.remove(); strip.remove(); ytab.remove(); };
    }

    // ============================================================ Variant C: inline
    function mountC() {
        const app_ = document.querySelector('.app-container');
        const keybar = document.createElement('div');
        keybar.className = 'proto-keybar';
        app_.insertBefore(keybar, document.querySelector('.main-content'));
        const panes = document.querySelectorAll('.main-content > .pane-container');
        const [inPane, tplPane, outPane] = panes;
        const tabs = document.createElement('div'); tabs.className = 'proto-tabs';
        inPane.insertBefore(tabs, inPane.querySelector('.editor-container'));
        const badge = document.createElement('span'); badge.className = 'proto-badge';
        tplPane.querySelector('.pane-header').insertBefore(badge, tplPane.querySelector('.word-wrap-toggle'));
        const dock = document.createElement('div'); dock.className = 'proto-dock';
        tplPane.appendChild(dock);
        const otabs = document.createElement('div'); otabs.className = 'proto-tabs';
        outPane.insertBefore(otabs, outPane.querySelector('.output-container'));
        const schemaView = document.createElement('pre'); schemaView.className = 'proto-code proto-schema-view';
        outPane.appendChild(schemaView);
        let outTab = 'output';
        const render = () => {
            keybar.innerHTML = `<span class="crumb-label">parser</span>${keyFields('inline')}
              <span class="proto-spacer"></span><span class="proto-busy">${esc(S.busy)}</span>
              <button class="button-primary" id="pC-accept" ${S.gate && S.gate.pass ? '' : 'disabled'} title="${S.gate && S.gate.pass ? '' : 'Gate 1 must pass'}">Save parser</button>`;
            bindKeyFields(keybar);
            keybar.querySelector('#pC-accept').onclick = accept;
            tabs.innerHTML = S.samples.map((s, i) => `<button class="tab ${i === S.active ? 'sel' : ''}" data-s="${i}">${esc(s.name)}${S.gate && S.gate.samples[i] ? (S.gate.samples[i].unmatched.length ? ` <i class="bad">${S.gate.samples[i].unmatched.length}</i>` : ' <i class="ok">✓</i>') : ''}</button>`).join('') + '<button class="tab add" id="pC-add">+</button>';
            tabs.querySelectorAll('[data-s]').forEach(b => b.onclick = () => showSample(+b.dataset.s));
            tabs.querySelector('#pC-add').onclick = () => { syncActiveFromEditor(); S.samples.push({ name: `sample-${S.samples.length + 1}`, text: '' }); showSample(S.samples.length - 1); };
            badge.innerHTML = `${gateSummary(S.gate)} <button class="proto-link" id="pC-gen" ${S.busy ? 'disabled' : ''}>✨ ${tplEd() && tplEd().getValue().trim() ? 'Regenerate' : 'Generate'}</button>
              ${S.candidates.length ? `<select id="pC-cand">${S.candidates.map((c, i) => `<option value="${i}" ${i === S.chosen ? 'selected' : ''}>${c.label} (${c.gate.pass ? '✓' : '✗' + c.gate.failCount})</option>`).join('')}</select>` : ''}`;
            badge.querySelector('#pC-gen').onclick = generateAll;
            const sel = badge.querySelector('#pC-cand'); if (sel) sel.onchange = e => choose(+e.target.value);
            const fails = failureList(S.gate);
            dock.innerHTML = `<div class="proto-chat">${S.feedback.map(m => `<div class="m ${m.who.replace(' ', '')}"><b>${m.who}</b><pre>${esc(m.text)}</pre></div>`).join('')}
               ${fails.length ? `<div class="m gate1"><b>gate 1 (now)</b><pre>${fails.slice(0, 4).map(f => `• ${f.line ? `s${f.sample + 1}:${f.line} ` : ''}${esc(f.text)}`).join('\n')}${fails.length > 4 ? `\n• …${fails.length - 4} more (hover the red lines in Input)` : ''}</pre></div>` : ''}</div>
              <div class="proto-compose"><input id="pC-note" placeholder="Tell the model what to change… (Enter; gate-1 failures are sent automatically)"><button class="button-secondary" id="pC-send" ${S.busy ? 'disabled' : ''}>Refine</button></div>`;
            const send = () => refine(dock.querySelector('#pC-note').value);
            dock.querySelector('#pC-send').onclick = send;
            dock.querySelector('#pC-note').onkeydown = e => { if (e.key === 'Enter') send(); };
            const chat = dock.querySelector('.proto-chat'); chat.scrollTop = chat.scrollHeight;
            otabs.innerHTML = `<button class="tab ${outTab === 'output' ? 'sel' : ''}" data-o="output">Output</button><button class="tab ${outTab === 'schema' ? 'sel' : ''}" data-o="schema">Schema <small>(optional)</small></button>
              ${outTab === 'schema' ? `<button class="proto-link" id="pC-infer">infer</button>${S.schema ? '<button class="proto-link" id="pC-yang">load as YANG module → gate 2</button>' : ''}` : ''}`;
            otabs.querySelectorAll('[data-o]').forEach(b => b.onclick = () => { outTab = b.dataset.o; render(); });
            if (otabs.querySelector('#pC-infer')) otabs.querySelector('#pC-infer').onclick = inferSchema;
            if (otabs.querySelector('#pC-yang')) otabs.querySelector('#pC-yang').onclick = addSchemaToYang;
            outPane.querySelector('.output-container').style.display = outTab === 'output' ? '' : 'none';
            schemaView.style.display = outTab === 'schema' ? '' : 'none';
            schemaView.textContent = S.schema || 'No schema. A schema is optional; "infer" builds one from the current output (turns on gate 2).';
        };
        S.listeners.push(render); render();
        return () => { [keybar, tabs, badge, dock, otabs, schemaView].forEach(e => e.remove()); outPane.querySelector('.output-container').style.display = ''; };
    }

    // ------------------------------------------------------------ switcher
    let unmount = null;
    function mount(key) {
        if (unmount) unmount();
        S.listeners = [];
        unmount = { A: mountA, B: mountB, C: mountC }[key]();
        const u = new URL(location.href); u.searchParams.set('variant', key); history.replaceState(null, '', u);
        const v = VARIANTS.find(v => v.key === key);
        bar.querySelector('.lbl').textContent = `${v.key} (${v.name})`;
        requestAnimationFrame(() => { inEd() && inEd().layout(); tplEd() && tplEd().layout(); getOutputEditor && getOutputEditor() && getOutputEditor().layout(); });
    }
    const bar = document.createElement('div');
    bar.className = 'proto-switcher';
    bar.innerHTML = '<button data-d="-1">←</button><span class="lbl"></span><button data-d="1">→</button><button class="demo" title="Load synthetic demo samples">demo</button>';
    let cur = () => new URL(location.href).searchParams.get('variant') || 'A';
    const cycle = d => { const i = VARIANTS.findIndex(v => v.key === cur()); mount(VARIANTS[(i + d + VARIANTS.length) % VARIANTS.length].key); };
    bar.querySelectorAll('[data-d]').forEach(b => b.onclick = () => cycle(+b.dataset.d));
    bar.querySelector('.demo').onclick = loadDemo;
    document.addEventListener('keydown', e => {
        const t = e.target;
        if (t.closest && (t.closest('input,textarea,select,[contenteditable],.monaco-editor'))) return;
        if (e.key === 'ArrowLeft') cycle(-1); else if (e.key === 'ArrowRight') cycle(1);
    });

    // wait for the editor to finish loading
    const ready = setInterval(() => {
        if (typeof app === 'undefined' || !app || !inEd() || !tplEd() || document.getElementById('app').style.display === 'none') return;
        clearInterval(ready);
        document.body.appendChild(bar);
        // gate 1 needs the source map; turn it on like the Options toggle would
        app.state.sourceMapsEnabled = true;
        const cb = document.getElementById('source-maps-enabled'); if (cb) cb.checked = true;
        tplEd().onDidChangeModelContent(recheck);
        inEd().onDidChangeModelContent(recheck);
        mount(VARIANTS.some(v => v.key === cur()) ? cur() : 'A');
        loadDemo();
    }, 100);
})();
