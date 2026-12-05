// Tests for older follow-ups of the Generate heuristic (#557, #560):
// names from the words after a value, a bracketed unit after a label,
// date-times in two word orders, and repeated sub-headers set one space
// left of their block.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented, with documentation IPs.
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

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');

/** run makes the heuristic template from the samples and parses them with the real engine. */
async function run(bridge, samples, parse = samples) {
    const tpl = gc.heuristicTemplate(samples.map((text, i) => ({ name: `s${i + 1}`, text })));
    const list = parse.map((text, i) => ({ name: `p${i + 1}`, text }));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const why = `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`;
    return { tpl, r, why };
}

/** fieldsOf is the set of field names holding the value v anywhere in an output. */
function fieldsOf(v, want, out = new Set()) {
    if (Array.isArray(v)) v.forEach(x => fieldsOf(x, want, out));
    else if (v && typeof v === 'object') {
        for (const [k, x] of Object.entries(v)) {
            if (x !== null && typeof x === 'object') fieldsOf(x, want, out);
            else if (String(x) === want) out.add(k);
        }
    }
    return out;
}

// ------------------------------------------- #557 item 2: names from the words after

const { counterNames } = gc._internal;
const parts = (...ws) => ws.map(w => (w === '#' ? { type: 'int' } : w === '(#' ? { type: 'int', prefix: '(' } : typeof w === 'object' ? w : { lit: w }));
const nameOf = (ps, opts) => counterNames(ps, opts).get(ps.findIndex(p => p.lit === undefined));

test('a value is named from the words after it only when it is a number or a word with a digit, up to a value word, an all-caps word or a slash word (#557)', () => {
    // Still named from the words after.
    assert.equal(nameOf(parts('#', 'input', 'errors')), 'input_errors');
    assert.equal(nameOf(parts('#', 'unknown', 'protocol', 'drops')), 'protocol_drops');
    // A frozen row of a table: the words after a number are other cells.
    assert.equal(nameOf(parts('#', 'Up', 'Up', 'Very', 'long', 'description')), '');
    // A prefix, an address: the words after are the row's other cells.
    assert.equal(nameOf(parts({ type: 'prefix' }, 'oob', 'UP/UP', 'Static')), '');
    assert.equal(nameOf(parts({ type: 'ip' }, 'router', 'reachable')), '');
    // A word with a digit: up to an all-caps word past the first or a slash word.
    assert.equal(nameOf(parts({ type: 'digit' }, 'router', 'INCOMPLETE')), 'router');
    assert.equal(nameOf(parts({ type: 'digit' }, 'unnumbered', 'protocol-up/link-up/admin-up')), 'unnumbered');
    assert.equal(nameOf(parts({ type: 'digit' }, 'packet', 'loss')), 'packet_loss');
    // A unit after any value still names it with the label before.
    assert.deepEqual([...counterNames(parts('Input', '(normal):', '#', 'packets,', { type: 'word' }, 'bytes')).values()], ['packets', 'bytes']);
    // A number: the words stop at an all-caps word or a slash word.
    assert.equal(nameOf(parts('#', 'routes', 'BGP', 'learned')), 'routes');
    assert.equal(nameOf(parts('#', 'ports', 'up/down')), 'ports');
    // A unit with a slash is still a unit.
    assert.equal(nameOf(parts('#', 'packets/sec')), 'packets_sec');
});

// ------------------------------------------- #557 item 3: a bracketed unit after the label

test('a number in brackets with only a unit after it takes the label before the bracket (#557)', () => {
    assert.equal(nameOf(parts('Log', 'Buffer', '(#', 'bytes):')), 'log_buffer_bytes');
    // The words after still name a bracketed count.
    assert.deepEqual([...counterNames(parts('#', 'deny', 'any', 'any', '(#', 'matches)')).values()], ['', 'matches']);
});

const LOGGING = [
    'Syslog logging: enabled (0 messages dropped, 2 flushes)',
    '    Console logging: level debugging, 104 messages logged',
    '    Buffer logging:  level debugging, 104 messages logged',
    '',
    'Log Buffer (8192 bytes):',
    '',
    '*Mar  1 00:00:05.123: %SYS-5-CONFIG_I: Configured from console',
].join('\n') + '\n';

test('"Log Buffer (8192 bytes):" names its number log_buffer_bytes (#557)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, [LOGGING]);
    assert.ok(r.gate1.passed, why);
    assert.deepEqual([...fieldsOf(r.samples[0].output, '8192')], ['log_buffer_bytes'], tpl);
}));

// ------------------------------------------- #557 item 4: a date-time in two word orders

const { valueTokens, tokensOf } = gc._internal;
const spanRe = s => valueTokens(s, tokensOf(s)).find(t => t.span).span.re;

test('a date-time with its year before or after the clock has one pattern (#557)', () => {
    const a = 'Expires: Dec 03 16:37:44 2019 UTC';
    const b = 'Expires: Jan 20 2024 14:53:47 UTC';
    assert.equal(spanRe(a), spanRe(b));
    const re = new RegExp(`^${spanRe(a).replace(/\(\?::/g, '(?::')}$`);
    assert.match('Dec 03 16:37:44 2019 UTC', re);
    assert.match('Jan 20 2024 14:53:47 UTC', re);
});

const LICENSE_A = [
    'Smart Licensing is ENABLED',
    '',
    'Registration:',
    '  Status: REGISTERED',
    '  Initial Registration: SUCCEEDED on Dec 03 16:43:48 2018 UTC',
    '  Next Renewal Attempt: Jun 01 16:43:47 2019 UTC',
    '  Registration Expires: Dec 03 16:37:44 2019 UTC',
].join('\n') + '\n';
const LICENSE_B = [
    'Smart Licensing is ENABLED',
    '',
    'Registration:',
    '  Status: REGISTERED',
    '  Initial Registration: SUCCEEDED on Jan 05 2023 12:19:01 UTC',
    '  Next Renewal Attempt: Jul 12 2023 09:30:00 UTC',
    '  Registration Expires: Jan 20 2024 14:53:47 UTC',
].join('\n') + '\n';

test('a template made from one date order reads the other (#557)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, [LICENSE_A], [LICENSE_B]);
    assert.ok(r.gate1.passed, why);
    const out = r.samples[0].output;
    assert.equal(fieldsOf(out, 'Jan 20 2024 14:53:47 UTC').size, 1, tpl);
    assert.equal(fieldsOf(out, 'Jul 12 2023 09:30:00 UTC').size, 1, tpl);
}));

// ------------------------------------------- #560 item 2: repeated sub-headers one space left

const QUEUES = [
    'Interface Gi0/1',
    '   Hardware is Ethernet, address is 0000.5e00.5301',
    '   MTU 1500 bytes, BW 1000000 Kbit/sec',
    '  Queue 1 stats',
    '   input 10 packets, 200 bytes',
    '   output 5 packets, 100 bytes',
    '  Queue 2 stats',
    '   input 11 packets, 210 bytes',
    '   output 6 packets, 110 bytes',
    'Interface Gi0/2',
    '   Hardware is Ethernet, address is 0000.5e00.5302',
    '   MTU 9000 bytes, BW 100000 Kbit/sec',
    '  Queue 1 stats',
    '   input 30 packets, 600 bytes',
    '   output 7 packets, 140 bytes',
    '  Queue 2 stats',
    '   input 31 packets, 610 bytes',
    '   output 8 packets, 150 bytes',
].join('\n') + '\n';

/** recordsWith is the records (objects) of an output holding a field with value v. */
function recordsWith(v, want, out = []) {
    if (Array.isArray(v)) v.forEach(x => recordsWith(x, want, out));
    else if (v && typeof v === 'object') {
        if (Object.values(v).some(x => (x === null || typeof x !== 'object') && String(x) === want)) out.push(v);
        Object.values(v).forEach(x => { if (x !== null && typeof x === 'object') recordsWith(x, want, out); });
    }
    return out;
}

test('a sub-header one space left of its block that repeats is a section, not a slip (#560)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, [QUEUES]);
    assert.ok(r.gate1.passed, why);
    const out = r.samples[0].output;
    // Each queue's input count is read in the record of its queue.
    for (const [q, n] of [['1', '10'], ['2', '11'], ['1', '30'], ['2', '31']]) {
        // The record of queue q holds n in itself or in its children.
        const recs = recordsWith(out, q).filter(rec => fieldsOf(rec, n).size > 0 && Object.keys(rec).some(k => /queue/.test(k) && String(rec[k]) === q));
        assert.equal(recs.length >= 1, true, `queue ${q} with ${n}\n${tpl}\n${JSON.stringify(out)}`);
    }
}));

// A line one space left of its block that occurs once (#530) is still a slip.
const SLIP = [
    'Neighbor 192.0.2.5, interface address 198.51.100.28',
    '    Dead timer due in 00:00:36',
    '    Neighbor is up for 00:09:46',
    '   Index 1/1, retransmission queue length 0, number of retransmission 1',
    '    First 0x0(0)/0x0(0) Next 0x0(0)/0x0(0)',
    '    Last retransmission scan length is 1, maximum is 1',
    '',
    'Neighbor 203.0.113.2, interface address 203.0.113.2',
    '    Dead timer due in 00:00:39',
    '    Neighbor is up for 00:03:15',
    '    Index 1/1, retransmission queue length 0, number of retransmission 1',
    '    First 0x0(0)/0x0(0) Next 0x0(0)/0x0(0)',
    '    Last retransmission scan length is 1, maximum is 1',
].join('\n') + '\n';

test('a line one space left of its block that occurs once is one more line of the block (#530, #560)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, [SLIP]);
    assert.ok(r.gate1.passed, why);
    assert.equal(vars(tpl).length > 0, true, tpl);
    assert.doesNotMatch(tpl, /<group[^>]*>\n\s*Index/, tpl);
}));

// ------------------------------------------- #560 item 1: a log line among table rows

const ARP_A = [
    'Flags: X - disabled, I - invalid, D - dynamic, C - complete',
    ' #    ADDRESS         MAC-ADDRESS       INTERFACE',
    ' 0 D  192.0.2.10      00:00:5E:00:53:01 vlan-10',
    '17:20:06 echo: system,error,critical login failure for user admin from 203.0.113.9 via ssh',
    ' 1    192.0.2.11      00:00:5E:00:53:02 vlan-20',
    ' 2 DC 192.0.2.12      00:00:5E:00:53:03 vlan-30',
].join('\n') + '\n';
const ARP_B = [
    'Flags: D - DYNAMIC; C - COMPLETE',
    '#    ADDRESS          MAC-ADDRESS        INTERFACE   STATUS',
    '0 DC 198.51.100.10    00:00:5E:00:53:11  bridge-lan  stale',
    '17:21:07 echo: system,error,critical login failure for user admin from 203.0.113.77 via ssh',
    '1 D  198.51.100.11    00:00:5E:00:53:12  bridge-lan  reachable',
    '2 D  198.51.100.12    00:00:5E:00:53:13  bridge-lan  reachable',
].join('\n') + '\n';

test('a log line among table rows is a line of its own, not a row (#560)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, [ARP_A, ARP_B]);
    assert.ok(r.gate1.passed, why);
    // The log line keeps its words as anchors.
    assert.match(tpl, /login failure for user admin from \{\{/, tpl);
    const [a, b] = r.samples.map(s => s.output);
    // The log line's address is in a field of its own: no row's MAC or
    // address field holds it.
    for (const [out, ip, mac, addr] of [[a, '203.0.113.9', '00:00:5E:00:53:02', '192.0.2.11'], [b, '203.0.113.77', '00:00:5E:00:53:12', '198.51.100.11']]) {
        const ipFields = fieldsOf(out, ip);
        assert.equal(ipFields.size, 1, `${tpl}\n${JSON.stringify(out)}`);
        assert.ok(![...fieldsOf(out, mac)].some(f => ipFields.has(f)), `${tpl}\n${JSON.stringify(out)}`);
        assert.ok(![...fieldsOf(out, addr)].some(f => ipFields.has(f)), `${tpl}\n${JSON.stringify(out)}`);
        // The row after the log line is read with the rows before it.
        assert.ok(fieldsOf(out, mac).size === 1, `${tpl}\n${JSON.stringify(out)}`);
    }
}));

// ------------------------------------------- #560 item 4: plural group names

test('a list group name is an English plural (#560)', () => {
    const { plural } = gc._internal;
    assert.equal(plural('entry'), 'entries');
    assert.equal(plural('priority'), 'priorities');
    assert.equal(plural('for_address_family'), 'for_address_families');
    // A name ending in "s" stays as it is.
    assert.equal(plural('mac_address'), 'mac_address');
    assert.equal(plural('match'), 'matches');
    assert.equal(plural('ch'), 'chs');
    assert.equal(plural('day'), 'days');
    assert.equal(plural('vlan'), 'vlans');
    assert.equal(plural('sections'), 'sections');
    // A participle is no noun: it stays as it is.
    assert.equal(plural('received'), 'received');
    assert.equal(plural('configured'), 'configured');
    assert.equal(plural('denied'), 'denied');
});

// ------------------------------------------- #557: a line of thousands of words

test('a line of thousands of words does not overflow the stack (#557)', () => {
    const long = Array.from({ length: 2400 }, (_, i) => `w${i}`).join(' ');
    const tpl = gc.heuristicTemplate([`${long}\n`, `${long}\n`]);
    assert.ok(typeof tpl === 'string' && tpl.length > 0);
    const { simMatch } = gc._internal;
    const tl = { indent: '', parts: long.split(' ').map(w => ({ lit: w })) };
    assert.deepEqual(simMatch(tl, long), []);
    assert.equal(simMatch(tl, long.replace('w5 ', 'x5 ')), null);
});
