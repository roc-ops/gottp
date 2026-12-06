// Tests for editor/js/ttp-folding.js: the Template pane folds by TTP tags
// and lists its groups (#615). Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const F = require('../js/ttp-folding.js');
const gc = require('../js/generate-core.js');

const lines = (...ls) => ls.join('\n');
// folds as [start, end] or [start, end, kind] tuples, for short asserts.
const folds = text => F.foldingRanges(text).map(f => (f.kind ? [f.start, f.end, f.kind] : [f.start, f.end]));
// The symbol tree as nested [name, path, children?] tuples.
const tree = syms => syms.map(s => (s.children.length ? [s.name, s.path, tree(s.children)] : [s.name, s.path]));

test('a group folds from its tag to the line before </group>', () => {
    const t = lines(
        '<group name="interfaces">',          // 1
        'interface {{ name }}',                // 2
        ' description {{ desc | ORPHRASE }}',  // 3
        '</group>',                            // 4
    );
    assert.deepEqual(folds(t), [[1, 3]]);
});

test('nested groups fold inside their parent, flush-left or indented', () => {
    const t = lines(
        '<template>',                          // 1
        '<group name="interfaces">',           // 2
        'interface {{ name }}',                // 3
        '<group name="ipv4">',                 // 4
        ' ip address {{ ip }} {{ mask }}',     // 5
        '</group>',                            // 6
        '  <group name="vrrp*">',              // 7
        ' vrrp {{ id }} ip {{ vip }}',         // 8
        '  </group>',                          // 9
        '</group>',                            // 10
        '</template>',                         // 11
    );
    assert.deepEqual(folds(t), [[1, 10], [2, 9], [4, 5], [7, 8]]);
    assert.deepEqual(tree(F.groupSymbols(t)), [
        ['interfaces', 'interfaces', [['ipv4', 'interfaces.ipv4'], ['vrrp*', 'interfaces.vrrp']]],
    ]);
});

test('every paired TTP tag folds: input, output, vars, lookup, macro, doc, extend, any name', () => {
    const t = lines(
        '<doc>',             // 1
        'About <group> tags', // 2
        '</doc>',            // 3
        '<vars>',            // 4
        'hostname="x"',      // 5
        '</vars>',           // 6
        '<macro>',           // 7
        'def f(data):',      // 8
        '    return data < 3 and data > 1', // 9
        '</macro>',          // 10
        '<lookup name="aux" load="csv">', // 11
        'a,b',               // 12
        '1,2',               // 13
        '</lookup>',         // 14
        '<input name="x">',  // 15
        'R1#show run',       // 16
        '</input>',          // 17
        '<output>',          // 18
        'returner="terminal"', // 19
        '</output>',         // 20
        '<extend template="t.txt">', // 21
        'x',                 // 22
        '</extend>',         // 23
        '<anything>',        // 24
        'y',                 // 25
        '</anything>',       // 26
    );
    assert.deepEqual(folds(t), [[1, 2], [4, 5], [7, 9], [11, 13], [15, 16], [18, 19], [21, 22], [24, 25]]);
});

test('the heuristic\'s flush-left route template folds at its tags, not at the legend\'s indentation', () => {
    const route = lines(
        'Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP',
        '       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area',
        '       N1 - OSPF NSSA external type 1, N2 - OSPF NSSA external type 2',
        '       E1 - OSPF external type 1, E2 - OSPF external type 2',
        '       i - IS-IS, su - IS-IS summary, L1 - IS-IS level-1, L2 - IS-IS level-2',
        '       ia - IS-IS inter area, * - candidate default, U - per-user static route',
        '       o - ODR, P - periodic downloaded static route, H - NHRP, l - LISP',
        '       + - replicated route, % - next hop override',
        '',
        'Gateway of last resort is 192.0.2.254 to network 0.0.0.0',
        '',
        'S*    0.0.0.0/0 [1/0] via 192.0.2.254',
        '      198.51.100.0/24 is variably subnetted, 2 subnets, 2 masks',
        'C        198.51.100.0/30 is directly connected, GigabitEthernet0/0',
        'L        198.51.100.1/32 is directly connected, GigabitEthernet0/0',
        'O        203.0.113.0/24 [110/2] via 198.51.100.2, 00:01:02, GigabitEthernet0/0',
        '',
    );
    const tpl = gc.heuristicTemplate([route]);
    const tl = tpl.split('\n');
    const opens = [];
    const expected = [];
    tl.forEach((l, i) => {
        const open = /^<(group|lookup|vars|doc)\b/.exec(l);
        if (open && !/\/>$/.test(l)) opens.push({ name: open[1], line: i + 1 });
        const close = /^<\/(group|lookup|vars|doc)>/.exec(l);
        if (close) {
            const o = opens.pop();
            assert.equal(o.name, close[1], tpl);
            if (i + 1 - 1 > o.line) expected.push([o.line, i]);
        }
    });
    assert.ok(expected.length >= 3, tpl);
    expected.sort((a, b) => a[0] - b[0] || b[1] - a[1]);
    assert.deepEqual(folds(tpl), expected, tpl);
    // The legend's indented lines don't fold on their own: every fold
    // starts at a tag.
    F.foldingRanges(tpl).forEach(f => assert.match(tl[f.start - 1], /^<[a-z]/, `${f.start}: ${tl[f.start - 1]}`));
    // Only groups are symbols; the void group has no name. (The routes are
    // one code-column group since #605.)
    const names = F.groupSymbols(tpl).map(s => s.name);
    assert.ok(names.includes('<group>') && names.includes('info') && names.includes('routes*'), names.join(','));
});

test('a multi-line comment folds as a comment, through its --> line', () => {
    const t = lines(
        '<!--',              // 1
        'notes',             // 2
        '-->',               // 3
        '<!-- one line -->', // 4
        '<group name="a">',  // 5
        'x {{ x }}',         // 6
        '</group>',          // 7
    );
    assert.deepEqual(folds(t), [[1, 3, 'comment'], [5, 6]]);
});

test('#region and #endregion comments fold as a region, nested regions too', () => {
    const t = lines(
        '<!-- #region routes -->',    // 1
        '<group name="a">',           // 2
        'x {{ x }}',                  // 3
        '</group>',                   // 4
        '<!-- #region inner -->',     // 5
        'y',                          // 6
        '<!-- #endregion -->',        // 7
        '<!-- #endregion -->',        // 8
        '<!-- #endregion stray -->',  // 9
    );
    assert.deepEqual(folds(t), [[1, 8, 'region'], [2, 3], [5, 7, 'region']]);
});

test('self-closing tags don\'t fold and don\'t open anything', () => {
    const t = lines(
        '<group name="a">',              // 1
        '<extend template="x.txt"/>',    // 2
        '<input load="text" />',         // 3
        'x {{ x }}',                     // 4
        '</group>',                      // 5
    );
    assert.deepEqual(folds(t), [[1, 4]]);
});

test('tags inside {{ }} and inside comments are ignored', () => {
    const t = lines(
        '<group name="a">',                         // 1
        'x {{ x | re("<group>") }} {{ y | contains("</group>") }}', // 2
        '<!-- <group name="b"> -->',                // 3
        '<!--',                                     // 4
        '</group>',                                 // 5
        '-->',                                      // 6
        'z {{ z }}',                                // 7
        '</group>',                                 // 8
    );
    assert.deepEqual(folds(t), [[1, 7], [4, 6, 'comment']]);
    assert.deepEqual(tree(F.groupSymbols(t)), [['a', 'a']]);
});

test('a group opened and closed on one line doesn\'t fold but is a symbol', () => {
    const t = lines(
        '<group name="a">x {{ x }}</group>', // 1
        '<group name="b">',                  // 2
        '</group>',                          // 3
    );
    assert.deepEqual(folds(t), []);
    assert.deepEqual(tree(F.groupSymbols(t)), [['a', 'a'], ['b', 'b']]);
});

test('unbalanced text: a stray close is ignored, an unclosed open is dropped, a mismatched close pops to its match', () => {
    // Stray </group> and </doc> before anything is open.
    assert.deepEqual(folds(lines('</group>', '<group name="a">', 'x', '</group>', '</doc>')), [[2, 3]]);
    // An unclosed open tag at the end is dropped; its closed child stays.
    assert.deepEqual(folds(lines('<group name="a">', '<group name="b">', 'x', '</group>', 'y')), [[2, 3]]);
    assert.deepEqual(tree(F.groupSymbols(lines('<group name="a">', '<group name="b">', 'x', '</group>', 'y'))), [['b', 'a.b']]);
    // A sample line's <cr> opens a tag that </group> pops past.
    const t = lines(
        '<group name="a">',              // 1
        'Press <cr> to continue {{ x }}', // 2
        '<group name="b">',              // 3
        'y {{ y }}',                     // 4
        '</group>',                      // 5
        'z',                             // 6
        '</group>',                      // 7
    );
    assert.deepEqual(folds(t), [[1, 6], [3, 4]]);
    assert.deepEqual(tree(F.groupSymbols(t)), [['a', 'a', [['b', 'a.b']]]]);
});

test('half-typed text folds what it can', () => {
    // Typing a new tag, a comment or a variable doesn't unfold what's around it.
    for (const partial of ['<', '<gro', '<group name="b', '<group name="b"', '<!--', '<!-- #region', '{{ x', '{{', '</gr', '</group']) {
        const t = lines('<group name="a">', 'x {{ x }}', partial, 'y {{ y }}', '</group>', '<group name="c">', 'z', '</group>');
        assert.deepEqual(folds(t), [[1, 4], [6, 7]], partial);
    }
    // An unclosed raw tag is dropped and what follows it still folds.
    assert.deepEqual(folds(lines('<macro>', 'def f(d):', '<group name="a">', 'x', '</group>')), [[3, 4]]);
    // An opening tag over several lines folds from its first line.
    assert.deepEqual(folds(lines('<group name="a"', '       method="table">', 'x {{ x }}', '</group>')), [[1, 3]]);
    assert.deepEqual(folds(''), []);
    assert.deepEqual(folds('<'), []);
});

test('CRLF and CR line endings count as one line break', () => {
    const lf = lines('<group name="a">', 'x {{ x }}', '<!--', 'c', '-->', '<group name="b">', 'y', '</group>', '</group>');
    const want = [[1, 8], [3, 5, 'comment'], [6, 7]];
    assert.deepEqual(folds(lf), want);
    assert.deepEqual(folds(lf.replace(/\n/g, '\r\n')), want);
    assert.deepEqual(folds(lf.replace(/\n/g, '\r')), want);
    const s = F.groupSymbols(lf.replace(/\n/g, '\r\n'))[0];
    assert.deepEqual(s.range, { startLineNumber: 1, startColumn: 1, endLineNumber: 9, endColumn: 9 });
    assert.deepEqual(s.selectionRange, { startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 17 });
});

test('group symbols: names, paths, ranges and selection ranges', () => {
    const t = lines(
        '<template>',
        '  <group name="system.info">',
        'hostname {{ host }}',
        '  </group>',
        '<group name="interfaces**">',
        '<group name="{{ name }}">',
        'interface {{ name }}',
        '<group>',
        ' shutdown {{ down | set(true) }}',
        '</group>',
        '</group>',
        '</group>',
        '</template>',
    );
    const syms = F.groupSymbols(t);
    assert.deepEqual(tree(syms), [
        ['system.info', 'system.info'],
        ['interfaces**', 'interfaces', [['{{ name }}', 'interfaces.{{ name }}', [['<group>', 'interfaces.{{ name }}']]]]],
    ]);
    assert.deepEqual(syms[0].range, { startLineNumber: 2, startColumn: 3, endLineNumber: 4, endColumn: 11 });
    assert.deepEqual(syms[0].selectionRange, { startLineNumber: 2, startColumn: 3, endLineNumber: 2, endColumn: 29 });
    assert.equal(syms[0].detail, 'system.info');
});

test('groupPath drops path formatters', () => {
    assert.equal(F.groupPath('', 'rows*'), 'rows');
    assert.equal(F.groupPath('a', 'b**.c*'), 'a.b.c');
    assert.equal(F.groupPath('a', ''), 'a');
    assert.equal(F.groupPath('', '_'), '_');
});

test('tag aliases: <g> and <grp> are groups; variables, v, i, in, o, out bodies are text', () => {
    const t = lines(
        '<g name="interfaces">',           // 1
        'interface {{ name }}',            // 2
        '<grp name="ipv4*">',              // 3
        ' ip {{ ip }}',                    // 4
        '</grp>',                          // 5
        '</g>',                            // 6
    );
    assert.deepEqual(folds(t), [[1, 5], [3, 4]]);
    assert.deepEqual(tree(F.groupSymbols(t)), [['interfaces', 'interfaces', [['ipv4*', 'interfaces.ipv4']]]]);
    for (const name of ['variables', 'v', 'i', 'in', 'o', 'out']) {
        const raw = lines(
            `<${name}>`,                   // 1
            '<group name="not">',          // 2
            'x < y > z',                   // 3
            `</${name}>`,                  // 4
            '<group name="a">',            // 5
            'x {{ x }}',                   // 6
            '</group>',                    // 7
        );
        assert.deepEqual(folds(raw), [[1, 3], [5, 6]], name);
        assert.deepEqual(tree(F.groupSymbols(raw)), [['a', 'a']], name);
    }
});

test('enterBetweenTags: the cursor goes between <group> and </group> with no indent', () => {
    assert.deepEqual(F.enterBetweenTags('<group name="a">', '</group>'), { indent: '', removeAfter: 0 });
    assert.deepEqual(F.enterBetweenTags('  <group name="a">', ' </group> '), { indent: '  ', removeAfter: 1 });
    assert.deepEqual(F.enterBetweenTags('<doc>', '</doc>'), { indent: '', removeAfter: 0 });
    assert.equal(F.enterBetweenTags('<group name="a">', '</vars>'), null);
    assert.equal(F.enterBetweenTags('<extend template="x"/>', '</group>'), null);
    assert.equal(F.enterBetweenTags('x {{ x }}', '</group>'), null);
    assert.equal(F.enterBetweenTags('<group name="a">', 'x'), null);
});

test('the scan is linear: a 5,000-line template and pathological text', () => {
    const block = [
        '<group name="interfaces*">',
        'interface {{ name }}',
        ' description {{ desc | ORPHRASE }}',
        '<group name="ipv4">',
        ' ip address {{ ip | IP }} {{ mask | IP }}',
        '</group>',
        '<!-- a',
        'comment -->',
        '</group>',
        '',
    ];
    const big = [];
    while (big.length < 5000) big.push(...block);
    const text = big.slice(0, 5000).join('\n');
    const time = fn => {
        const t0 = process.hrtime.bigint();
        fn();
        return Number(process.hrtime.bigint() - t0) / 1e6;
    };
    time(() => F.scanTemplate(text)); // warm up
    const ms = time(() => F.scanTemplate(text));
    assert.ok(ms < 100, `5,000 lines took ${ms} ms`);
    assert.equal(F.foldingRanges(text).length, 500 * 3);
    assert.equal(F.groupSymbols(text).length, 500);

    // Groups under 20k unclosed non-group tags: opening a group and a
    // mismatched close don't walk past them.
    const deep = '<x>\n'.repeat(20000) + lines('<group name="a">', '<y>', 'x {{ x }}', '</group>', '<g name="b">', 'y', '</g>').repeat(500);
    let deepResult;
    const deepMs = time(() => { deepResult = F.scanTemplate(deep); });
    assert.ok(deepMs < 500, `20k unclosed tags then groups took ${deepMs} ms`);
    assert.equal(deepResult.symbols.length, 1000);
    assert.deepEqual(tree(deepResult.symbols.slice(0, 2)), [['a', 'a'], ['b', 'b']]);

    // Unclosed {{, <!--, raw tags and < everywhere: each is searched once.
    const n = 20000;
    const nasty = [
        '{{ '.repeat(n),
        '<!-- '.repeat(n),
        '<macro> '.repeat(n),
        '<a '.repeat(n),
        '<a "x" '.repeat(n),
        '<a "<b " \n'.repeat(n),
        '<group>\n'.repeat(n / 2) + '</x>\n'.repeat(n / 2),
    ];
    for (const s of nasty) {
        const half = time(() => F.scanTemplate(s.slice(0, s.length / 2)));
        const full = time(() => F.scanTemplate(s));
        assert.ok(full < 200, `${JSON.stringify(s.slice(0, 8))}: ${full} ms`);
        assert.ok(full < Math.max(50, half * 8), `${JSON.stringify(s.slice(0, 8))}: ${half} ms then ${full} ms`);
    }
});
