// Tests for editor/js/library-dialogs.js: the person-step dialogs put every
// string from a library file, the engine or a finding in the DOM as text
// only, and show a finding only by its masked preview. Run from the repo
// root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const dialogs = require('../js/library-dialogs.js');

// A hostile name, as a module name once was (an XSS found in review).
const EVIL = '<img src=x onerror="document.title=\'XSS-FIRED\'">"\'`${1}';

/**
 * A fake of the element factory library-mode.js passes in. Its nodes have
 * no innerHTML: text goes to textContent, attributes to attrs, listeners to
 * listeners. Every node is kept so the tests can look at all of them.
 */
function fakeEl() {
    const nodes = [];
    const el = (tag, attrs = {}, ...children) => {
        const n = {
            tag, attrs: {}, children: [], listeners: {}, textContent: '', hidden: false, value: '', checked: false,
            append(...cs) {
                for (const c of cs) {
                    if (c !== null && c !== undefined) {
                        this.children.push(c);
                    }
                }
            },
            addEventListener(ev, fn) {
                this.listeners[ev] = fn;
            },
        };
        for (const [k, v] of Object.entries(attrs)) {
            if (k === 'text') {
                n.textContent = v;
            } else if (k === 'value' || k === 'checked' || k === 'hidden') {
                n[k] = v;
                n.attrs[k] = v;
            } else if (k.startsWith('on')) {
                n.listeners[k.slice(2)] = v;
            } else {
                n.attrs[k] = v;
            }
        }
        n.append(...children);
        if (tag === 'select' && n.children.length > 0) {
            n.value = n.children[0].value; // as a real select starts on its first option
        }
        nodes.push(n);
        return n;
    };
    return { el, nodes };
}

function allText(nodes) {
    return nodes.map(n => n.textContent).join('\n');
}

function noHTML(nodes) {
    for (const n of nodes) {
        assert.equal(Object.prototype.hasOwnProperty.call(n, 'innerHTML'), false, 'innerHTML set');
        for (const c of n.children) {
            assert.equal(typeof c, 'object', `a string child (${c}) would be parsed by some DOM helpers`);
        }
        for (const k of Object.keys(n.attrs)) {
            assert.equal(/^on/i.test(k), false, `inline handler attribute ${k}`);
        }
    }
}

const finding = (extra = {}) => Object.assign({
    file: `${EVIL}/9-0/show-arp/samples/dist-1.txt`, line: 1, column: 12, kind: 'mac', layer: 'pattern', preview: '02:**************',
}, extra);

test('approve dialog shows hostile paths and outputs as text', () => {
    const { el, nodes } = fakeEl();
    const lineDiff = (a, b) => [['- ', a], ['+ ', b]];
    const result = {
        kind: 'approve', parser: { path: `${EVIL}/9-0/x` }, sample: EVIL, gottp_version: '(devel)', accepted: '2026-12-03T10:00:00Z',
        changes: [
            { path: `${EVIL}/expected/a.json`, status: 'new', data: `[{"name": "${EVIL}"}]\n` },
            { path: `${EVIL}/manifest.yaml`, status: 'changed', previous: 'a', data: EVIL },
            { path: 'x/expected/b.json', status: 'unchanged', data: '' },
        ],
    };
    dialogs.approveView(el, result, lineDiff);
    noHTML(nodes);
    const text = allText(nodes);
    assert.ok(text.includes(`${EVIL}/expected/a.json: new`));
    assert.ok(text.includes(`+ ${EVIL}`));
    assert.match(text, /development build/);
});

test('approve dialog shows capture warnings above the diff, by variable and kind', () => {
    const { el, nodes } = fakeEl();
    const lineDiff = (a, b) => [['+ ', b]];
    const result = {
        kind: 'approve', parser: { path: 'example-os/1-2-3-a/show-hosts' }, gottp_version: 'v0.5.0', accepted: '2026-12-03T10:00:00Z',
        changes: [{ path: 'example-os/1-2-3-a/show-hosts/expected/lab-1.json', status: 'new', data: '[]\n' }],
        capture_warnings: [{ variable: `hosts.${EVIL}`, kind: 'hostname' }, { variable: 'hosts.y', kind: 'ipv4' }],
    };
    const wrap = dialogs.approveView(el, result, lineDiff);
    noHTML(nodes);
    const deep = n => [n.textContent, ...n.children.map(deep)].join(' ');
    const texts = wrap.children.map(deep);
    const warn = texts.findIndex(t => t.includes(`hosts.${EVIL}`) && t.includes('hostname'));
    const ipv4 = texts.findIndex(t => t.includes('hosts.y') && t.includes('ipv4'));
    const diff = texts.findIndex(t => t.includes('expected/lab-1.json: new'));
    assert.ok(warn >= 0 && ipv4 >= 0, texts.join('\n'));
    assert.ok(diff > warn && diff > ipv4, 'the warnings come before the diff');
    assert.match(allText(nodes), /approve anyway/);
    // No warnings: none shown.
    const { el: el2, nodes: nodes2 } = fakeEl();
    dialogs.approveView(el2, { ...result, capture_warnings: undefined }, lineDiff);
    assert.doesNotMatch(allText(nodes2), /sensitive: tag/);
});

test('approve failures show hostile messages as text', () => {
    const { el, nodes } = fakeEl();
    dialogs.approveFailuresView(el, {
        parser: { path: EVIL },
        failures: [{ rule: EVIL, message: EVIL }],
        samples: [{ sample: EVIL, gate1: { failures: [{ rule: 'unmatched-line', message: EVIL }] }, gate2: null }],
    });
    noHTML(nodes);
    assert.ok(allText(nodes).includes(EVIL));
});

test('block dialog: hostile findings as text, previews only, and the choices read back', () => {
    const { el, nodes } = fakeEl();
    const findings = [
        finding(),
        finding({ file: `${EVIL}/9-0/show-arp/expected/dist-1.json`, pointer: '/0/arp/0/mac', column: 61 }),
        finding({ file: `${EVIL}/9-0/show-arp/template.ttp`, kind: EVIL, preview: EVIL, variable: EVIL }),
        finding({ file: 'example-os', line: 0, column: 0, kind: 'hostname' }),
    ];
    const view = dialogs.blockView(el, { findings, accepted: 2, problems: [{ path: EVIL, message: EVIL }] }, { by: EVIL });
    noHTML(nodes);
    const text = allText(nodes);
    assert.ok(text.includes(`${EVIL}/9-0/show-arp/samples/dist-1.txt:1:12`));
    assert.ok(text.includes('example-os (name)'));
    assert.equal(text.includes('02:00:5e'), false, 'a real value is shown');

    // Only files the anonymizer rewrites offer Anonymize.
    const selects = nodes.filter(n => n.tag === 'select' && n.children.some(o => o.attrs.value === 'leave' || o.value === 'leave'));
    assert.equal(selects.length, 4);
    const offers = s => s.children.map(o => o.value);
    assert.deepEqual(offers(selects[0]), ['leave', 'accept', 'anonymize']);
    assert.deepEqual(offers(selects[1]), ['leave', 'accept', 'anonymize']);
    assert.deepEqual(offers(selects[2]), ['leave', 'accept']);
    assert.deepEqual(offers(selects[3]), ['leave', 'accept']);

    // Nothing chosen: an error, not an empty plan.
    assert.match(view.read().error, /at least one finding/);
    // Accept needs the value and a reason.
    selects[0].value = 'accept';
    assert.match(view.read().error, /exact value and a reason/);
    const inputs = nodes.filter(n => n.tag === 'input' && n.attrs.type === 'text');
    inputs[0].value = '02:00:5e:10:00:01';
    inputs[1].value = 'Invented.';
    selects[1].value = 'anonymize';
    const plan = view.read();
    assert.equal(plan.by, EVIL);
    assert.equal(plan.mode, 'export');
    assert.equal(plan.accepts.length, 1);
    assert.equal(plan.accepts[0].value, '02:00:5e:10:00:01');
    assert.equal(plan.accepts[0].scope, 'file');
    assert.deepEqual(plan.anonymize.map(dialogs.anonymizePath), [`${EVIL}/9-0/show-arp/samples/dist-1.txt`]);

    // Who is required.
    const by = inputs.find(n => n.value === EVIL);
    by.value = ' ';
    assert.match(view.read().error, /Who are you/);
});

// The editor's other ways into the block dialog (Problems rows and "Sample
// guard…" in the Library panel), with no export.
const guardFindings = () => [
    finding({ file: 'other-os/9-0/show-arp/samples/dist-1.txt', line: 1, column: 12 }),
    finding({ file: 'other-os/9-0/show-arp/samples/dist-1.txt', line: 2, column: 15 }),
    finding({ file: 'other-os/9-0/show-arp/expected/dist-1.json', line: 1, column: 61, pointer: '/0/arp/0/mac' }),
    finding({ file: 'example-os/1-2-3-a/show-arp/samples/core-1.txt', line: 1, column: 12 }),
];
const choiceSelects = nodes => nodes.filter(n => n.tag === 'select' && n.children.some(o => o.value === 'leave'));

test('guardDialogOptions: Accept from a row is that finding alone, Accept preset, no Anonymize', () => {
    const all = guardFindings();
    const g = dialogs.guardDialogOptions('accept', Object.assign({}, all[1]), all, { by: 'Pat' });
    assert.deepEqual(g.findings, [all[1]]);
    const { el, nodes } = fakeEl();
    const view = dialogs.blockView(el, { findings: g.findings, accepted: 0 }, g.opts);
    const [sel] = choiceSelects(nodes);
    assert.deepEqual(sel.children.map(o => o.value), ['leave', 'accept']);
    assert.equal(sel.value, 'accept');
    assert.equal(nodes.some(n => n.attrs.name === 'lib-anon-mode'), false);
    assert.equal(allText(nodes).includes('Nothing was exported'), false);
    assert.match(view.read().error, /exact value and a reason/);
    assert.equal(dialogs.guardDialogOptions('accept', finding({ line: 99 }), all, {}), null, 'a finding no longer there');
});

test('guardDialogOptions: Anonymize from a row is that sample, the finding preset, in place', () => {
    const all = guardFindings();
    const g = dialogs.guardDialogOptions('anonymize', all[0], all, { by: 'Pat' });
    // Every finding the anonymizer rewrites with that sample: its text and its approved output.
    assert.deepEqual(g.findings, all.slice(0, 3));
    const { el, nodes } = fakeEl();
    const view = dialogs.blockView(el, { findings: g.findings, accepted: 0 }, g.opts);
    assert.deepEqual(choiceSelects(nodes).map(s => s.value), ['anonymize', 'leave', 'leave']);
    const plan = view.read();
    assert.equal(plan.error, undefined, plan.error);
    assert.equal(plan.mode, 'in-place');
    assert.deepEqual(plan.anonymize, [all[0]]);
    assert.equal(plan.by, 'Pat');
});

test('guardDialogOptions: "Sample guard…" has every finding, Accept and Anonymize, in place by default', () => {
    const all = guardFindings();
    const g = dialogs.guardDialogOptions('all', null, all, { by: 'Pat' });
    assert.deepEqual(g.findings, all);
    const { el, nodes } = fakeEl();
    const view = dialogs.blockView(el, { findings: g.findings, accepted: 1 }, g.opts);
    assert.deepEqual(choiceSelects(nodes).map(s => s.value), ['leave', 'leave', 'leave', 'leave']);
    const modes = nodes.filter(n => n.attrs.name === 'lib-anon-mode');
    assert.deepEqual(modes.map(n => [n.attrs.value, n.checked]), [['export', false], ['in-place', true]]);
    choiceSelects(nodes)[3].value = 'anonymize';
    assert.equal(view.read().mode, 'in-place');
    modes[1].checked = false;
    modes[0].checked = true;
    assert.equal(view.read().mode, 'export');
});

test('blockView without the new options is the export dialog as before', () => {
    const { el, nodes } = fakeEl();
    dialogs.blockView(el, { findings: guardFindings(), accepted: 0 }, { what: 'the zip export' });
    assert.ok(allText(nodes).includes('Nothing was exported'));
    assert.deepEqual(choiceSelects(nodes).map(s => s.value), ['leave', 'leave', 'leave', 'leave']);
    assert.deepEqual(nodes.filter(n => n.attrs.name === 'lib-anon-mode').map(n => n.checked), [true, false]);
});

test('anonymize refusal shows the engine failures as text', () => {
    const { el, nodes } = fakeEl();
    dialogs.anonymizeRefusedView(el, { failures: [{ path: EVIL, check: 'baseline', message: EVIL }] });
    noHTML(nodes);
    assert.ok(allText(nodes).includes(EVIL));
});

test('anonymizePath selects the sample an approved output or evidence belongs to', () => {
    assert.equal(dialogs.anonymizePath({ file: 'a/b/c/samples/x.txt' }), 'a/b/c/samples/x.txt');
    assert.equal(dialogs.anonymizePath({ file: 'a/b/c/expected/x.json' }), 'a/b/c/samples/x.txt');
    assert.equal(dialogs.anonymizePath({ file: 'a/b/c/evidence/v.txt' }), 'a/b/c');
});

test('the library editor scripts build no HTML from strings', () => {
    for (const f of ['library-mode.js', 'library-dialogs.js', 'library-steps.js', 'library-tree.js', 'key-store.js', 'library-store.js']) {
        const src = fs.readFileSync(path.join(__dirname, '../js', f), 'utf8');
        assert.doesNotMatch(src, /innerHTML|outerHTML|insertAdjacentHTML|document\.write|\.html\(/, `${f} builds HTML`);
        assert.doesNotMatch(src, /on[a-z]+="/, `${f} has an inline handler`);
    }
});

test('verdictOf: a model-made parser no person approved is unapproved, never pass or fail', () => {
    const check = (extra) => Object.assign({ passed: false, failures: [], samples: [] }, extra);
    assert.equal(dialogs.verdictOf(null), 'unknown');
    assert.equal(dialogs.verdictOf(check({ passed: true, samples: [{ status: 'pass' }] })), 'pass');
    assert.equal(dialogs.verdictOf(check({ samples: [{ status: 'fail' }] })), 'fail');
    assert.equal(dialogs.verdictOf(check({ samples: [{ status: 'unapproved' }] })), 'unapproved');
    // The test run marks it unapproved, whatever its gates said.
    assert.equal(dialogs.verdictOf(check({ unapproved: true, failures: [{ rule: 'x' }], samples: [{ status: 'unapproved' }] })), 'model-unapproved');
});
