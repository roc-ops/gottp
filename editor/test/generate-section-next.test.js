// Tests for a blank line inside a section whose lines past it run up to the
// next section of its start (#769, the #687 leftover): those lines are the
// section's by position, since a footer or a legend comes after the last
// section, whatever the other sections of that start do. The next section
// may not be the last of its start in the sample: a block led by the
// start's word and laid out as a section looks like one, and the run may be
// an indented footer above it (review r1006b). A lone section, or the last
// one, still goes on only as in #687 (generate-core/30), and a line out of
// those runs that one of their lines' patterns could read keeps the old
// reading.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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

const list = samples => samples.map((s, i) => ({ name: `s${i + 1}`, text: s }));

/** run builds the template from samples and checks it with the real engine. */
async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(list(samples));
    const r = await gc.checkCandidate(bridge, { samples: list(samples) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    return { tpl, r, outs: r.samples.map(s => s.output) };
}

/** passed asserts gate 1 passed. */
function passed(tpl, r) {
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message}`).join('\n')}`);
}

/** records is every object of an output that holds a scalar, with its path. */
function records(v, p = '', out = []) {
    if (Array.isArray(v)) v.forEach(x => records(x, p, out));
    else if (v && typeof v === 'object') {
        const sc = {};
        for (const [k, x] of Object.entries(v)) {
            if (x !== null && typeof x === 'object') records(x, `${p}/${k}`, out);
            else sc[k] = x;
        }
        if (Object.keys(sc).length) out.push({ path: p, rec: sc });
    }
    return out;
}

/** group is the text of the template's first group whose name starts with name. */
function group(tpl, name) {
    const i = tpl.indexOf(`<group name="${name}`);
    return i < 0 ? '' : tpl.slice(i, tpl.indexOf('</group>', i));
}

/** slot is the record of slot n in out. */
const slot = (out, n, key = 'slot') => records(out).find(x => x.rec[key] === n);

// ------------------------------------------------------------- the fix

test('a blank line in one section, its lines past it up to the next section: they are that section\'s (#769)', withEngine(async (t, bridge) => {
    const s = `Slot 1
  Status: ok
  Model: XR-100

  Temp: 41
  Fan: 3200
Slot 2
  Status: failed
  Model: XR-200
  Temp: 55
  Fan: 4100
Slot 3
  Status: ok
  Model: XR-300
  Temp: 47
  Fan: 3900
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    const out = JSON.stringify(outs[0]);
    assert.equal(slot(outs[0], 1).rec.temp, 41, `${tpl}\n${out}`);
    assert.equal(slot(outs[0], 1).rec.fan, 3200, `${tpl}\n${out}`);
    assert.equal(slot(outs[0], 2).rec.temp, 55, `${tpl}\n${out}`);
    assert.equal(slot(outs[0], 2).rec.fan, 4100, `${tpl}\n${out}`);
}));

test('sections past a blank line into other lines each: each keeps its own (#769)', withEngine(async (t, bridge) => {
    const s = `Module 1
  State: up

  Temp: 41
Module 2
  State: down

  Voltage: 12
Module 3
  State: up
Module 4
  State: up
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    const out = JSON.stringify(outs[0]);
    assert.equal(slot(outs[0], 1, 'module').rec.temp, 41, `${tpl}\n${out}`);
    assert.equal(slot(outs[0], 2, 'module').rec.voltage, 12, `${tpl}\n${out}`);
    assert.equal(slot(outs[0], 3, 'module').rec.temp, undefined, `${tpl}\n${out}`);
}));

// The fix and its look-alike in one: the earlier sections go on, and a
// footer after the last section, at the top level, stays out of it.
const FOOTERS = [
    ['Total 2 slots', null],
    ['Temp: 43', 'temp'],
];
for (const [foot, key] of FOOTERS) {
    test(`a footer after the last section stays out of it, the sections before it go on: "${foot.trim()}" (#769)`, withEngine(async (t, bridge) => {
        const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed
  Temp: 40
Slot 3
  Status: ok
  Temp: 44

${foot}
`;
        const { tpl, r, outs } = await run(bridge, [s]);
        passed(tpl, r);
        const out = JSON.stringify(outs[0]);
        assert.equal(slot(outs[0], 1).rec.temp, 41, `${tpl}\n${out}`);
        assert.equal(slot(outs[0], 2).rec.temp, 40, `${tpl}\n${out}`);
        assert.deepEqual(Object.keys(slot(outs[0], 3).rec).sort(), ['slot', 'status', 'temp'], `${tpl}\n${out}`);
        assert.equal(slot(outs[0], 3).rec.temp, 44, `${tpl}\n${out}`);
        if (key) assert.ok(records(outs[0]).some(x => x.rec.slot === undefined && x.rec[key] !== undefined), `${tpl}\n${out}`);
    }));
}

test('a "|" table past a blank line in one section, up to the next: the section\'s (#769)', withEngine(async (t, bridge) => {
    const s = `Slot 1
  Status: ok

  +------+-------+
  | Port | Speed |
  +------+-------+
  | 1    | 10G   |
  | 2    | 25G   |
  +------+-------+
Slot 2
  Status: failed
Slot 3
  Status: ok
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    const out = outs[0];
    const top = Array.isArray(out) ? out[0] : out;
    assert.ok(Array.isArray(top.slot) && top.slot.length === 3, `${tpl}\n${JSON.stringify(out)}`);
    assert.ok(/10G/.test(JSON.stringify(top.slot[0])) && /25G/.test(JSON.stringify(top.slot[0])), `${tpl}\n${JSON.stringify(out)}`);
}));

// ------------------------------------------------------------- guards

// Look-alike: after the last section, past a blank line, a line at the
// sections' indent with the label of a line past a blank line in an
// earlier section. By position it is the last section's line or a
// footer; nothing tells them apart, so the old reading stays (the line
// isn't read into the last section). (Where every section goes on into
// lines led by the same word, #687's rule reads them in, as before.)
test('a line after the last section repeating a line past the blank keeps the old reading (guard, #769)', () => {
    for (const tail of ['\n  Fan: 3\n\n  Temp: 43\n', 'Slot 3\n  Status: ok\n\n  Temp: 43\n']) {
        const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed
${tail}`;
        const tpl = gc.heuristicTemplate(list([s]));
        assert.ok(!/Temp/.test(group(tpl, 'slot')), `${JSON.stringify(tail)}\n${tpl}`);
    }
});

// Look-alike: deeper lines past a blank line after the last section (an
// indented footer, or the last section's own lines) can't be told apart
// by position. They keep base's reading, and so do the sections before
// it of the same start: reading those in while the last one's stay out
// could leave a draft that was loud silent instead (#769 fuzzer).
test('deeper lines past a blank line after the last section: no section of that start goes on (guard, #769)', () => {
    for (const tail of ['\n  Total slots: 2\n', '\n  Fan: 3\n']) {
        const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed
${tail}`;
        const tpl = gc.heuristicTemplate(list([s]));
        assert.ok(!/Temp|Total|Fan/.test(group(tpl, 'slot')), `${JSON.stringify(tail)}\n${tpl}`);
    }
    const u = `Unit 1
    Temp: 150
    Fan: 152

    Uptime: 160
Unit 2
    Temp: 164
    Fan: 166

    Fan: 171

Unit 3
    Temp: 176
    Fan: 177

    Errors: 184
`;
    const tpl = gc.heuristicTemplate(list([u]));
    assert.ok(!/Uptime|Errors/.test(group(tpl, 'unit')), tpl);
});

// Look-alike: a legend after the last section, indented, of lines that
// aren't label lines: a row pattern past the blank could read it, so the
// old reading stays.
test('an indented legend after the last section keeps the old reading (guard, #769)', () => {
    const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed

  ok - fine
  bad - broken
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(!/Temp/.test(group(tpl, 'slot')), tpl);
});

// Look-alike: a banner or a header past the blank line, as in #687.
test('a decoration banner past the blank line before the next section never joins it (guard, #769)', () => {
    const s = `Slot 1
  Status: ok

  ********** FIA-1 **********
Slot 2
  Status: failed
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(!/FIA|\*\*/.test(group(tpl, 'slot')), tpl);
});

// Look-alike: a closing footer led by the start's word ("Slot summary: 1
// failed") isn't the next section: it heads no deeper lines. A run past
// the blank line that ends at it is a footer's, so the old reading stays
// (review of #1006).
test('a footer line led by the start\'s word doesn\'t end a run: the indented line above it stays out (guard, #769)', () => {
    const one = `Slot 1
  Status: ok
  Temp: 41
Slot 2
  Status: failed
  Temp: 55

  Total slots: 2
Slot summary: 1 failed
`;
    const two = `Slot 1
  Status: ok
  Temp: 40
Slot 2
  Status: ok
  Temp: 44
Slot 3
  Status: ok
  Temp: 47

  Total slots: 3
Slot summary: 0 failed
`;
    for (const samples of [[one], [one, two]]) {
        const tpl = gc.heuristicTemplate(list(samples));
        assert.ok(!/Total/.test(group(tpl, 'slot')), tpl);
    }
    const ifs = `Interface Gi0/1
  Status: up
  MTU: 1500
Interface Gi0/2
  Status: down
  MTU: 9000

  Errors in last hour: 0
Interface totals: 2 up 0 down
`;
    const tpl = gc.heuristicTemplate(list([ifs]));
    assert.ok(!/Errors/.test(group(tpl, 'interface')), tpl);
});

// Look-alike: a summary block led by the start's word, with deeper lines
// of its own ("Slot summary:" over "  failed: 1"), heads deeper lines like
// a section but isn't laid out as one: its first line isn't the sections'
// first line. A run ending at it is a footer's, and no section of that
// start goes on (the indented "Total slots" stays out of slot 2).
test('a summary block led by the start\'s word, laid out unlike the sections, ends no run (guard, #769)', () => {
    const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed
  Temp: 55

  Total slots: 2
Slot summary:
  failed: 1
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(!/Total/.test(group(tpl, 'slot')), tpl);
});

// Look-alike: a block led by the start's word and laid out as a section
// ("Slot summary" over "  Status: 1 failed") can't be told from a real
// last section by layout, and the deeper lines past a blank line before it
// may be an indented footer ("  Total slots: 2"). So no run may end at the
// last section of its start in a sample: the footer keeps base's reading
// (c1–c4 of review r1006b; c3 was loud on /64).
const LASTBLOCK = [
    ['lone section', 'slot', `Slot 1
  Status: ok
  Temp: 41

  Total slots: 1
Slot totals
  Status: ok
  Temp: 41
`],
    ['last of two', 'slot', `Slot 1
  Status: ok
  Temp: 41
Slot 2
  Status: failed
  Temp: 55

  Total slots: 2
Slot summary
  Status: 1 failed
`],
    ['loud on /64', 'card', `Card 1
    Temp: 139
    Fan: 144
    Voltage: 147

    Voltage: 151
    Status: 157

Card 2
    Temp: 163
    Fan: 170
    Voltage: 171

    Voltage: 178
    Status: 185
Card 3
    Temp: 186
    Fan: 188
    Voltage: 195

    Total cards: 200
Card summary:
    Temp: 204
`],
    ['interfaces', 'interface', `Interface Gi0/1
  Status: up
  MTU: 1500
Interface Gi0/2
  Status: down
  MTU: 9000

  Total interfaces: 2
Interface summary
  Status: 1 up, 1 down
`],
];
for (const [name, start, s] of LASTBLOCK) {
    test(`an indented footer above a block led by the start's word, laid out as a section, stays out of the section before it: ${name} (guard, #769)`, () => {
        const tpl = gc.heuristicTemplate(list([s]));
        assert.ok(!/Total/.test(group(tpl, start)), tpl);
    });
}

// The same rule, its cost: with two sections in a sample, the first's
// lines past a blank line run up to the last section, so it keeps base's
// reading (the test above, with a third section, goes on).
test('a blank line in the first of two sections: base\'s reading (guard, #769)', () => {
    const s = `Slot 1
  Status: ok

  Temp: 41
Slot 2
  Status: failed
  Temp: 55
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(!/Temp/.test(group(tpl, 'slot')), tpl);
});

// Lines that aren't label lines key by layout alone: a run ends at the
// next section where both first lines aren't label lines, whatever their
// words ("up 1500" under one port, "down 1500" under the next).
test('first lines that aren\'t label lines match by layout, not words (#769)', () => {
    for (const w of ['down', 'up']) {
        const s = `Port 1
  up 1500
  Speed: 1000

  Errors: 3
Port 2
  ${w} 1500
  Speed: 100
Port 3
  up 1500
  Speed: 10
`;
        const tpl = gc.heuristicTemplate(list([s]));
        assert.ok(/Errors/.test(group(tpl, 'port')), `${w}\n${tpl}`);
    }
});

// ------------------------------------------------------------- known limits

// A lone section (or the last one) past a blank line: its lines and a
// footer look alike by position (#769). Twin: generate-label-section's
// "a lone section past a blank line keeps base's reading" and "a footer
// after a lone section in each sample doesn't join it".
test('a lone section\'s lines past a blank line are its own (#769)', { todo: 'known limit: a footer after the section looks the same by position' }, () => {
    const s = `Slot 1
  Status: ok

  Temp: 41
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(/Temp/.test(group(tpl, 'slot')), tpl);
});

// An indented footer in a new input that repeats a label of the lines
// past a blank line (the samples had none): by position it is the last
// section's line, so it lands in the last record. Nothing in the samples
// tells them apart (review of #1006, finding B). Since r1006b only where a
// sample has three or more sections (with two, none goes on, so this
// footer stays out). Twin: "deeper lines past
// a blank line after the last section: no section of that start goes on"
// (the same footer in a sample keeps the old reading).
test('an unseen indented footer repeating a label past the blank stays out of the last record (#769)', { todo: 'known limit: positions alone can\'t tell an unseen footer from the last section\'s lines' }, withEngine(async (t, bridge) => {
    const s = `Unit 1
  Temp: 131

  Voltage: 132
Unit 2
  Temp: 134
Unit 3
  Temp: 136
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(/Voltage/.test(group(tpl, 'unit')), tpl);
    const unseen = `Unit 1
  Temp: 142

Unit 2
  Temp: 145
Unit 3
  Temp: 147

  Voltage: 148
`;
    const r = await gc.checkCandidate(bridge, { samples: list([unseen]) }, tpl, { generator: 'heuristic' });
    const u3 = records(r.samples[0].output).find(x => x.rec.unit === 3);
    assert.ok(u3 && !('voltage' in u3.rec), JSON.stringify(r.samples[0].output));
}));
