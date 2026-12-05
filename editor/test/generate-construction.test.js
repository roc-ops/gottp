// Tests for how the Generate heuristic builds its templates: it returns in
// bounded time (#523), one group per record shape (#520), no line two
// groups match (#521), and only what the allowlist permits, with no lost
// repeated captures (#522). Run from the repo root:
//   node --test editor/test/*.test.js
// Excerpts from ntc-templates (public, Apache 2.0) have their addresses
// swapped for documentation IPs and locally administered MACs.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { Worker } = require('node:worker_threads');
const path = require('node:path');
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

/**
 * timed runs heuristicTemplate in a worker and resolves to {tpl, ms}, or
 * {timeout: true} when it hasn't returned within ms (a hang can't be timed
 * out on the test's own thread).
 */
function timed(samples, ms, opts = {}) {
    return new Promise((resolve, reject) => {
        const w = new Worker(`
            const { parentPort, workerData } = require('node:worker_threads');
            const gc = require(workerData.core);
            const t0 = Date.now();
            const tpl = gc.heuristicTemplate(workerData.samples, workerData.opts);
            parentPort.postMessage({ tpl, ms: Date.now() - t0 });`,
        { eval: true, workerData: { core: path.join(__dirname, '..', 'js', 'generate-core.js'), samples, opts } });
        const timer = setTimeout(() => {
            w.terminate();
            resolve({ timeout: true });
        }, ms);
        w.once('message', m => {
            clearTimeout(timer);
            w.terminate();
            resolve(m);
        });
        w.once('error', err => {
            clearTimeout(timer);
            reject(err);
        });
    });
}

// Lines 7 and 9 of ntc-templates' fortinet/execute_log_display sample.
const FORTINET = [
    '2: date=2023-08-10 time=19:40:47 logid="0000000013" type="traffic" subtype="forward" level="notice" vd="root" eventtime=1691685647648897600 tz="+0300" srcip=192.0.2.26 srcname="SPA112" srcport=46212 srcintf="Vlan10" srcintfrole="lan" dstip=198.51.100.2 dstport=69 dstintf="Tu-Hub01-Main" dstintfrole="undefined" srccountry="Reserved" dstcountry="Reserved" sessionid=27408109 proto=17 action="accept" policyid=17 policytype="policy" poluuid="764f657a-c0dd-51ec-9d9c-2374a4d1b1d4" policyname="Permit IP-Phones Vlan10 OUT" service="TFTP" trandisp="noop" duration=1804 sentbyte=66 rcvdbyte=0 sentpkt=1 rcvdpkt=0 vpn="Tu-Hub01-Main" vpntype="ipsec-static" appcat="unscanned" srchwvendor="Cisco" devtype="IP Phone" srcfamily="ATA" srchwversion="SPA112" mastersrcmac="52:67:ae:f0:6c:80" srcmac="52:67:ae:f0:6c:80" srcserver=0',
    '3: date=2023-08-10 time=19:40:28 logid="0000000020" type="traffic" subtype="forward" level="notice" vd="root" eventtime=1691685628534615260 tz="+0300" srcip=192.0.2.26 srcname="SPA112" srcport=5060 srcintf="Vlan10" srcintfrole="lan" dstip=198.51.100.10 dstport=5060 dstintf="Tu-Hub01-Main" dstintfrole="undefined" srccountry="Reserved" dstcountry="Reserved" sessionid=1920 proto=17 action="accept" policyid=17 policytype="policy" poluuid="764f657a-c0dd-51ec-9d9c-2374a4d1b1d4" policyname="Permit IP-Phones Vlan10 OUT" service="SIP" trandisp="noop" duration=1506311 sentbyte=12959083 rcvdbyte=16082785 sentpkt=27800 rcvdpkt=27778 vpn="Tu-Hub01-Main" vpntype="ipsec-static" appcat="unscanned" sentdelta=890 rcvddelta=1158 srchwvendor="Cisco" devtype="IP Phone" srcfamily="ATA" srchwversion="SPA112" mastersrcmac="52:67:ae:f0:6c:80" srcmac="52:67:ae:f0:6c:80" srcserver=0',
];

// ------------------------------------------------------------- #523 hang

// How long the two log lines may take (#583 treatment, #576 review): a few
// milliseconds on a laptop, but the #523 hang took minutes, so 10 s still
// catches it with room for a slow, shared CI runner.
// GOTTP_HEURISTIC_LARGE_MS sets a tighter local bound, as below.
const LOG_MS = Number(process.env.GOTTP_HEURISTIC_LARGE_MS) > 0 ? Number(process.env.GOTTP_HEURISTIC_LARGE_MS) : 10000;

test('the heuristic returns quickly on long key=value log lines (#523)', async () => {
    const limit = Math.max(30000, 2 * LOG_MS);
    const r = await timed(FORTINET.join('\n') + '\n', limit);
    assert.ok(!r.timeout, `heuristicTemplate did not return within ${limit / 1000} s`);
    assert.ok(r.ms < LOG_MS, `took ${r.ms} ms`);
    assert.match(r.tpl, /<group /);
});

// How long a large input may take (#583). The #523 hang took minutes; these
// cases take about 2 s on a laptop, but 8-9 s on a slow, shared CI runner,
// so a bound near the laptop's time fails at random. 30 s still catches a
// #523-class hang and leaves CI 3x the slowest time seen. For a tighter
// local check (a slowdown, not a hang), set GOTTP_HEURISTIC_LARGE_MS, e.g.
//   GOTTP_HEURISTIC_LARGE_MS=5000 node --test editor/test/generate-construction.test.js
const LARGE_MS = Number(process.env.GOTTP_HEURISTIC_LARGE_MS) > 0 ? Number(process.env.GOTTP_HEURISTIC_LARGE_MS) : 30000;
// The worker is stopped past this, so a hang fails the test instead of the run.
const LARGE_TIMEOUT_MS = Math.max(60000, 2 * LARGE_MS);

/** rng is a small seeded generator, so a failure reproduces. */
function rng(seed) {
    let x = seed >>> 0;
    return () => {
        x ^= x << 13;
        x ^= x >>> 17;
        x ^= x << 5;
        return (x >>> 0) / 4294967296;
    };
}

/** labelLines is n statement lines, each with a label word of its own ("Lblaaa w w 2"): n template lines. */
const labelLines = n => Array.from({ length: n }, (_, i) => `Lbl${String.fromCharCode(97 + i % 26, 97 + Math.floor(i / 26) % 26, 97 + Math.floor(i / 676) % 26)} ${'w '.repeat(i % 9)}${i}`);

/** randomLines is n lines of 3 to 14 words drawn from a few shapes, seeded. */
function randomLines(n, seed) {
    const rand = rng(seed);
    const words = ['up', 'Gi1/0/1', 'key=val', '12', '-', 'abc def', '192.0.2.1', 'Total:'];
    return Array.from({ length: n }, () => Array.from({ length: 3 + Math.floor(rand() * 12) }, () => words[Math.floor(rand() * words.length)]).join(rand() < 0.3 ? '  ' : ' '));
}

// The step budget bounds the work of one simMatch call, but not the number
// of calls: every template line against every sample line is quadratic in
// the input, and each call has its own cost before it spends a step. Large
// inputs must still return in a few seconds, with the simulation and
// without it (past the budget).
test('the heuristic returns in a few seconds on large inputs (#523)', async () => {
    const cases = [
        ['16,000 label lines', labelLines(16000), {}],
        ['4,000 random lines', randomLines(4000, 777), {}],
        ['40 random lines of 20-80 words, 3 samples', [0, 1, 2].map(s => {
            const rand = rng(523 + s);
            const words = ['up', 'down', 'eth0', 'vlan', 'Gi1/0/1', 'key=val', 'name="a b"', '12', '-3', '0.5', '192.0.2.7', 'x', 'Total', ':', '--', 'a=1', 'b="2"'];
            return { name: `fuzz-${s}`, text: Array.from({ length: 40 }, () => ' '.repeat([0, 0, 2, 4][Math.floor(rand() * 4)]) + Array.from({ length: 20 + Math.floor(rand() * 60) }, () => words[Math.floor(rand() * words.length)]).join(rand() < 0.2 ? '  ' : ' ')).join('\n') + '\n' };
        }), {}],
        ['32,000 label lines past the budget', labelLines(32000), { simBudget: 1 }],
    ];
    for (const [name, lines, opts] of cases) {
        const samples = Array.isArray(lines) && typeof lines[0] === 'string' ? lines.join('\n') + '\n' : lines;
        const r = await timed(samples, LARGE_TIMEOUT_MS, opts);
        assert.ok(!r.timeout, `${name}: heuristicTemplate did not return within ${LARGE_TIMEOUT_MS / 1000} s`);
        assert.ok(r.ms < LARGE_MS, `${name}: took ${r.ms} ms`);
        assert.match(r.tpl, /<group /, name);
    }
});

test('simMatch matches as the line regex would, word by word', () => {
    const { simMatch } = gc._internal;
    const tl = (indent, ...parts) => ({ indent, parts });
    const v = (type, name = 'v') => ({ name, type });
    assert.deepEqual(simMatch(tl('', { lit: 'Port' }, v('int')), 'Port 12'), ['12']);
    assert.equal(simMatch(tl('', { lit: 'Port' }, v('int')), 'Port 12a'), null);
    assert.equal(simMatch(tl('', { lit: 'Port' }, v('int')), '  Port 12'), null, 'the indent is exact');
    assert.deepEqual(simMatch(tl('  ', v('word'), v('phrase')), '  a b c d'), ['a', 'b c d']);
    // A phrase joins words with single spaces only.
    assert.equal(simMatch(tl('', v('phrase'), { lit: 'end' }), 'a b  c end'), null);
    assert.deepEqual(simMatch(tl('', v('phrase'), v('phrase'), { lit: 'end' }), 'a b  c end'), ['a b', 'c']);
    assert.deepEqual(simMatch(tl('', v('word'), v('phrase'), v('int')), 'x y z 4'), ['x', 'y z', '4']);
    assert.equal(simMatch(tl('', v('ip')), '192.0.2.1x'), null);
    assert.deepEqual(simMatch(tl('', v('ip')), '192.0.2.1'), ['192.0.2.1']);
});

test('past its simulation budget the heuristic still gives a template', () => {
    const t = gc.heuristicTemplate(FORTINET.join('\n') + '\n', { simBudget: 1 });
    // The key=value rows are one list group (#519).
    assert.match(t, /<group name="entries\*">/);
    assert.equal(gc.heuristicTemplate(FORTINET.join('\n') + '\n', { simBudget: 1 }), t, 'deterministic');
});

// The routes excerpt the #522 tests use.
const ROUTES = 'route 10\n  via 192.0.2.1 metric 5\n  via 192.0.2.2 metric 7\nroute 20\n  via 192.0.2.3 metric 1\n';

// ntc-templates' cisco_asa show access-list brief.
const ACL = 'access-list global-acl-test-show-acl-brief; 3 elements; name hash: 0xccfef45c\n06228509 d0a2680b 00006049 6178289f\n4c8c760a d0a2680b 00000cf5 6245930b\n179f5b95 00000000 00000003 61695d26\n';

test('simBudget 0 is a budget of no steps, not the default', () => {
    const fallback = gc.heuristicTemplate(ACL, { simBudget: 1 });
    assert.notEqual(gc.heuristicTemplate(ACL), fallback, 'the fixture must tell the fallback from a full build');
    assert.equal(gc.heuristicTemplate(ACL, { simBudget: 0 }), fallback);
});

// ------------------------------------------------- #520 one group per table

/** check runs the heuristic's template through gate 1 and the parse. */
async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, rules: new Set(r.gate1.failures.map(f => f.rule)) };
}

/** dataGroups is the names of a template's data groups. */
const dataGroups = tpl => [...tpl.matchAll(/<group name="([^"]+)">/g)].map(m => m[1]);

test('rows of one headerless table whose cells change type are one list group, one record per row (#520)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'lab-1', text: 'Gi1/0/1  10     up    1000  full  0\nGi1/0/2  trunk  up    1000  full  0\nGi1/0/3  20     down  100   half  3\n' },
        { name: 'lab-2', text: 'Gi2/0/1  trunk  up    10    full  7\nGi2/0/2  30     up    1000  full  0\n' },
    ];
    const { tpl, r } = await check(bridge, samples);
    assert.deepEqual(dataGroups(tpl), ['rows*'], tpl);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const rows = r.samples.map(s => s.output[0].rows);
    assert.deepEqual(rows.map(x => x.length), [3, 2], JSON.stringify(rows));
    // "trunk" is a value of the second column, not literal text.
    assert.deepEqual(rows[0].map(x => x.col2), ['10', 'trunk', '20']);
    assert.doesNotMatch(tpl, /\btrunk\b/);
}));

test('rows led by a label stay statement lines, not a table (#520)', () => {
    const tpl = gc.heuristicTemplate(' MTU 1500\n Type 1GbT\n Speed 1000 Mb/s\n');
    assert.match(tpl, /^ MTU \{\{/m, tpl);
    assert.match(tpl, /^ Type \{\{/m, tpl);
    assert.doesNotMatch(tpl, /col1/, tpl);
    const kv = gc.heuristicTemplate('ipv6-address: unknown\nipv6-gateway: fe80::1\nhostname: edge-1\n');
    assert.doesNotMatch(kv, /col1/, kv);
});

// ------------------------------------- #521 no unanchored or shared lines

/** catchAllLines is the data lines whose captures are all ORPHRASE with no anchor word outside them. */
function catchAllLines(tpl) {
    const body = tpl.replace(/<group void="">\n[\s\S]*?\n<\/group>\n/, '');
    return body.split('\n').filter(l => /\{\{/.test(l)).filter(l => {
        const vars = l.match(/\{\{[^}]*\}\}/g);
        if (!vars.every(v => /ORPHRASE/.test(v))) return false;
        const lead = l.slice(0, l.indexOf('{{')).trim().split(/\s+/);
        const tail = l.slice(l.lastIndexOf('}}') + 2).trim().split(/\s+/);
        return !lead.concat(tail).some(w => /[A-Za-z]{2}/.test(w) && !/\d/.test(w));
    });
}

// ntc-templates' cisco_ios show dmvpn sample.
const DMVPN = `Legend: Attrb --> S - Static, D - Dynamic, I - Incomplete
        N - NATed, L - Local, X - No Socket
        T1 - Route Installed, T2 - Nexthop-override
        C - CTS Capable
        # Ent --> Number of NHRP entries with same NBMA peer
        NHS Status: E --> Expecting Replies, R --> Responding, W --> Waiting
        UpDn Time --> Up or Down Time for a Tunnel
==========================================================================

Interface: Tunnel100, IPv4 NHRP Details 
Type:Spoke, NHRP Peers:2, 

 # Ent  Peer NBMA Addr Peer Tunnel Add State  UpDn Tm Attrb
 ----- --------------- --------------- ----- -------- -----
     1 192.0.2.30           192.0.2.11    UP 03:19:46     S
     1 198.51.100.7         192.0.2.12  NHRP    48w0d     S
`;

test('the heuristic writes no catch-all line, and no exclude() outside the allowlist (#521, #522)', withEngine(async (t, bridge) => {
    const { tpl, rules, r } = await check(bridge, [{ name: 'dmvpn', text: DMVPN }]);
    assert.deepEqual(catchAllLines(tpl), [], tpl);
    assert.ok(!rules.has('catch-all'), tpl);
    assert.ok(!rules.has('allowlist'), JSON.stringify(r.gate1.failures));
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
}));

test('a line of only phrases has an anchor word of two letters in a row, or is rebuilt (#521)', () => {
    // "F/S/P" has no two letters in a row: gate 1 doesn't take it as an anchor.
    const tpl = gc.heuristicTemplate([
        'F/S/P : 0/1/2 port up\nF/S/P : 0/1/3 port down now\n',
        'F/S/P : 0/2/4 trunk up\n',
    ]);
    assert.deepEqual(catchAllLines(tpl), [], tpl);
    assert.doesNotMatch(tpl, /F\/S\/P : \{\{ \w+ \| ORPHRASE \}\}/, tpl);
});

test('one-word lines with nothing to anchor them are captured with a typed shape (#521)', withEngine(async (t, bridge) => {
    // ntc-templates' aethra_atosnt show ip routemap work, cut down.
    const text = 'LIST OF MAPS\nACT_OUT\n  permit 10     CLASSIFIER           adver_subs\nLTE_SBY_OUT\n  permit 10     CLASSIFIER           adver_subs\n';
    const { tpl, r } = await check(bridge, [{ name: 'maps', text }]);
    assert.deepEqual(catchAllLines(tpl), [], tpl);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    assert.doesNotMatch(tpl, /^\{\{ \w+ \}\}$/m, 'a bare untyped word capture alone on a line');
}));

test('a line two groups match is narrowed to a typed shape of its own values (#521)', withEngine(async (t, bridge) => {
    // ntc-templates' cisco_ftd show arp, with documentation addresses.
    const text = '        outside 192.0.2.61 0211.2094.1d2b 2\n        outside 192.0.2.1 021a.300c.8000 -\n        outside 192.0.2.2 02d0.02a8.440a alias\n';
    const { tpl, r, rules } = await check(bridge, [{ name: 'arp', text }]);
    assert.ok(!rules.has('double-match'), JSON.stringify(r.gate1.failures) + '\n' + tpl);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
}));

// ------------------------------------------- #522 repeated lines kept

test('a line that repeats inside one record keeps every value (#522)', withEngine(async (t, bridge) => {
    const { tpl, r, rules } = await check(bridge, [{ name: 'acl', text: ACL }]);
    assert.ok(!rules.has('dropped-match'), JSON.stringify(r.gate1.failures) + '\n' + tpl);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const vals = JSON.stringify(r.samples[0].output);
    ['d0a2680b', '4c8c760a', '179f5b95', '6245930b', '61695d26'].forEach(v => assert.ok(vals.includes(v), `${v} missing: ${vals}`));
}));

test('a repeated child line under a route is a list in its record (#522)', withEngine(async (t, bridge) => {
    const { tpl, r } = await check(bridge, [{ name: 'routes', text: ROUTES }, { name: 'more', text: 'route 30\n  via 198.51.100.1 metric 2\n  via 198.51.100.2 metric 9\n' }]);
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const vals = JSON.stringify(r.samples.find(s => s.sample === 'routes').output);
    ['192.0.2.1', '192.0.2.2', '192.0.2.3'].forEach(v => assert.ok(vals.includes(v), `${v} missing: ${vals}`));
}));

// ------------------------------------------------ the fallback template

test('the template built past the budget compiles, with no catch-all and no exclude() outside the allowlist', withEngine(async (t, bridge) => {
    const inputs = {
        dmvpn: DMVPN, routes: ROUTES, acl: ACL, fortinet: FORTINET.join('\n') + '\n',
        maps: 'LIST OF MAPS\nACT_OUT\n  permit 10     CLASSIFIER           adver_subs\nLTE_SBY_OUT\n  permit 10     CLASSIFIER           adver_subs\n',
        arp: '        outside 192.0.2.61 0211.2094.1d2b 2\n        outside 192.0.2.1 021a.300c.8000 -\n        outside 192.0.2.2 02d0.02a8.440a alias\n',
    };
    for (const [name, text] of Object.entries(inputs)) {
        const samples = [{ name, text }];
        const tpl = gc.heuristicTemplate(samples, { simBudget: 1 });
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.ok(!r.error, `${name}: ${r.error}`);
        const rules = new Set(r.gate1.failures.map(f => f.rule));
        ['compile', 'parse', 'catch-all', 'allowlist'].forEach(rule => assert.ok(!rules.has(rule), `${name}: ${rule}: ${JSON.stringify(r.gate1.failures)}\n${tpl}`));
    }
}));

// ------------------------------------------ statement lines and narrowing

test('a statement line joins a headerless table only when it has the rows\' shape (#520)', () => {
    const tpl = gc.heuristicTemplate('interface Gi1\n  10 up 1500 9000 0\n  20 down 1500 9000 3\ninterface Gi2\n  192.0.2.1 is directly connected now\ninterface Gi3\n  30 up 1500 9000 1\n  40 up 1500 9000 2\n');
    assert.match(tpl, /^  \{\{ \w+ \| IP \}\} is directly connected now$/m, tpl);
    assert.match(tpl, /^  \{\{ \w+ \| DIGIT\b/m, tpl);
});

test('narrowing takes the widest of the shapes that separate the lines equally (#521)', () => {
    const { resolveDoubles } = gc._internal;
    const line = raw => ({ kind: 'data', raw, indent: '', tokens: raw.split(' ').map(text => ({ text })) });
    const own = line('port abc');
    const other = line('port 123');
    const word = { name: 'x', type: 'word' };
    const a = { name: 'a', list: true, children: [], lines: [{ indent: '', parts: [{ lit: 'port' }, word], src: [own] }] };
    const b = { name: 'b', list: true, children: [], lines: [{ indent: '', parts: [{ lit: 'port' }, { name: 'n', type: 'int' }], src: [other] }] };
    resolveDoubles([a, b], [[own, other]]);
    // [a-z]+ through \S*[A-Za-z]\S* all keep "abc" and drop "123".
    assert.equal(word.type, 're');
    assert.equal(word.re, '\\S*[A-Za-z]\\S*');
});
