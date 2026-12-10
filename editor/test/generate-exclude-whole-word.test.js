// Tests for whole-word header excludes in the Generate heuristic (#688).
// TTP's exclude("Port") drops every value holding "Port" ("Portal",
// "Port-channel1"), so an unseen row with such a value was lost without a
// word. A capture of one word of a character class, or a table cell of
// such words, now reads a <vars> regex of its pattern's values other than
// the header value (NOT_PORT): the header line matches no data line, and
// every other value is read.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The samples are invented.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

const { wordShape, notWordsRegex } = gc._internal;

/** withEngine runs fn with the real engine, or skips the test with the reason. */
function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await engine();
        if (!bridge) {
            t.skip(skip);
            return;
        }
        await fn(t, bridge);
    };
}

const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

/** check runs gate 1 and the engine on samples with tpl. */
async function check(bridge, tpl, texts) {
    const r = await gc.checkCandidate(bridge, { samples: named(texts) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    return r;
}

/** rows is every record of a list group in an output. */
function rows(output, group) {
    return (output || []).flatMap(o => o[group] || []);
}

// A table whose columns read words: the header line would be a row.
const PORTS = [
    `Port      Key       Status
Alpha     access    up
beta      Trunk     down
`,
    `Port      Key       Status
Gamma     access    Up
`,
];
// Unseen rows whose values hold a header word.
const PORTS_UNSEEN = `Port      Key       Status
Portal    Keychain  Status-OK
Ports     Keys      Statusful
Public    access    up
`;

test('a header word is excluded as the whole word: an unseen value holding it is read (#688)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(named(PORTS));
    assert.doesNotMatch(tpl, /exclude\(/, tpl);
    assert.match(tpl, /<vars>\nNOT_PORT = "[^\n]+"\n<\/vars>/, tpl);
    assert.match(tpl, /\{\{ port \| re\("NOT_PORT"\) \}\}/, tpl);
    const r = await check(bridge, tpl, PORTS);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    // The header line is no row.
    r.samples.forEach(s => assert.ok(!rows(s.output, 'ports').some(x => x.port === 'Port'), JSON.stringify(s.output)));
    assert.equal(rows(r.samples[0].output, 'ports').length, 2);
    const u = await check(bridge, tpl, [PORTS_UNSEEN]);
    assert.ok(u.gate1.passed, JSON.stringify(u.gate1.failures));
    assert.deepEqual(rows(u.samples[0].output, 'ports').map(x => x.port), ['Portal', 'Ports', 'Public']);
    assert.deepEqual(rows(u.samples[0].output, 'ports').map(x => x.key), ['Keychain', 'Keys', 'access']);
    assert.deepEqual(rows(u.samples[0].output, 'ports').map(x => x.status), ['Status-OK', 'Statusful', 'up']);
}));

// A table of multi-word cells.
const KEYS = [
    `Port            Key             Status
Alpha Link      Host Key        Ready
beta link       Shared Secret   Down
`,
    `Port            Key             Status
Gamma Link      Host Cert       Up
`,
];
const KEYS_UNSEEN = `Port            Key             Status
Portal Link     Public Key      Status-OK
Port Two        Keychain        Ready
Edge Link       Key Ring        Ready
`;

test('a table cell excludes its whole header cell: "Portal Link" and "Port Two" are rows (#688)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(named(KEYS));
    assert.doesNotMatch(tpl, /exclude\(/, tpl);
    assert.match(tpl, /\{\{ port \| re\("NOT_PORT"\) \}\}/, tpl);
    const r = await check(bridge, tpl, KEYS);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    r.samples.forEach(s => assert.ok(!rows(s.output, 'ports').some(x => x.port === 'Port'), JSON.stringify(s.output)));
    const u = await check(bridge, tpl, [KEYS_UNSEEN + 'Port            Key             Status\n']);
    assert.ok(u.gate1.passed, JSON.stringify(u.gate1.failures));
    assert.deepEqual(rows(u.samples[0].output, 'ports').map(x => [x.port, x.key, x.status]), [
        ['Portal Link', 'Public Key', 'Status-OK'],
        ['Port Two', 'Keychain', 'Ready'],
        ['Edge Link', 'Key Ring', 'Ready'],
    ]);
}));

test('Python TTP 0.10.1 reads the NOT_ regex as gottp does (#688)', t => {
    const py = process.env.GOTTP_PYTHON;
    if (!py || !fs.existsSync(py)) {
        t.skip('GOTTP_PYTHON is not set to a Python with ttp');
        return;
    }
    const tpl = gc.heuristicTemplate(named(KEYS));
    const script = 'import sys,json\nfrom ttp import ttp\nd=json.load(sys.stdin)\np=ttp(data=d["text"],template=d["tpl"])\np.parse()\nprint(json.dumps(p.result()[0]))';
    const out = JSON.parse(execFileSync(py, ['-I', '-c', script], { input: JSON.stringify({ tpl, text: KEYS_UNSEEN }) }).toString());
    assert.deepEqual(rows(out, 'ports').map(x => x.port), ['Portal Link', 'Port Two', 'Edge Link']);
});

/** strings is every string over alphabet of up to n characters. */
function strings(alphabet, n) {
    let level = [''];
    const out = [''];
    for (let k = 0; k < n; k++) {
        level = level.flatMap(s => [...alphabet].map(c => s + c));
        level.forEach(s => out.push(s));
    }
    return out;
}

test('notWordsRegex is its pattern less the header words, for each shape (#688)', () => {
    const cases = [
        [{ type: 'word' }, ['Port'], 'Portx1 :-'],
        [{ type: 'word', noDigit: true }, ['Po', 'Port'], 'Port1 '],
        [{ type: 're', re: '[^\\s:]+' }, ['Port'], 'Port:x '],
        [{ type: 're', re: '[A-Za-z]+' }, ['Pt', 'P'], 'Ptx1-'],
        [{ type: 're', re: '[A-Z][a-z]+' }, ['Po'], 'PoxA1'],
        [{ type: 're', re: '[A-Za-z][A-Za-z_-]*' }, ['Port-A'], 'Prt-A_1'],
        [{ type: 'word', opt: true }, ['Port'], 'Port '],
        [{ type: 'cell' }, ['Key Id'], 'KeyId x'],
        [{ type: 'cell', noDigit: true }, ['K e', 'K'], 'Ke 1'],
        [{ type: 're', re: '\\S*[A-Za-z]\\S*' }, ['Pt', 'P1'], 'Pt1-'],
        [{ type: 'digit' }, ['Vl1', 'V1'], 'Vl12'],
    ];
    cases.forEach(([p, words, alphabet]) => {
        const shape = wordShape(p);
        assert.ok(shape, JSON.stringify(p));
        const base = p.type === 'cell'
            ? (p.noDigit ? '[^\\s\\d]+(?: [^\\s\\d]+)*' : '\\S+(?: \\S+)*')
            : p.type === 'word' ? (p.opt ? '(?:\\S+)?' : p.noDigit ? '[^\\s\\d]+' : '\\S+') : p.type === 'digit' ? '\\S*\\d\\S*' : p.re;
        const want = new RegExp(`^(?:${base})$`);
        const re = notWordsRegex(shape, words);
        const got = new RegExp(`^(?:${re})$`);
        strings(alphabet, alphabet.length > 7 ? 5 : 6).forEach(s => {
            assert.equal(got.test(s), want.test(s) && !words.includes(s), `${JSON.stringify(p)} ${words} ${re}: ${JSON.stringify(s)}`);
        });
    });
});

test('a typed, lazy or bounded capture has no whole-word shape, and keeps exclude() (#688)', () => {
    [{ type: 'int' }, { type: 'phrase' }, { type: 'digit', opt: true }, { type: 'cell', words: [1, 2] }, { type: 're', re: '\\S*[^a]\\S*' },
        { type: 'word', prefix: ':' }, { type: 're', re: '[\\w ]+' }, { type: 're', re: '[^é]+' }].forEach(p => assert.equal(wordShape(p), null, JSON.stringify(p)));
});
