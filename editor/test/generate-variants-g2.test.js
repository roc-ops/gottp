// Tests for the Generate heuristic, group 2 (row variants and anchoring:
// #520, #593, #601). Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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

const sample = (name, lines) => ({ name, text: lines.join('\n') + '\n' });

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (key in x) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/** groupNames is the name= of every group in a template. */
const groupNames = tpl => [...tpl.matchAll(/<group name="([^"]+)"/g)].map(m => m[1]);

/** fieldNames is the name of every {{ variable }} in a template. */
const fieldNames = tpl => [...tpl.matchAll(/\{\{\s*([A-Za-z_][\w]*)/g)].map(m => m[1]).filter(n => !n.startsWith('_') && n !== 'ignore');

// ------------------------------------------------ one-word rows (#593)

const tags = sample('tags', [
    'Number of Tags: 4',
    '',
    'Tag Name                   Description',
    '------------------------------------------',
    'TG_One                     TG_One',
    'TG_Two',
    'TG_Three                   TG_Three',
    'other-tag                  other tag',
]);

test('a one-word row between rows under a header leaves the table whole, and is a record of its own (#593, #917)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([tags]);
    const r = await gc.checkCandidate(bridge, { samples: [tags] }, tpl, { generator: 'heuristic' });
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    // One table: no second group named from a value, no exclude() of a value.
    // The one-word row is no void literal (#917 item 1: the sample's row
    // had no record): a value line reads it, outside the table, as one
    // reads the one-word rows of a table that starts with one (#875). It
    // is a list group of its own ("records*"), never a line of "info":
    // there TTP keeps the first match only, so a second one-word row of
    // an unseen table was dropped in silence (review r938a). No line of
    // the table reads a lone word.
    assert.deepEqual(groupNames(tpl), ['info', 'records*', 'tag_names*'], tpl);
    assert.doesNotMatch(tpl, /exclude\(/, tpl);
    assert.doesNotMatch(tpl, /^TG_Two \{\{ _start_ \}\}$/m, tpl);
    assert.deepEqual(records(r.samples[0].output, 'value').map(x => x.value), ['TG_Two'], tpl);
    const recs = records(r.samples[0].output, 'tag_name');
    assert.deepEqual(recs.map(x => [x.tag_name, x.description || '']), [
        ['TG_One', 'TG_One'],
        ['TG_Three', 'TG_Three'],
        ['other-tag', 'other tag'],
    ], tpl);
}));

test('a template made with a one-word row reads an unseen one-word line as a value of its own, never as a row of the table nor in silence (#593 review, #917)', withEngine(async (t, bridge) => {
    const seen = sample('seen', [
        'Port      Status    Vlan',
        '--------  --------  ----',
        'Gi0/1     up        10',
        'Gi0/2',
        'Gi0/3     down      30',
        'Gi0/4     up        40',
    ]);
    const tpl = gc.heuristicTemplate([seen]);
    // (Before #917 the row was a void line of its text, and TTP's \d+ in
    // that literal ate an unseen row of its shape in silence, "Gi0/9";
    // one of another shape, "Po1", was unmatched. Now each is a value.)
    for (const [lines, one] of [
        [['Port      Status    Vlan', '--------  --------  ----', 'Gi0/5     up        50', 'Po1', 'Gi0/6     up        60'], 'Po1'],
        [['Port      Status    Vlan', '--------  --------  ----', 'Gi0/5     up        50', 'Gi0/9', 'Gi0/6     up        60'], 'Gi0/9'],
    ]) {
        const unseen = sample('unseen', lines);
        const r = await gc.checkCandidate(bridge, { samples: [unseen] }, tpl, { generator: 'heuristic' });
        const ports = records(r.samples[0].output, 'port').map(x => x.port);
        assert.deepEqual(ports, ['Gi0/5', 'Gi0/6'], `${JSON.stringify(r.samples[0].output)}\n${tpl}`);
        const values = records(r.samples[0].output, 'value').map(x => x.value);
        assert.ok(values.includes(one) || !r.gate1.passed, `${one} read in silence: ${JSON.stringify(r.samples[0].output)}\n${tpl}`);
    }
}));

test('a one-word divider among name rows is no record (#593 review)', withEngine(async (t, bridge) => {
    const s = sample('divider', [
        'Name       Type     State',
        '---------  -------  -----',
        'Alpha      core     up',
        'Bravo      edge     up',
        'Primary',
        'Charlie    core     down',
        'Delta      edge     up',
    ]);
    const tpl = gc.heuristicTemplate([s]);
    const r = await gc.checkCandidate(bridge, { samples: [s] }, tpl, { generator: 'heuristic' });
    const names = records(r.samples[0].output, 'name').map(x => x.name);
    assert.ok(!names.includes('Primary'), `"Primary" read as a record: ${names}\n${tpl}`);
    assert.deepEqual(names, ['Alpha', 'Bravo', 'Charlie', 'Delta'], tpl);
}));

test('a one-word title among rows of another kind ends the run and is no row (#593)', withEngine(async (t, bridge) => {
    const s = sample('ports', [
        'Port      Status    Vlan',
        '--------  --------  ----',
        'Gi1/0/1   up        10',
        'Uplinks',
        'Gi1/0/2   up        20',
        'Gi1/0/3   down      30',
    ]);
    const tpl = gc.heuristicTemplate([s]);
    const r = await gc.checkCandidate(bridge, { samples: [s] }, tpl, { generator: 'heuristic' });
    const ports = records(r.samples[0].output, 'port').map(x => x.port);
    assert.ok(!ports.includes('Uplinks'), `"Uplinks" read as a port: ${JSON.stringify(r.samples[0].output)}\n${tpl}`);
    assert.deepEqual(ports, ['Gi1/0/1', 'Gi1/0/2', 'Gi1/0/3'], tpl);
}));

test('a one-word row repeating the key of the row above is no record of its own (#593)', withEngine(async (t, bridge) => {
    // "fab0" alone under "fab0  ge-0/1/0  Up": a second, empty child of
    // that row, not a fabric of its own.
    const s = sample('fabric', [
        'Fabric interfaces:',
        '    Name    Child-interface    Status',
        '    fab0    ge-0/1/0           Up',
        '    fab0',
        '    fab1    ge-6/1/0           Up',
        '    fab1',
    ]);
    const tpl = gc.heuristicTemplate([s]);
    const r = await gc.checkCandidate(bridge, { samples: [s] }, tpl, { generator: 'heuristic' });
    const names = records(r.samples[0].output, 'name');
    names.forEach(x => assert.ok(x.child_interface, `a record with no child: ${JSON.stringify(x)}\n${tpl}`));
}));

test('a one-word last row stays as it was: left out, never a record guessed from nothing after it (#593)', () => {
    // (No row after it: no evidence that the table goes on.)
    const s = sample('tail', [
        'Tag Name                   Description',
        '------------------------------------------',
        'TG_One                     TG_One',
        'TG_Three                   TG_Three',
        'TG_Two',
    ]);
    const tpl = gc.heuristicTemplate([s]);
    assert.match(tpl, /^TG_Two \{\{ _start_ \}\}$/m, tpl);
});

// ------------------------------------------- host-named fields (#601.9)

const host = (name, who, up) => sample(name, [
    'Example Network OS, Version 1.2(3)',
    `${who} uptime is ${up}`,
    'System image file is "flash:img-1.2.3.bin"',
]);

test('a host name leading a line names no field: the value is named for its own words (#601.9)', () => {
    const tpl = gc.heuristicTemplate([
        host('a', 'edge-alpha', '1 week, 2 days, 3 hours, 4 minutes'),
        host('b', 'core_bravo', '5 days, 6 hours, 7 minutes'),
        host('c', 'lab-r1', '8 hours, 9 minutes'),
    ]);
    const names = fieldNames(tpl);
    assert.ok(!names.some(n => /alpha|bravo|edge|core/.test(n)), `a field named from a host name: ${names}\n${tpl}`);
    // One name for the uptime, whatever host leads the line.
    assert.ok(!names.some(n => /^uptime_\d+$/.test(n)), `uptime under two names: ${names}\n${tpl}`);
    assert.ok(names.includes('uptime'), tpl);
    // A host name with a digit is captured, and named as a name, not "uptime".
    assert.match(tpl, /^\{\{ name \| [^}]*\}\} uptime is \{\{ uptime /m, tpl);
});

test('a label word seen in two samples stays a label beside host names (#601.9)', () => {
    // "System uptime is …" in two samples: "System" is a label, kept as
    // text. Counts that lead lines ("12 bytes total") are no host names.
    const tpl = gc.heuristicTemplate([
        host('a', 'System', '1 week, 2 days'),
        host('b', 'System', '3 days, 4 hours'),
        host('c', 'edge-alpha', '5 hours, 6 minutes'),
    ]);
    // (One host name alone is no evidence: the lines stay as before.)
    assert.match(tpl, /^System /m, tpl);
    assert.doesNotMatch(tpl, /\{\{ name /, tpl);
    // Qualifiers, one per sample, are labels, not names (#601.9 review).
    const rates = gc.heuristicTemplate([
        sample('a', ['Input rate is 5 pps']),
        sample('b', ['Output rate is 3 pps']),
        sample('c', ['Drop rate is 1 pps']),
    ]);
    ['input', 'output', 'drop'].forEach(w => assert.match(rates, new RegExp(`\\{\\{ ${w}_rate`), rates));
    const counts = gc.heuristicTemplate([
        sample('a', ['12 bytes total (8 bytes free)']),
        sample('b', ['40 bytes total (20 bytes free)']),
        sample('c', ['77 bytes total (7 bytes free)']),
    ]);
    assert.doesNotMatch(counts, /\{\{ name /, counts);
});
