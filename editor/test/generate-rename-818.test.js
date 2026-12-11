// Tests for the Generate heuristic (#818), rename leftovers of #817:
// the word order of "#" ("# Port" counts ports, "Port #" numbers one),
// one-space header cells with a column after them ("Down Mbps Vlan"), a
// "#" alone on a stacked header line, a header read as data ("Port #2"),
// cells of "#" only ("# #"), and a repeated unit word ("Bytes Bytes").
// Gate 1 fails rather than pass with two columns under one name.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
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

async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r };
}

/** leaves is every [key, value] of a parse's output. */
function leaves(x, out = []) {
    if (Array.isArray(x)) x.forEach(y => leaves(y, out));
    else if (x && typeof x === 'object') Object.entries(x).forEach(([k, v]) => (v && typeof v === 'object' ? leaves(v, out) : out.push([k, v])));
    return out;
}

const num = v => (/^\d+$/.test(v) ? Number(v) : v);

/**
 * table: a sample of a space-aligned table (gap spaces between columns
 * at least), or a framed "|" table, with a "Name" column first; rows are
 * [name, ...values], one per header cell.
 */
function table(id, cells, rows, pipe, gap = 3) {
    const all = [['Name', ...cells], ...rows];
    const w = all[0].map((_, k) => Math.max(...all.map(r => r[k].length)) + gap);
    if (!pipe) return { cells, rows, s: sample(id, all.map(r => r.map((x, k) => x.padEnd(w[k])).join('').trimEnd())) };
    const rule = `+${w.map(n => '-'.repeat(n - gap + 2)).join('+')}+`;
    const line = r => `| ${r.map((x, k) => x.padEnd(w[k] - gap)).join(' | ')} |`;
    return { cells, rows, s: sample(id, [rule, line(all[0]), rule, ...rows.map(line), rule]) };
}

/** build: tables of the given header cells, one row each, unique values. */
function build(heads, pipe, gap) {
    let v = 100;
    return heads.map((cells, i) => table(`s${i}`, cells, [[`edge-${i}`, ...cells.map(() => String(v++))]], pipe, gap));
}

/**
 * oneSpellingPerName: gate 1 fails, or across all samples each field
 * holds the values of one header spelling only (values are unique, so a
 * value names its cell): no two different columns under one name.
 * joins: spellings that may share a name (one column, renamed).
 */
async function oneSpellingPerName(bridge, tables, joins = []) {
    const samples = tables.map(x => x.s);
    const { tpl, r } = await run(bridge, samples);
    if (!r.gate1.passed) return { loud: true, tpl };
    const spellOf = new Map();
    const canon = c => {
        const j = joins.find(g => g.includes(c));
        return (j ? j[0] : c).toLowerCase();
    };
    tables.forEach(x => x.rows.forEach(row => x.cells.forEach((c, k) => spellOf.set(String(num(row[k + 1])), canon(c)))));
    const byName = new Map();
    r.samples.forEach(sm => leaves(sm.output).forEach(([k, v]) => {
        const sp = spellOf.get(String(v));
        if (sp === undefined) return;
        if (!byName.has(k)) byName.set(k, new Set());
        byName.get(k).add(sp);
    }));
    byName.forEach((sps, k) => assert.equal(sps.size, 1, `${k} holds ${[...sps].join(' and ')}\n${tpl}\n${samples.map(s => s.text).join('\n')}\n${JSON.stringify(r.samples.map(x => x.output))}`));
    return { loud: false, tpl };
}

const LAYOUTS = [[false, 1], [false, 2], [false, 3], [true, 1], [true, 3]];
const layoutName = (pipe, gap) => (pipe ? `| table, ${gap}-space pad` : `${gap}-space gaps`);

function sweep(title, heads, joins, layouts = LAYOUTS) {
    for (const order of ['as given', 'reversed']) {
        for (const [pipe, gap] of layouts) {
            const hs = order === 'reversed' ? [...heads].reverse() : heads;
            test(`${title}: ${hs.map(h => `[${h.join(' | ')}]`).join(' + ')}, ${layoutName(pipe, gap)} (#818)`, withEngine(async (t, bridge) => {
                await oneSpellingPerName(bridge, build(hs, pipe, gap), joins);
            }));
        }
    }
}

// Item 1: the word order of "#" is a distinction: "# Port" (a count of
// ports) and "Port #" (a port's number) are two columns.
for (const heads of [
    [['# Port', 'Vlan'], ['Port #', 'Vlan']],
    [['#Port', 'Vlan'], ['Port#', 'Vlan']],
    [['# Ent', 'Vlan'], ['Ent #', 'Vlan']],
    [['# Ent', 'Ent #', 'Vlan'], ['Ent #', 'Vlan'], ['# Ent', 'Vlan']],
    [['Ent #', '# Ent', 'Vlan'], ['# Ent', 'Vlan'], ['Ent #', 'Vlan']],
    [['Num Ent', 'Vlan'], ['Ent #', 'Vlan']],
    [['# Ent', 'Vlan'], ['Ent No', 'Vlan']],
]) sweep('a "#" before the words is another column than one after them', heads);

test('"# Port" and "Port #" keep names of their own (#818 item 1)', () => {
    const n = h => gc.heuristicTemplate([sample('a', [`Name      ${h.padEnd(10)}Vlan`, 'edge-a    12        10', 'edge-b    40        20'])]);
    assert.match(n('# Port'), /\{\{ nr_port \|/);
    assert.match(n('Port #'), /\{\{ port_nr \|/);
    assert.match(n('#Port'), /\{\{ nr_port \|/);
    assert.match(n('Port#'), /\{\{ port_nr \|/);
});

// Look-alikes with "#" in the same place still name one column: a
// "No" or "Num" where the "#" is (#800).
for (const [ca, cb] of [['# Ent', 'Num Ent'], ['Port #', 'Port No'], ['Seq #', 'Seq Num'], ['#Port', '# Port']]) {
    test(`a "#" and a "No" in the same place still name one column: ${ca} and ${cb} (#818 guard)`, withEngine(async (t, bridge) => {
        const s = [
            sample('a', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${ca.padEnd(10)}`.trimEnd(), `${'edge-a'.padEnd(10)}${'up'.padEnd(8)}12`, `${'edge-b'.padEnd(10)}${'up'.padEnd(8)}40`]),
            sample('b', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${cb.padEnd(10)}`.trimEnd(), `${'edge-c'.padEnd(10)}${'up'.padEnd(8)}7`, `${'edge-d'.padEnd(10)}${'up'.padEnd(8)}9`]),
        ];
        const { tpl, r } = await run(bridge, s);
        assert.equal(r.gate1.passed, true, tpl);
        const vals = r.samples.flatMap(x => leaves(x.output).filter(([k]) => /nr|no|num/.test(k)).map(([, v]) => v));
        assert.deepEqual(vals, [12, 40, 7, 9], tpl);
    }));
}

// Item 3: a one-space header cell with more words than columns under it.
// A unit word stays with the word before it ("Down Mbps" over one
// value, then "Vlan"), as it does at two spaces: another column than
// "Down".
for (const heads of [
    [['Up', 'Vlan'], ['Up Kbps', 'Vlan']],
    [['Down', 'Vlan'], ['Down Mbps', 'Vlan']],
    [['Down', 'Vlan'], ['Down (kbps)', 'Vlan']],
    [['Up Rate', 'Vlan'], ['Up Rate (kbps)', 'Vlan']],
    [['Rx', 'Vlan'], ['Rx Bytes', 'Vlan']],
]) sweep('a unit after a direction word is another column, one space or more', heads);

// "Rate" and "Rate (kbps)" are one column at two spaces (#817 guard); at
// one space too.
sweep('a unit after a plain word is one column at any gap', [['Rate', 'Vlan'], ['Rate (kbps)', 'Vlan']], [['Rate', 'Rate (kbps)']]);

test('a unit word one space after its word stays with it: "Down Mbps Vlan" is down_mbps and vlan (#818 item 3)', () => {
    const tpl = gc.heuristicTemplate([sample('a', ['Name   Down Mbps Vlan', 'edge-0 102       103', 'edge-1 104       105'])]);
    assert.match(tpl, /\{\{ down_mbps \|/, tpl);
    assert.match(tpl, /\{\{ vlan \|/, tpl);
    assert.doesNotMatch(tpl, /mbps_vlan/, tpl);
});

// One-space cells whose words over no data could be either column's:
// never two columns under one name.
for (const heads of [
    [['Port # Ch', 'Vlan'], ['Port Ch', 'Vlan']],
    [['Port # Ch', 'Vlan'], ['Port #', 'Vlan']],
    [['Port Ch', 'Vlan'], ['Port', 'Vlan']],
    [['Port', 'Ch Vlan'], ['Port', 'Vlan']],
    [['Port # Ch', 'Vlan'], ['Port', 'Ch Vlan'], ['Port #', 'Vlan']],
]) sweep('a one-space cell over fewer columns never mixes', heads);
// The same header words, cells grouped otherwise by each sample's rows:
// two tables, never one renamed. (With one space between columns the
// two header lines are the same text, so no header word tells them
// apart; both samples read "Ch" by where the rows put it, a leftover.)
sweep('the same header words grouped otherwise are no rename', [['Port Ch', 'Vlan'], ['Port', 'Ch Vlan']], [], LAYOUTS.filter(([pipe, gap]) => pipe || gap > 1));

// Item 5: a "#" alone on a stacked header line is the column's.
function stacked(markAbove, rows0, rows1) {
    const hdr = 'Name     Port   Vlan';
    const mark = '         #';
    return [
        sample('a', markAbove ? [mark, hdr, ...rows0] : [hdr, mark, ...rows0]),
        sample('b', [hdr, ...rows1]),
    ];
}
for (const above of [false, true]) {
    for (const order of ['as given', 'reversed']) {
        test(`a "#" alone on a stacked header line ${above ? 'above' : 'under'} "Port" is never read as plain "Port", ${order} (#818 item 5)`, withEngine(async (t, bridge) => {
            let s = stacked(above, ['edge-0   100    101', 'edge-1   102    103'], ['edge-2   104    105', 'edge-3   106    107']);
            if (order === 'reversed') s = [s[1], s[0]];
            const { tpl, r } = await run(bridge, s);
            if (!r.gate1.passed) return;
            const marked = s.findIndex(x => x.name === 'a');
            const portOf = new Map();
            r.samples.forEach((sm, i) => leaves(sm.output).forEach(([k, v]) => {
                if ([100, 102].includes(v) || [104, 106].includes(v)) {
                    const want = (i === marked) === [100, 102].includes(v);
                    assert.ok(want, `${k}=${v} read in the other sample\n${tpl}`);
                    if (!portOf.has(k)) portOf.set(k, new Set());
                    portOf.get(k).add(i === marked ? 'mark' : 'plain');
                }
            }));
            portOf.forEach((x, k) => assert.equal(x.size, 1, `${k} holds Port # and Port\n${tpl}\n${JSON.stringify(r.samples.map(y => y.output))}`));
        }));
    }
}

test('a "#" alone on a stacked header line names the column under it: Port over # is port_nr (#818 item 5)', withEngine(async (t, bridge) => {
    const s = [sample('a', ['Name     Port   Vlan', '         #', 'edge-0   100    101', 'edge-1   102    103'])];
    const { tpl, r } = await run(bridge, s);
    assert.match(tpl, /\{\{ port_nr \|/, tpl);
    assert.equal(r.gate1.passed, true, tpl);
}));

test('a rule line of "#" runs under a header is still a rule (#818 guard)', withEngine(async (t, bridge) => {
    const s = [sample('a', ['Name     Port   Vlan', '######## ###### ####', 'edge-0   100    101', 'edge-1   102    103'])];
    const { tpl, r } = await run(bridge, s);
    assert.match(tpl, /\{\{ port \|/, tpl);
    assert.equal(r.gate1.passed, true, tpl);
}));

// Item 2: "Port #2" (a header read as data) against "Port #"; cells of
// "#" only.
for (const heads of [
    [['Port #2', 'Vlan'], ['Port #', 'Vlan']],
    [['# #', 'Vlan'], ['#', 'Vlan']],
    [['##', 'Vlan'], ['#', 'Vlan']],
]) sweep('a "#" header read as data or of "#" only never mixes', heads);

// Item 4: a word said twice is no unit of itself.
for (const heads of [
    [['Bytes Bytes', 'Vlan'], ['Bytes', 'Vlan']],
    [['Rx Bytes Bytes', 'Vlan'], ['Rx Bytes', 'Vlan']],
    [['Mtu Bytes Bytes', 'Vlan'], ['Mtu Bytes', 'Vlan']],
]) sweep('a repeated unit word is another column', heads);

// A unit word after a plain word, said once, is still less said (#800).
sweep('a unit word said once still joins', [['Mtu', 'Vlan'], ['Mtu (bytes)', 'Vlan']], [['Mtu', 'Mtu (bytes)']]);

// Item 6: "#" spellings that clash in one header are numbered in sorted
// order ("Port #" before "Port#"), whatever the samples' order.
test('clashing "#" spellings get the same names in any sample order (#818 item 6)', withEngine(async (t, bridge) => {
    const a = sample('a', ['Name     Port#   Port #   Vlan', 'edge-a   12      5        10']);
    const b = sample('b', ['Name     Port #   Vlan', 'edge-c   7        30']);
    const c = sample('c', ['Name     Port#   Vlan', 'edge-e   8       40']);
    const want = { 12: 'port_nr_nr2', 5: 'port_nr_nr1', 7: 'port_nr_nr1', 8: 'port_nr_nr2' };
    for (const order of [[a, b, c], [c, b, a], [b, a, c], [c, a, b]]) {
        const { tpl, r } = await run(bridge, order);
        // (Sample a's line: "Port#" then "Port #".)
        assert.match(tpl, /\{\{ port_nr_nr2 [^\n]*\{\{ port_nr_nr1 /, `${order.map(x => x.name)}\n${tpl}`);
        assert.doesNotMatch(tpl, /\{\{ port_nr_nr1 [^\n]*\{\{ port_nr_nr2 /, `${order.map(x => x.name)}\n${tpl}`);
        if (!r.gate1.passed) continue;
        r.samples.forEach(sm => leaves(sm.output).forEach(([k, v]) => {
            if (want[v]) assert.equal(k, want[v], `${order.map(x => x.name)}\n${tpl}`);
        }));
    }
}));

// Value kinds never keep two columns of one layout apart (#809): "Port#"
// over numbers and "#Port" over "-" are two tables, and a line of one
// would read an unseen row of the other (a "-" under Port#'s Vlan).
test('two "#" spellings at the same widths are not kept apart by their values\' kinds (#818, #809)', withEngine(async (t, bridge) => {
    for (const [x, y] of [['Port#', '#Port'], ['Port #', '# Port'], ['Ent #', '# Ent']]) {
        const w = Math.max(x.length, y.length) + 3;
        const s = [
            sample('a', [`Name      ${x.padEnd(w)}Vlan`, `edge-a    ${'12'.padEnd(w)}300`, `edge-b    ${'40'.padEnd(w)}301`]),
            sample('b', [`Name      ${y.padEnd(w)}Vlan`, `edge-c    ${'7'.padEnd(w)}-`, `edge-d    ${'9'.padEnd(w)}-`]),
        ];
        const { tpl, r } = await run(bridge, s);
        if (!r.gate1.passed) continue;
        // (Passing: an unseen row of either sample's header is read under its own name.)
        for (const [i, h, f] of [[0, x, /^port#|^port #|^ent #/i], [1, y, /^#/]]) {
            const unseen = { name: 'u', text: [`Name      ${h.padEnd(w)}Vlan`, `edge-u    ${'55'.padEnd(w)}${i ? '302' : '-'}`].join('\n') + '\n' };
            const ru = await gc.checkCandidate(bridge, { samples: [unseen] }, tpl, { generator: 'heuristic' });
            const want = gc.heuristicTemplate([s[i]]).match(/\{\{ (\w*nr\w*) /)[1];
            leaves(ru.samples[0].output).forEach(([k, v]) => {
                if (v === 55) assert.equal(k, want, `${h} (${f})\n${tpl}\n${unseen.text}`);
            });
        }
    }
}));

// The same header words over a "#" line in one sample only, or grouped
// into other columns: value kinds never keep the two tables apart.
test('the same header words, with "#" under one or grouped otherwise, are not kept apart by kinds (#818, #809)', withEngine(async (t, bridge) => {
    const cases = [
        [['Name     Port Vlan', '         #', 'e30      7    n/a', 'e31      0    1234567'], ['Name     Port Vlan', 'e32      1234567 n/a', 'e33      1234567 1234567'], 'Name     Port Vlan\ne37      55   -\n', 'port'],
        [['Name       Port #2   Vlan', 'e5250      n/a       n/a', 'e5251      1234567   n/a'], ['Name       Port #   Vlan', 'e5252      12345    300', 'e5253      12345    0'], 'Name       Port #2   Vlan\ne5254      55        0\n', 'port_nr2'],
        [['         #', 'Name     Port Vlan', 'e470     1234567 300', 'e471     1234567 12345'], ['Name     Port Vlan', 'e472     12345   -', 'e473        7    -'], '         #\nName     Port Vlan\ne474       55    -\n', 'nr_port'],
        [['Name       Port Ch   Vlan', 'e4770      -         42', 'e4771      -         42'], ['Name       Port   Ch Vlan', 'e4772      12345  0', 'e4773      0      0'], 'Name       Port Ch   Vlan\ne4774      55        12345\n', 'port_ch'],
    ];
    for (const [a, b, unseen, want] of cases) {
        const s = [sample('a', a), sample('b', b)];
        const { tpl, r } = await run(bridge, s);
        if (!r.gate1.passed) continue;
        const ru = await gc.checkCandidate(bridge, { samples: [{ name: 'u', text: unseen }] }, tpl, { generator: 'heuristic' });
        leaves(ru.samples[0].output).forEach(([k, v]) => {
            if (v === 55) assert.equal(k, want, `${tpl}\n${unseen}`);
        });
    }
}));

// A word with "/" ("Admin/Oper", "Up/Down") is no unit: it stays the
// column the rows put it over, as on base (#818 review).
test('a one-space "x/y" header word is no unit: "Port Admin/Oper Vlan" keeps port (#818 review)', () => {
    const tpl = gc.heuristicTemplate([sample('a', ['Name   Port Admin/Oper Vlan', 'edge-0 1                3', 'edge-1 2                4'])]);
    assert.doesNotMatch(tpl, /port_admin_oper/, tpl);
    assert.match(tpl, /\{\{ port \|/, tpl);
});
