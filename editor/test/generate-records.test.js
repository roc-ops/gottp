// Tests for the Generate heuristic's padded "label   :value" records (#509).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Fixtures use documentation IPs and locally administered MACs.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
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

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** groupNames is the data groups' names, without "*". */
const groupNames = tpl => [...tpl.matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);
/** voidLines is the void group's lines. */
function voidLines(tpl) {
    const m = tpl.match(/<group void="">\n([\s\S]*?)\n<\/group>/);
    return m ? m[1].split('\n') : [];
}
/** line is the template line holding {{ name, or undefined. */
const line = (tpl, name) => tpl.split('\n').find(l => l.includes(`{{ ${name} `));

/** check runs gate 1 and the parse with the real engine. */
async function check(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`);
    return r;
}

/** records is the list of records under the output's only data group. */
function records(output, name) {
    const top = Array.isArray(output) ? output[0] : output;
    const v = top[name];
    return Array.isArray(v) ? v : [v];
}

// The issue's sample (#509), values made up: two records separated by a
// "*" line, after the device prompt.
const VERBOSE = fs.readFileSync(path.join(__dirname, '..', 'testdata', 'generate', 'cable-modem-verbose', 'cmts-a.txt'), 'utf8');
// The first record alone.
const ONE = VERBOSE.split(/\n\*+\n/)[0] + '\n';

test('padded "label   :value" lines are label/value lines named from the label (#509)', () => {
    const tpl = gc.heuristicTemplate(VERBOSE);
    const names = new Set(vars(tpl));
    ['mac_address', 'ip_address', 'mac_status', 'cm_id', 'prim_sid', 'upstream_snr_db', 'received_power_dbmv', 'capabilities',
        'dsid_capability_usage', 'configuration_file_name', 'sysdescr', 'unusable_channel_list', 'upstream_channel_set',
        'extended_upstream_transmit_power', 'timing_offset'].forEach(n => assert.ok(names.has(n), `${n} missing:\n${tpl}`));
    // The colon is glued to the value, as in the sample.
    assert.match(tpl, /^MAC Address :\{\{ mac_address \| MAC \| _start_ \}\}$/m, tpl);
    assert.match(tpl, /^IP Address :\{\{ ip_address \| IP \}\}$/m, tpl);
    assert.match(tpl, /^Prim Sid :\{\{ prim_sid \| DIGIT \| to_int \}\}$/m, tpl);
    // Values with a unit are split into typed parts named from the label
    // and the unit; an indented sub-label is named with its parent label.
    // A duration ("0 d, 0 h, 11 m, 54 s") is one value (#514).
    ['total_us_data_packets', 'total_us_data_bytes', 'total_us_data_us_v6data_packets', 'total_us_data_us_v6data_bytes',
        'total_time_online', 'errors_crcs', 'errors_hcses']
        .forEach(n => assert.ok(names.has(n), `${n} missing:\n${tpl}`));
    assert.match(line(tpl, 'total_us_data_packets'), /^Total US Data :\{\{ total_us_data_packets \| DIGIT \| to_int \}\} packets,\{\{ total_us_data_bytes \| DIGIT \| to_int \}\} bytes$/);
    // No name taken from a value, no col<n>, no _2.._n fixed to one
    // record's column count.
    [...names].forEach(n => assert.doesNotMatch(n, /^col\d+$|_\d+$|lab_nobpi|frag_y|edva|online_pt|rng_success/, `${n}:\n${tpl}`));
});

test('records led by the same label are one list group started by that label (#509)', () => {
    const tpl = gc.heuristicTemplate(VERBOSE);
    assert.deepEqual(groupNames(tpl), ['mac_addresses'], tpl);
    assert.match(tpl, /^<group name="mac_addresses\*">$/m, tpl);
    // _start_ only on the first label.
    const starts = tpl.split('\n').filter(l => /_start_/.test(l) && !voidLines(tpl).includes(l));
    assert.deepEqual(starts, ['MAC Address :{{ mac_address | MAC | _start_ }}'], tpl);
});

test('the prompt and the separator are the only void lines, and hold no data (#509)', () => {
    const tpl = gc.heuristicTemplate(VERBOSE);
    assert.deepEqual(voidLines(tpl), ['cmts-a#show cable modem verbose {{ _start_ }}', '{{ ignore("\\\\*+") }}'], tpl);
});

test('per-channel values are one field whatever their column count (#509)', () => {
    const tpl = gc.heuristicTemplate(VERBOSE);
    ['upstream_snr_db', 'received_power_dbmv', 'upstream_channel', 'ranging_status', 'upstream_channel_set'].forEach(n => {
        const l = line(tpl, n);
        assert.ok(l, `${n}:\n${tpl}`);
        assert.equal(vars(l).length, 1, l);
    });
});

test('the issue sample passes gate 1 and parses into two records with the same keys (#509)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(VERBOSE);
    const r = await check(bridge, VERBOSE, tpl);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r.samples[0].output, 'mac_addresses');
    assert.equal(recs.length, 2, JSON.stringify(r.samples[0].output, null, 1));
    assert.deepEqual(Object.keys(recs[0]).sort(), Object.keys(recs[1]).sort());
    const [a, b] = recs;
    assert.equal(a.mac_address, '0211.2233.4401');
    assert.equal(b.mac_address, '0211.2233.4402');
    assert.equal(a.ip_address, '192.0.2.11');
    assert.equal(a.mac_status, 'online(pt)');
    assert.equal(a.cm_id, 5);
    assert.equal(a.capabilities, '{Frag=Y, Concat=Y, PHS=Y, Priv=BPI+}');
    assert.equal(a.dsid_capability_usage, '{Total=64(1), Reseq=48(1), Mcast=63(0), 40, MDF=0}');
    assert.equal(a.sysdescr, 'PacketCable 2.0 EDVA <<HW_REV: 150.12; VENDOR: HNI; BOOTR: CGR2.86C.658081; SW_REV: 7.1.6-r2; MODEL: HD-220V2>>');
    assert.equal(a.configuration_file_name, 'lab-nobpi.bin');
    assert.equal(a.unusable_channel_list, '');
    assert.equal(a.upstream_channel_set, '1:0/0.3/0, 1:0/0.1/0, 1:0/0.2/0, 1:0/0.0/0, 1:0/0.0w(12,13)');
    assert.equal(a.extended_upstream_transmit_power, '61');
    assert.equal(b.extended_upstream_transmit_power, '-');
    assert.match(a.upstream_snr_db, /^42\.1 +42\.1 +42\.1 +42\.1 +44\.9$/);
    assert.match(a.received_power_dbmv, /^6\.2 +6\.7 +6\.0 +6\.2 +0\.2$/);
    assert.equal(a.total_us_data_packets, 1075);
    assert.equal(a.total_us_data_bytes, 196224);
    assert.equal(a.total_us_data_us_v6data_packets, 5);
    assert.equal(a.total_time_online, '0 d, 0 h, 11 m, 54 s');
}));

test('one record only gives one group of label fields that passes gate 1 (#509)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(ONE);
    const r = await check(bridge, ONE, tpl);
    assert.equal(r.unmatched, 0, tpl);
    assert.equal(groupNames(tpl).length, 1, tpl);
    const recs = records(r.samples[0].output, groupNames(tpl)[0]);
    assert.equal(recs.length, 1);
    assert.equal(recs[0].mac_address, '0211.2233.4401');
    assert.equal(recs[0].mac_status, 'online(pt)');
}));

// Records separated by a blank line only, with a label that repeats
// inside a record, labels with "-", "/", "(…)" and digits, and an empty
// value in one record only.
const BLANKS = [
    'Interface                 :eth0/1',
    'CFG Max-IPV6-PD-CPE       :16',
    '802.1P                    :5',
    'Rx/Tx Rate (kbps)         :100/200',
    'CPE IP                    :192.0.2.21',
    'CPE IP                    :192.0.2.22',
    'Description               :uplink to core',
    '',
    'Interface                 :eth0/2',
    'CFG Max-IPV6-PD-CPE       :8',
    '802.1P                    :0',
    'Rx/Tx Rate (kbps)         :10/20',
    'CPE IP                    :192.0.2.23',
    'Description               :',
    '',
].join('\n');

test('records separated by a blank line only are one list group (#509)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(BLANKS);
    assert.deepEqual(groupNames(tpl), ['interfaces'], tpl);
    assert.deepEqual(voidLines(tpl), [], tpl);
    const r = await check(bridge, BLANKS, tpl);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r.samples[0].output, 'interfaces');
    assert.equal(recs.length, 2, JSON.stringify(r.samples[0].output));
    assert.deepEqual(recs.map(x => x.interface), ['eth0/1', 'eth0/2']);
    assert.deepEqual(recs.map(x => x.description), ['uplink to core', '']);
}));

test('labels with "-", "/", "(…)" and digits name their fields (#509)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(BLANKS);
    const names = new Set(vars(tpl));
    ['interface', 'cfg_max_ipv6_pd_cpe', 'n_802_1p', 'rx_tx_rate_kbps', 'cpe_ip', 'description'].forEach(n => assert.ok(names.has(n), `${n}:\n${tpl}`));
    // A label word with a digit that is the same on every line it labels
    // (two records here) is literal text, not a field (#540): gate 1
    // counts its digits as covered.
    assert.match(tpl, /^802\.1P :\{\{ n_802_1p \| DIGIT \| to_int \}\}$/m, tpl);
    assert.ok(!names.has('n_802_1p_label'), tpl);
    const r = await check(bridge, BLANKS, tpl);
    const recs = records(r.samples[0].output, 'interfaces');
    assert.deepEqual(recs.map(x => x.cfg_max_ipv6_pd_cpe), [16, 8]);
    assert.deepEqual(recs.map(x => x.n_802_1p), [5, 0]);
    assert.deepEqual(recs.map(x => x.rx_tx_rate_kbps), ['100/200', '10/20']);
}));

test('a label that repeats inside a record collects every value (#509)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(BLANKS);
    assert.match(line(tpl, 'cpe_ip'), /joinmatches \| to_list/, tpl);
    const r = await check(bridge, BLANKS, tpl);
    const recs = records(r.samples[0].output, 'interfaces');
    assert.deepEqual(recs[0].cpe_ip, ['192.0.2.21', '192.0.2.22']);
    assert.deepEqual([].concat(recs[1].cpe_ip), ['192.0.2.23']);
}));

test('label: value lines (no padding before the colon) are built as before (#509)', () => {
    const a = 'Hostname: lab-sw-01\nUptime: 3 days\nModel: XR-100 rev 2\n\nHostname: lab-sw-02\nUptime: 9 days\nModel: XR-200 rev 2\n';
    const b = 'Device name = core-a\nSerial = FX1234\n';
    assert.equal(gc.heuristicTemplate([a, b]), [
        '<group name="hostnames*">',
        'Hostname: {{ hostname | re("\\\\S*\\\\d\\\\S*") }}',
        'Uptime: {{ uptime | DIGIT | to_int }} days',
        // The value after the label is named from it, the one after
        // "rev" from both (#516; it was the other way round).
        'Model: {{ model | re("\\\\S*\\\\d\\\\S*") }} rev {{ model_rev | DIGIT | to_int }}',
        '</group>',
        '<group name="device_name">',
        'Device name = {{ device_name }}',
        'Serial = {{ serial | re("\\\\S*\\\\d\\\\S*") }}',
        '</group>',
        '',
    ].join('\n'));
});

test('a table after the records stays a table of its own (#509)', withEngine(async (t, bridge) => {
    const mixed = BLANKS + [
        'Port      Status     Vlan',
        '--------  ---------  ----',
        'Gi1/0/1   connected  10',
        'Gi1/0/2   notconnect 20',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(mixed);
    assert.deepEqual(groupNames(tpl), ['interfaces', 'ports'], tpl);
    const r = await check(bridge, mixed, tpl);
    assert.equal(r.unmatched, 0, tpl);
    assert.equal(records(r.samples[0].output, 'interfaces').length, 2);
    assert.deepEqual(records(r.samples[0].output, 'ports').map(x => x.port), ['Gi1/0/1', 'Gi1/0/2']);
}));

test('a padded value that may be empty is optional once, not wrapped twice (#509, #513)', withEngine(async (t, bridge) => {
    const text = 'Interface   : Gi1/0/1\nDescription :\nSpeed       : 1000\n\nInterface   : Gi1/0/2\nDescription : uplink to core\nSpeed       : 100\n';
    const tpl = gc.heuristicTemplate(text);
    const l = line(tpl, 'description');
    assert.ok(l, tpl);
    assert.doesNotMatch(l, /\(\?:\(\?:/, tpl);
    const r = await check(bridge, text, tpl);
    const recs = records(r.samples[0].output, 'interfaces');
    assert.deepEqual(recs.map(x => x.description), ['', 'uplink to core'], tpl);
}));

test('two samples of padded records give the same group and pass gate 1 (#509)', withEngine(async (t, bridge) => {
    const other = VERBOSE.replace(/4401/g, '4411').replace(/4402/g, '4412').replace(/:1531/g, ':1702');
    const samples = [{ name: 'cmts-a', text: VERBOSE }, { name: 'cmts-b', text: other }];
    const tpl = gc.heuristicTemplate(samples);
    assert.deepEqual(groupNames(tpl), ['mac_addresses'], tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.unmatched, 0, tpl);
}));

test('thousands of padded records build in bounded time (#509, #523)', () => {
    // 2,000 records (52,000 lines): the record path is linear in the
    // input. The bound is loose for slow CI runners.
    const rec = ONE.split('\n').slice(2).join('\n');
    let text = '';
    for (let i = 0; i < 2000; i++) text += rec.replace('4401', String(1000 + i)) + '\n' + '*'.repeat(40) + '\n';
    const t0 = Date.now();
    const tpl = gc.heuristicTemplate(text);
    const ms = Date.now() - t0;
    assert.ok(ms < 15000, `${ms} ms`);
    assert.deepEqual(groupNames(tpl), ['mac_addresses'], tpl);
});

// Review round 1 of #539.

test('a label word with a digit and a quote or "|" is captured with a regex that compiles (#509)', withEngine(async (t, bridge) => {
    const quote = 'Port "A1"        :up\nName             :x\n';
    const pipe = 'Speed 1|2        :5\nName             :x\n';
    for (const [text, name, label] of [[quote, 'port_a1', '"A1"'], [pipe, 'speed_1_2', '1|2']]) {
        const tpl = gc.heuristicTemplate(text);
        // Neither character is written raw inside re("…"): '"' ends the
        // argument and "|" splits the variable's functions.
        const l = line(tpl, `${name}_label`);
        assert.ok(l, tpl);
        assert.doesNotMatch(l.match(/re\("(.*?)"\)/)[1], /["|]/, l);
        const r = await check(bridge, text, tpl);
        assert.equal(r.unmatched, 0, tpl);
        const rec = records(r.samples[0].output, groupNames(tpl)[0])[0];
        assert.equal(rec[`${name}_label`], label, JSON.stringify(r.samples[0].output));
        assert.equal(rec.name, 'x');
    }
}));

test('a record missing its leading label after a separator is a record of its own (#509)', withEngine(async (t, bridge) => {
    // Three records separated by "*" lines; the middle one has no
    // "MAC Address" line.
    const [head, rec2] = VERBOSE.split(/\n\*+\n/);
    const lines = head.split('\n');
    const prompt = lines.slice(0, 2).join('\n');
    const rec1 = lines.slice(2).join('\n');
    const sep = '\n' + '*'.repeat(60) + '\n';
    const middle = rec2.split('\n').filter(l => !l.startsWith('MAC Address')).join('\n');
    const rec3 = rec1.replace('0211.2233.4401', '0211.2233.4403').replace('192.0.2.11', '192.0.2.13');
    const text = prompt + '\n' + rec1 + sep + middle.replace(/\n+$/, '') + sep + rec3.replace(/\n+$/, '') + '\n';
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(groupNames(tpl), ['mac_addresses'], tpl);
    // No field collects two records' values as a list: the separator line
    // starts a record too (it moves from the void group to the record
    // group, so one group matches it).
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
    const starts = tpl.split('\n').filter(l => /_start_/.test(l) && !voidLines(tpl).includes(l));
    assert.deepEqual(starts, ['*'.repeat(60) + ' {{ _start_ }}', 'MAC Address :{{ mac_address | MAC | _start_ }}'], tpl);
    assert.deepEqual(voidLines(tpl), ['cmts-a#show cable modem verbose {{ _start_ }}'], tpl);
    const r = await check(bridge, text, tpl);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r.samples[0].output, 'mac_addresses');
    assert.deepEqual(recs.map(x => x.ip_address), ['192.0.2.11', '192.0.2.12', '192.0.2.13'], JSON.stringify(r.samples[0].output, null, 1));
    assert.deepEqual(recs.map(x => x.mac_address), ['0211.2233.4401', undefined, '0211.2233.4403']);
    assert.deepEqual(recs.map(x => x.cm_id), [5, 5, 5]);
}));

/** letters is a word of lowercase letters only for i (no digit: a digit in a label is captured). */
function letters(i) {
    let s = '';
    do {
        s = String.fromCharCode(97 + (i % 26)) + s;
        i = Math.floor(i / 26);
    } while (i > 0);
    return 'q' + s.padStart(3, 'a');
}

/**
 * nearLinear builds make(n) and make(4n) and checks that the larger one
 * takes a few seconds at most and not much more than four times as long
 * (quadratic work takes sixteen). Each size is timed best of two, after a
 * garbage collection, to steady the small one; a ratio over the limit is
 * tried again, up to three times, so one noisy moment on a shared runner
 * doesn't fail it (quadratic work fails every try).
 */
function nearLinear(make, n) {
    const time = text => {
        let best = Infinity;
        for (let i = 0; i < 2; i++) {
            collect();
            const t0 = process.hrtime.bigint();
            gc.heuristicTemplate(text);
            best = Math.min(best, Number(process.hrtime.bigint() - t0) / 1e6);
        }
        return best;
    };
    let why = '';
    for (let tries = 0; tries < 3; tries++) {
        const small = time(make(n));
        const big = time(make(4 * n));
        // The cap only catches a hang; the ratio below is what catches quadratic
        // work. Shared CI runners have taken 7 s on linear work, so the cap is loose.
        assert.ok(big < 30000, `${4 * n}: ${Math.round(big)} ms`);
        // A floor on the small time keeps timer noise from failing a fast run.
        // 4x the input: linear is ~4x, quadratic 16x; 10x leaves room for a noisy runner.
        if (big < 10 * Math.max(small, 100)) return;
        why = `${n}: ${Math.round(small)} ms, ${4 * n}: ${Math.round(big)} ms`;
    }
    assert.fail(why);
}

/** collect runs a full garbage collection, so a timing doesn't pay for the garbage of the one before. */
const collect = (() => {
    require('node:v8').setFlagsFromString('--expose-gc');
    const run = require('node:vm').runInNewContext('gc');
    return () => run();
})();

test('one record of many distinct labels builds in near-linear time (#509)', () => {
    nearLinear(n => Array.from({ length: n }, (_, i) => `Field ${letters(i)}      :val${i}`).join('\n') + '\n', 12500);
});

test('lines of many numbers with the same unit build in near-linear time (#509)', () => {
    const value = Array.from({ length: 200 }, (_, i) => `${i} pk`).join(', ');
    nearLinear(n => Array.from({ length: n }, (_, i) => `Counter ${letters(i)}     :${value}`).join('\n') + '\n', 750);
});

test('many label/value blocks each before a small table build in near-linear time (#509)', () => {
    const table = 'Port   Status   Speed\nge1    up       fast\nge2    down     slow\n';
    nearLinear(n => Array.from({ length: n }, (_, i) => `Name ${letters(i)}      :v\n\n${table}`).join('\n'), 2000);
});

// #858: every copy of one header lands in one shape bucket of the
// numbered-header lookup (#856), so each row under it was tried against
// every copy, rows x copies. Two samples, so numbered() reads every copy
// in the other sample.
test('many copies of one table header across two samples build in near-linear time (#858)', () => {
    const block = i => `Slot   Card   State   Mode\nSlot ${i % 9 + 1}   up     auto\n`;
    nearLinear(n => {
        const blocks = Array.from({ length: n }, (_, i) => block(i));
        return [blocks.slice(0, n / 2).join('\n'), blocks.slice(n / 2).join('\n')];
    }, 2000);
});

// #540: a digit-bearing label word is literal text only when its template
// line labels two or more sample lines, all with that word, and no other
// label differs from it in its digits alone.
test('a digit-bearing label word on one line only, or that varies, stays a capture (#540)', withEngine(async (t, bridge) => {
    // One record: "802.1P" labels one line, so gate 1 would read it as a
    // value written into the template.
    const one = BLANKS.split('\n\n')[0] + '\n';
    const tpl1 = gc.heuristicTemplate(one);
    assert.ok(line(tpl1, 'n_802_1p_label'), tpl1);
    const r1 = await check(bridge, one, tpl1);
    assert.equal(r1.gate1.passed, true, JSON.stringify(r1.gate1.failures));

    // "ONT IP 0" / "ONT IP 1" in two records: the labels differ in their
    // digits, which TTP's literal (\d+) wouldn't tell apart.
    const rec = n => `Interface      :eth0/${n}\nONT IP 0       :192.0.2.${n}\nONT IP 1       :198.51.100.${n}\n`;
    const ont = rec(1) + '\n' + rec(2);
    const tpl2 = gc.heuristicTemplate(ont);
    assert.ok(line(tpl2, 'ont_ip_0_label'), tpl2);
    assert.ok(line(tpl2, 'ont_ip_1_label'), tpl2);
    const r2 = await check(bridge, ont, tpl2);
    assert.equal(r2.gate1.passed, true, JSON.stringify(r2.gate1.failures));
    assert.equal(r2.unmatched, 0, tpl2);
}));

test('a constant digit-bearing label in two records is literal and passes gate 1 (#540)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(BLANKS);
    assert.ok(!/_label\b/.test(tpl), tpl);
    const r = await check(bridge, BLANKS, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures));
    assert.equal(r.unmatched, 0, tpl);
}));

// #540 review: a digit-bearing word that is the label's only word leaves
// no anchor word when it is literal, so a catch-all value would make the
// line a catch-all; it stays a capture then.
test('a lone digit-bearing label word before a catch-all value stays a capture (#540)', withEngine(async (t, bridge) => {
    const s = 'Device A\nLicense Mode      : Enabled for all\nEncryption-3DES-AES : Enabled for all\n\nDevice B\nLicense Mode      : Disabled here now\nEncryption-3DES-AES : Disabled here now\n';
    const tpl = gc.heuristicTemplate(s);
    assert.ok(line(tpl, 'encryption_3des_aes_label'), tpl);
    const r = await check(bridge, s, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures));
}));

// #540 review: only a word with a letter may be literal; a word of digits
// and punctuation ("Layer 2"'s "2", "1/0") is a value gate 1 wants
// captured however often it repeats.
test('a digits-only label word stays a capture even when constant (#540)', withEngine(async (t, bridge) => {
    const rec = n => `Interface      :eth0/${n}\nLayer 2        :up\nSlot 1/0       :ok\n`;
    const s = rec(1) + '\n' + rec(2);
    const tpl = gc.heuristicTemplate(s);
    assert.ok(line(tpl, 'layer_2_label'), tpl);
    assert.ok(line(tpl, 'slot_1_0_label'), tpl);
    const r = await check(bridge, s, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures));
}));
