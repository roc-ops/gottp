// Tests for editor/js/generate-core.js and editor/js/generate-webllm.js: the
// heuristic generator, candidate checks over the real engine (the built
// gottp.wasm, loaded by ./engine.js), ranking, the model-facing text, the
// ModelRunner (through fakes; no model is downloaded) and provenance. Run
// from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const gc = require('../js/generate-core.js');
const { WEBLLM_VERSION, WEBLLM_URL, createWebLLMRunner } = require('../js/generate-webllm.js');
const { engine } = require('./engine.js');

// templatesFile is the templates.yaml (each template's provenance) of the
// command of parser id, in the library arranged by command (ADR 0005).
const templatesFile = id => `${id.split('/')[0]}/commands/${id.split('/')[2]}/templates.yaml`;

const enc = s => new TextEncoder().encode(s);
const FIXTURES = path.join(__dirname, '..', 'testdata', 'generate');

/** fixtures: each folder under testdata/generate, with its samples. */
function fixtures() {
    return fs.readdirSync(FIXTURES).sort().filter(d => fs.statSync(path.join(FIXTURES, d)).isDirectory()).map(d => ({
        name: d,
        samples: fs.readdirSync(path.join(FIXTURES, d)).filter(f => f.endsWith('.txt')).sort()
            .map(f => ({ name: f.slice(0, -4), text: fs.readFileSync(path.join(FIXTURES, d, f), 'utf8') })),
    }));
}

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

const PRIVATE_IP = /\b(?:10\.\d+\.\d+\.\d+|172\.(?:1[6-9]|2\d|3[01])\.\d+\.\d+|192\.168\.\d+\.\d+)\b/;
const DOC_IP = /^(?:192\.0\.2|198\.51\.100|203\.0\.113)\.\d+$/;

// -------------------------------------------------------------- fixtures

test('fixtures use only documentation IPs and locally administered MACs', () => {
    for (const fx of fixtures()) {
        for (const s of fx.samples) {
            const ips = s.text.match(/\b\d{1,3}(?:\.\d{1,3}){3}\b/g) || [];
            ips.filter(ip => !/^(?:255\.|0\.0\.0\.0$)/.test(ip)).forEach(ip => assert.match(ip, DOC_IP, `${fx.name}/${s.name}: ${ip}`));
            const macs = s.text.match(/\b[0-9a-f]{2}(?::[0-9a-f]{2}){5}\b|\b[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}\b/gi) || [];
            macs.forEach(mac => {
                const first = parseInt(mac.replace(/[:.]/g, '').slice(0, 2), 16);
                assert.equal(first & 0x02, 0x02, `${fx.name}/${s.name}: ${mac} is not locally administered`);
            });
        }
    }
});

// ------------------------------------------------------------- heuristic

test('heuristicTemplate keeps to the generated-template rules', () => {
    for (const fx of fixtures()) {
        const t = gc.heuristicTemplate(fx.samples);
        // Groups, and under allowlist version 4 (#561) a legend's <lookup>,
        // read only by lookup("NAME", add_field="FIELD"): a code column's
        // code reads its legend (#605, route-table's "Codes:" line). Gate 1
        // checks the lookup's pairs against the legend (the tests of #561).
        const tags = t.match(/<\/?([a-z]+)/g).map(x => x.replace(/[</]/g, ''));
        assert.deepEqual([...new Set(tags)].filter(x => x !== 'lookup'), ['group'], `${fx.name}: tags other than <group> and <lookup>`);
        // A lookup is a json table with a plain name and no other attribute.
        (t.match(/<lookup\b[^>]*>/g) || []).forEach(l => assert.match(l, /^<lookup name="[a-z_]+" load="json">$/, `${fx.name}: ${l}`));
        assert.doesNotMatch(t, /_line_|\|\s*(?:ROW|PHRASE)\b|_headers_/, fx.name);
        assert.doesNotMatch(t, /\| *(?:replace|resub|sformat|set|strip|contains|equal|macro|record)\b/, fx.name);
        assert.doesNotMatch(t.replace(/\| *lookup\("[a-z_]+", add_field="[a-z0-9_]+"\)/g, ''), /\| *lookup\b/, fx.name);
        // Every line sits inside a group (a <lookup> is a table, outside them).
        let depth = 0;
        t.replace(/<lookup [^>]*>\n[^\n]*\n<\/lookup>\n/g, '').split('\n').filter(Boolean).forEach(l => {
            if (/^<group/.test(l)) depth++;
            else if (l === '</group>') depth--;
            else assert.ok(depth > 0, `${fx.name}: line outside a group: ${l}`);
        });
        // Void group lines are literal words with {{ _start_ }}, or separators.
        const voids = t.match(/<group void="">\n([\s\S]*?)\n<\/group>/);
        if (voids) {
            voids[1].split('\n').forEach(l => {
                const vars = l.match(/\{\{[^}]*\}\}/g) || [];
                assert.ok(vars.length > 0, `${fx.name}: void line with no variable: ${l}`);
                vars.forEach(v => assert.match(v, /^\{\{ (?:_start_|ignore\("[-=_~#:/\\*+.]+"\)) \}\}$/, `${fx.name}: ${v}`));
            });
        }
        // An ORPHRASE never stands alone on a line.
        t.split('\n').filter(l => /ORPHRASE/.test(l)).forEach(l => {
            assert.ok((l.match(/\{\{/g) || []).length > 1 || /(^|\s)[A-Za-z]{2,}[:=]?\s+\{\{/.test(l), `${fx.name}: lone ORPHRASE: ${l}`);
        });
    }
});

test('heuristicTemplate considers every sample, not just the first', () => {
    const one = 'Hostname : lab-sw-01\nUptime : 3 days\n';
    const two = 'Hostname : lab-sw-02\nUptime : 9 days\nFan speed : 4200 rpm\n';
    const t = gc.heuristicTemplate([one, two]);
    // Seen once, a label's value can't be told from fixed words: all of it is captured.
    assert.match(t, /Fan speed : \{\{ fan_speed \| ORPHRASE \}\}/);
    assert.match(t, /Uptime : \{\{ uptime \| DIGIT \| to_int \}\} days/);
    // Values that differ between samples are captured; the same text everywhere stays literal.
    assert.equal(gc.heuristicTemplate([{ name: 'a', text: one }]), gc.heuristicTemplate(one));
});

test('heuristicTemplate captures every digit-bearing token and needs no <template> wrapper', () => {
    const t = gc.heuristicTemplate('Copyright (c) 2019-2026 Example Networks\nslot 1/0 is up\n');
    assert.doesNotMatch(t, /<template/);
    assert.match(t, /Copyright \(c\) \{\{ copyright \| re\("\\\\S\*\\\\d\\\\S\*"\) \}\} Example Networks/);
    assert.match(t, /slot \{\{ slot \| re\(/);
});

test('heuristicTemplate adds exclude("<header word>") only when a data row would match the header', () => {
    // Every column is plain words. A row line of untyped words alone is
    // typed from its values (#530): the shape that keeps the header off
    // ("[a-z]+" isn't "Name") goes on the first column, so the row needs
    // no exclude.
    const words = 'Name      State     Role\nalpha     active    primary\nbravo     standby   backup\n';
    const t = gc.heuristicTemplate([words, 'Name      State     Role\ncharlie   active    primary\n']);
    assert.match(t, /\{\{ name \| re\("\[a-z\]\+"\) \}\} \{\{ state \}\} \{\{ role \}\}/);
    assert.doesNotMatch(t, /exclude/);
    // A typed column keeps the header out: no exclude.
    const typed = gc.heuristicTemplate('Port  Vlan  State\nGi1   10    up\nGi2   20    down\n');
    assert.doesNotMatch(typed, /exclude/);
});

test('heuristicTemplate on nothing gives an empty template', () => {
    assert.equal(gc.heuristicTemplate([]), '');
    assert.equal(gc.heuristicTemplate('\n\n'), '');
});

test('the heuristic passes gate 1 on most fixtures', withEngine(async (t, bridge) => {
    const all = fixtures();
    let passed = 0;
    for (const fx of all) {
        const tpl = gc.heuristicTemplate(fx.samples);
        const r = await gc.checkCandidate(bridge, { samples: fx.samples }, tpl, { generator: 'heuristic' });
        assert.equal(r.error, '', fx.name);
        if (r.gate1.passed) passed++;
        t.diagnostic(`${fx.name}: gate 1 ${r.gate1.passed ? 'pass' : 'FAIL'}, unmatched ${r.unmatched}, digit tokens ${r.capturedDigitTokens}, groups ${r.groups}` +
            (r.gate1.passed ? '' : `: ${r.gate1.failures.map(f => f.rule).join(', ')}`));
    }
    t.diagnostic(`heuristic gate 1 pass rate: ${passed}/${all.length}`);
    assert.ok(all.length >= 6, 'at least six fixtures');
    assert.ok(passed / all.length >= 0.8, `pass rate ${passed}/${all.length}`);
}));

test('the exclude the heuristic adds passes gate 1 (the header is ignored, not a record)', withEngine(async (t, bridge) => {
    const samples = ['Name      State     Role\nalpha     active    primary\nbravo     standby   backup\n', 'Name      State     Role\ncharlie   active    primary\n'];
    const r = await gc.checkCandidate(bridge, { samples }, gc.heuristicTemplate(samples), { generator: 'heuristic' });
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    assert.deepEqual(r.samples[0].output, [{ names: [{ name: 'alpha', role: 'primary', state: 'active' }, { name: 'bravo', role: 'backup', state: 'standby' }] }]);
}));

test('the heuristic passes gate 1 on harder shapes', withEngine(async (t, bridge) => {
    const cases = {
        // label=value with no space: a value, not a label (no empty group).
        'no-space-kv': ['cpu=12%\nmem=40%\nname=edge-1\n'],
        // A colon inside a value, and a digit-bearing word after a lead.
        'colon-value': ['Boot image:flash:/img-1.2.bin\npath C:\\dir\\x1 size 10\n'],
        // A table drawn with "|": no ORPHRASE without an anchoring word.
        'pipe-table': ['+------+--------+\n| Port | Status |\n+------+--------+\n| 1    | up     |\n| 2    | down   |\n+------+--------+\n'],
        // A column renamed between software versions: still one table.
        'renamed-column': ['Port   Status  Vlan\nGi1    up      10\nGi2    down    20\n', 'Port   State   Vlan\nGi3    up      30\n'],
        // Values wider than their columns: word positions.
        'uneven-columns': ['Network          Next Hop        Metric LocPrf\n* 192.0.2.0/24   198.51.100.1         0    100\n> 203.0.113.0/24 198.51.100.22       10    100\n'],
    };
    for (const [name, samples] of Object.entries(cases)) {
        const tpl = gc.heuristicTemplate(samples);
        assert.doesNotMatch(tpl, /<group name="[^"]*">\n<\/group>/, `${name}: empty group`);
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.ok(r.gate1.passed, `${name}:\n${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
    }
    const renamed = gc.heuristicTemplate(cases['renamed-column']);
    assert.equal(gc.countGroups(renamed), 2, renamed);
}));

test('tag-like text is written as escaped literal text, brace-bearing text is captured or ignored, so the heuristic draft compiles and matches (#493, #499)', withEngine(async (t, bridge) => {
    const cases = {
        // The issue's sample: "<group>" in a repeated data line.
        'group-tag': {
            samples: [{ name: 'lab-1', text: 'Members: <group> 5 ports\nMembers: <group> 7 ports\n' }, { name: 'lab-2', text: 'Members: <group> 12 ports\n' }],
            output: [{ members: [{ members: 5 }, { members: 7 }] }],
        },
        // A tag pair on a data line, and a self-closing tag.
        'b-pair': {
            samples: ['Desc: <b>bold</b> one\nDesc: <b>bold</b> two\nBreak: <br/> 5\nBreak: <br/> 6\n'],
        },
        // Tag-like text on ignored (void) lines: a banner, a closing tag, a
        // tag the allowlist leaves out, an ampersand, template braces.
        'void-tags': {
            samples: ['Use <macro> here\nBanner </group> & <b>bold</b>\nNote {{ x }} and }} too\nName: alpha 5\n'],
            output: [{ info: { name: 'alpha 5' } }],
        },
        // Braces before a section's start value.
        'brace-lead': {
            samples: ['Slot {{ 1\n  card 5 up\nSlot {{ 2\n  card 6 down\n'],
        },
    };
    for (const [name, c] of Object.entries(cases)) {
        const tpl = gc.heuristicTemplate(c.samples);
        const r = await gc.checkCandidate(bridge, { samples: c.samples }, tpl, { generator: 'heuristic' });
        assert.ok(r.gate1.passed, `${name}:\n${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
        if (c.output) assert.deepEqual(r.samples[0].output, c.output, `${name}:\n${tpl}`);
    }
    // A tag-like word is escaped literal text, not a constant field.
    const tpl = gc.heuristicTemplate(cases['group-tag'].samples);
    assert.match(tpl, /^Members: &lt;group&gt; \{\{ members \| DIGIT \| to_int \}\} ports$/m, tpl);
    const pair = gc.heuristicTemplate(cases['b-pair'].samples);
    assert.match(pair, /^Desc: &lt;b&gt;bold&lt;\/b&gt; \{\{ /m, pair);
    assert.match(pair, /^Break: &lt;br\/&gt; \{\{ /m, pair);
    // On a void line it is escaped too; "&" is an entity, braces are
    // ignored with a literal regex.
    const voids = gc.heuristicTemplate(cases['void-tags'].samples);
    assert.match(voids, /^Banner &lt;\/group&gt; &amp; &lt;b&gt;bold&lt;\/b&gt; \{\{ _start_ \}\}$/m, voids);
    assert.match(voids, /^Note \{\{ ignore\("\\\\\{\\\\\{"\) \}\} x /m, voids);
    assert.doesNotMatch(voids, /<(?!\/?group)/, voids);
}));

test('a brace-bearing word holding a quote or a backslash on a void line is ignored literally; "|" is the limit (#496)', withEngine(async (t, bridge) => {
    // '"' is quoted with "'", "'" with '"', and "\\" is escaped.
    const cases = [
        ['Desc "{{" here', /^Desc \{\{ ignore\('"\\\\\{\\\\\{"'\) \}\} here \{\{ _start_ \}\}$/m],
        ['Note \'}}\' here', /^Note \{\{ ignore\("'\\\\\}\\\\\}'"\) \}\} here \{\{ _start_ \}\}$/m],
        ['Path a\\{{ here', /^Path \{\{ ignore\("a\\\\\\\\\\\\\{\\\\\{"\) \}\} here \{\{ _start_ \}\}$/m],
    ];
    for (const [line, want] of cases) {
        const samples = [`${line}\nName: alpha 5\n`];
        const tpl = gc.heuristicTemplate(samples);
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.ok(r.gate1.passed, `${line}:\n${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
        assert.deepEqual(r.samples[0].output, [{ info: { name: 'alpha 5' } }], tpl);
        assert.match(tpl, want, tpl);
    }
    // The limit: "|" splits ignore()'s functions, and a word holding both
    // quote characters can't be quoted, so such a void line is left out
    // and gate 1 reports it unmatched.
    for (const line of ['Pipe a|{{ here', 'Both "{{\' here']) {
        const samples = [`${line}\nName: alpha 5\n`];
        const tpl = gc.heuristicTemplate(samples);
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.deepEqual(r.gate1.failures.map(f => f.rule), ['unmatched-line'], `${line}:\n${tpl}`);
    }
    // A tag-like word with a quote, a backslash or "|" is plain escaped text.
    for (const line of ['Desc "<b>" here', 'Path a\\<p> here', 'Pipe a|<b> here']) {
        const samples = [`${line}\nName: alpha 5\n`];
        const tpl = gc.heuristicTemplate(samples);
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.ok(r.gate1.passed, `${line}:\n${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
        assert.doesNotMatch(tpl, /ignore\(/, tpl);
    }
}));

// ------------------------------------------------------- candidate checks

const TABLE = ['Port  Vlan  State\nGi1   10    up\nGi2   20    down\n', 'Port  Vlan  State\nGi7   30    up\n'];

test('checkCandidate reports gate 1 failures and unmatched lines per sample', withEngine(async (t, bridge) => {
    // No void group: each sample's header is unmatched.
    const tpl = '<group name="ports*">\n{{ port | re("\\\\S*\\\\d\\\\S*") }} {{ vlan | DIGIT | to_int }} {{ state }}\n</group>\n';
    const r = await gc.checkCandidate(bridge, { samples: TABLE }, tpl, { generator: 'model' });
    assert.equal(r.error, '');
    assert.equal(r.gate1.passed, false);
    assert.equal(r.gate2, null);
    assert.deepEqual(r.samples.map(s => [s.sample, s.unmatched, s.unmatchedLines, s.gate1Passed]), [['sample-1', 1, [1], false], ['sample-2', 1, [1], false]]);
    assert.equal(r.unmatched, 2);
    assert.deepEqual(r.gate1.failures.map(f => f.rule), ['unmatched-line', 'unmatched-line']);
    assert.equal(r.capturedDigitTokens, 6);
    assert.deepEqual(r.samples[1].output, [{ ports: [{ port: 'Gi7', state: 'up', vlan: 30 }] }]);
    assert.equal(r.groups, 1);
    assert.equal(r.allowlistVersion, await gc.latestAllowlistVersion(bridge));

    // With the header ignored it passes.
    const ok = await gc.checkCandidate(bridge, { samples: TABLE }, '<group void="">\nPort Vlan State {{ _start_ }}\n</group>\n' + tpl);
    assert.ok(ok.gate1.passed, JSON.stringify(ok.gate1.failures));
    assert.equal(ok.unmatched, 0);
    assert.deepEqual(ok.samples.map(s => s.gate1Passed), [true, true]);
}));

test('checkCandidate checks a candidate as generated: leaving the allowlist and catch-alls fail', withEngine(async (t, bridge) => {
    const tpl = '<group void="">\nPort Vlan State {{ _start_ }}\n</group>\n<group name="ports*">\n{{ port | replace("Gi", "G") }} {{ vlan | DIGIT }} {{ state }}\n</group>\n';
    const r = await gc.checkCandidate(bridge, { samples: TABLE }, tpl, { generator: 'heuristic' });
    assert.equal(r.gate1.passed, false);
    assert.ok(r.gate1.failures.some(f => f.rule === 'allowlist'), JSON.stringify(r.gate1.failures));
    assert.deepEqual(r.samples.map(s => s.gate1Passed), [false, false], 'a template failure fails every sample');

    const all = await gc.checkCandidate(bridge, { samples: TABLE }, '<group name="lines*">\n{{ line | ROW }}\n</group>\n');
    assert.ok(all.gate1.failures.some(f => f.rule === 'catch-all'), JSON.stringify(all.gate1.failures));

    // A template that doesn't compile matches nothing: every line is unmatched,
    // so it ranks below a near-miss.
    const broken = await gc.checkCandidate(bridge, { samples: TABLE }, '<group name="x">\n{{ a | nosuchfunction }}\n');
    assert.equal(broken.gate1.passed, false);
    assert.ok(broken.gate1.failures.length > 0);
    assert.deepEqual(broken.samples.map(s => [s.unmatched, s.output]), [[3, null], [2, null]]);
    const near = await gc.checkCandidate(bridge, { samples: TABLE }, '<group name="ports*">\n{{ port | re("\\\\S*\\\\d\\\\S*") }} {{ vlan | DIGIT | to_int }} {{ state }}\n</group>\n');
    assert.equal(near.unmatched, 2);
    assert.deepEqual(gc.rankCandidates([broken, near]), [near, broken]);

    await assert.rejects(gc.checkCandidate(bridge, { samples: TABLE }, near.template, { generator: 'human' }), /heuristic, model or hybrid/);
}));

test('checkCandidate runs gate 2 when a schema is given', withEngine(async (t, bridge) => {
    const schema = 'module gen-ports {\n  yang-version 1.1;\n  namespace "urn:example:gen-ports";\n  prefix gp;\n' +
        '  container ports {\n    config false;\n    list port {\n      leaf port { type string; mandatory true; }\n      leaf vlan { type uint16; mandatory true; }\n      leaf state { type string; }\n    }\n  }\n}\n';
    const head = '<group void="">\nPort Vlan State {{ _start_ }}\n</group>\n';
    const good = head + '<group name="ports*" yang="gen-ports:ports/port">\n{{ port | re("\\\\S*\\\\d\\\\S*") }} {{ vlan | DIGIT | to_int }} {{ state }}\n</group>\n';
    const r = await gc.checkCandidate(bridge, { samples: TABLE, schema }, good);
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    assert.ok(r.gate2 && r.gate2.passed, JSON.stringify(r.gate2));
    assert.deepEqual(r.samples.map(s => s.gate2Passed), [true, true]);

    // A renamed capture breaks the schema's mandatory leaf.
    const bad = good.replace('{{ port |', '{{ name |');
    const b = await gc.checkCandidate(bridge, { samples: TABLE, schema }, bad);
    assert.ok(b.gate1.passed);
    assert.equal(b.gate2.passed, false);
    assert.ok(b.gate2.failures.some(f => f.rule === 'yang-error'), JSON.stringify(b.gate2.failures));
}));

test('checkCandidate takes a parser of an open library: its samples, schema and identity', withEngine(async (t, bridge) => {
    const D = 'example-os/1-2-3-a/show-interfaces-brief';
    const files = {
        'library.yaml': enc('format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n'),
        'example-os/platform.yaml': enc('platform: Example OS\n'),
        [`${D}/manifest.yaml`]: enc('format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n  edge-2:\n    software_version: unknown\n    version_source: unknown\n    expect_empty: true\n'),
        [`${D}/template.ttp`]: enc('<group name="interfaces*">\n{{ name | re("Gi\\\\S+") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n'),
        [`${D}/samples/edge-1.txt`]: enc('Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n'),
        [`${D}/samples/edge-2.txt`]: enc(''),
    };
    // A human-made parser's allowlist breach is a warning, but a candidate is checked as generated.
    const tpl = '<group name="interfaces*">\n{{ name | re("\\\\S*\\\\d\\\\S*") }} {{ ip | IP }} {{ status | replace("up", "UP") }}\n</group>\n';
    const r = await gc.checkCandidate(bridge, { files, parserDir: D }, tpl, { generator: 'hybrid' });
    assert.equal(r.error, '');
    assert.deepEqual(r.samples.map(s => s.sample), ['edge-1', 'edge-2']);
    assert.ok(r.gate1.failures.some(f => f.rule === 'allowlist'), JSON.stringify(r.gate1.failures));
    const fine = await gc.checkCandidate(bridge, { files, parserDir: D }, tpl.replace(' | replace("up", "UP")', ''), { generator: 'hybrid' });
    assert.ok(fine.gate1.passed, JSON.stringify(fine.gate1.failures));
    assert.deepEqual(fine.samples[0].output, [{ interfaces: [{ ip: '192.0.2.1', name: 'Gi0/0', status: 'up' }, { ip: '198.51.100.2', name: 'Gi0/1', status: 'down' }] }]);
    assert.equal(fine.unmatched, 0);
}));

test('checkCandidate with no samples says so', withEngine(async (t, bridge) => {
    const r = await gc.checkCandidate(bridge, { samples: [] }, '<group name="a">\na {{ b }}\n</group>\n');
    assert.match(r.error, /no samples/);
    assert.equal(r.gate1.passed, false);
}));

test('the few-shot examples pass gate 1 on their own inputs', withEngine(async (t, bridge) => {
    for (const ex of gc.FEWSHOT) {
        const r = await gc.checkCandidate(bridge, { samples: [ex.input] }, ex.template, { generator: 'model' });
        assert.ok(r.gate1.passed, `${ex.template}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
    }
}));

// --------------------------------------------------------------- ranking

test('rankCandidates: gate 1 first, then fewer unmatched, more digits, fewer groups; ties keep input order', () => {
    const c = (id, passed, unmatched, digits, groups, extra = {}) => Object.assign({ id, gate1: { passed }, unmatched, capturedDigitTokens: digits, groups }, extra);
    const ranked = gc.rankCandidates([
        c('heuristic', false, 0, 50, 1),
        c('model', true, 0, 10, 3),
        c('hybrid', true, 0, 10, 2),
        c('model-2', true, 0, 12, 4),
        c('broken', false, 0, 0, 0, { error: 'engine failed' }),
        c('model-3', false, 3, 99, 1),
    ]);
    assert.deepEqual(ranked.map(r => r.id), ['model-2', 'hybrid', 'model', 'heuristic', 'model-3', 'broken']);
    const tie = gc.rankCandidates([c('heuristic', true, 0, 5, 2), c('model', true, 0, 5, 2), c('hybrid', true, 0, 5, 2)]);
    assert.deepEqual(tie.map(r => r.id), ['heuristic', 'model', 'hybrid']);
    const lessUnmatched = gc.rankCandidates([c('a', false, 4, 50, 1), c('b', false, 1, 0, 9)]);
    assert.deepEqual(lessUnmatched.map(r => r.id), ['b', 'a']);
});

test('countGroups and digitTokens', () => {
    assert.equal(gc.countGroups('<group void="">\nx {{ _start_ }}\n</group>\n<group name="a*">\n<group>\n</group>\n</group>'), 3);
    assert.equal(gc.digitTokens([{ a: 'Gi0/1', b: 3, c: 'up', d: ['uplink 2 core', { e: null }] }]), 3);
});

// ------------------------------------------------------- model-facing text

test('buildMessages: rules, compliant few-shot examples with documentation IPs, then every shown sample', () => {
    const msgs = gc.buildMessages([{ name: 'a', text: 'Hostname : lab-sw-01\n' }, { name: 'b', text: 'Hostname : lab-sw-02\n' }], { command: 'show system' });
    assert.equal(msgs[0].role, 'system');
    assert.match(msgs[0].content, /void=""/);
    assert.equal(msgs.length, 1 + 2 * gc.FEWSHOT.length + 1);
    const last = msgs[msgs.length - 1].content;
    assert.match(last, /^CLI command: show system\n/);
    assert.match(last, /Output 1:[\s\S]*lab-sw-01[\s\S]*Output 2:[\s\S]*lab-sw-02/);
    const all = msgs.map(m => m.content).join('\n');
    assert.doesNotMatch(all, PRIVATE_IP);
    (all.match(/\b\d{1,3}(?:\.\d{1,3}){3}\b/g) || []).filter(ip => !/^255\./.test(ip)).forEach(ip => assert.match(ip, DOC_IP));
    gc.FEWSHOT.forEach(ex => {
        assert.doesNotMatch(ex.template, /_line_|\| *ROW|exclude|<vars|<macro/);
    });
});

test('buildMessages cuts long samples and adds a draft, a reference doc and a refine round', () => {
    const long = Array.from({ length: 100 }, (_, i) => `line ${i}`).join('\n');
    const msgs = gc.buildMessages(long, {
        maxLines: 5, fewShot: false, referenceDoc: 'x'.repeat(50), maxDocChars: 10, draft: '<group name="d">\nd {{ d }}\n</group>',
        previous: { template: '<group name="p">\np {{ p }}\n</group>', feedback: '- bad' },
    });
    assert.equal(msgs.length, 2);
    const u = msgs[1].content;
    assert.match(u, /line 4\n\.\.\. \(95 more lines\)/);
    assert.doesNotMatch(u, /line 5\n/);
    assert.match(u, /xxxxxxxxxx\n\.\.\./);
    assert.match(u, /Start from this draft template[\s\S]*d \{\{ d \}\}/);
    assert.match(u, /Your previous template was:[\s\S]*Problems with it:\n- bad/);
    const many = gc.buildMessages(['a 1', 'b 2', 'c 3', 'd 4'], { fewShot: false, maxSamples: 2 });
    assert.match(many[1].content, /these 2 outputs/);
    assert.doesNotMatch(many[1].content, /c 3/);
});

test('buildFeedback quotes the failing lines and the person\'s note', () => {
    const failures = [
        { rule: 'unmatched-line', message: 'no template line matches this sample line', sample: 'edge-1', lines: [1] },
        { rule: 'uncaptured-digits', message: 'digit-bearing token "1/0" is not inside a captured variable', sample: 'edge-1', lines: [2], template_line: 3, template_text: 'slot 1/0 {{ status }}' },
    ];
    const fb = gc.buildFeedback(failures, '  name the first column port  ', { samples: [{ name: 'edge-1', text: 'Port State\nslot 1/0 up\n' }] });
    assert.match(fb, /^- No template line matches this line.*\n {4}edge-1 line 1: Port State/);
    assert.match(fb, /template line 3: slot 1\/0 \{\{ status \}\}\n {4}edge-1 line 2: slot 1\/0 up/);
    assert.match(fb, /- The user says: name the first column port$/);
    assert.equal(gc.buildFeedback([], ''), '');
    const many = gc.buildFeedback(Array.from({ length: 20 }, () => failures[0]), '', { maxItems: 3 });
    assert.match(many, /and 17 more failures/);
});

test('extractTemplate takes the template out of a model reply', () => {
    const g = '<group name="a">\na {{ b }}\n</group>';
    assert.equal(gc.extractTemplate('Here:\n```ttp\n' + g + '\n```\nDone.'), g + '\n');
    assert.equal(gc.extractTemplate('<think>try ```x``` first</think>\n```\n' + g + '\n```'), g + '\n');
    assert.equal(gc.extractTemplate('```json\n{}\n```\n```xml\n' + g + '\n```'), g + '\n');
    assert.equal(gc.extractTemplate('```ttp\n' + g + '\n'), g + '\n', 'unterminated fence');
    assert.equal(gc.extractTemplate(g), g + '\n', 'no fence');
});

// ----------------------------------------------------------- model runner

/** fakeRunner is a ModelRunner that answers from a list of replies. */
function fakeRunner(replies) {
    const calls = [];
    return {
        modelId: 'fake-model', modelVersion: 'fake-1', calls,
        loaded: false,
        async load(progress) {
            if (progress) progress({ progress: 1, text: 'ready' });
            this.loaded = true;
        },
        async generate(messages, { signal } = {}) {
            calls.push(messages);
            if (signal && signal.aborted) throw Object.assign(new Error('aborted'), { name: 'AbortError' });
            return replies.shift();
        },
        async unload() {
            this.loaded = false;
        },
    };
}

test('modelCandidate prompts a runner and extracts its template', async () => {
    const runner = fakeRunner(['```ttp\n<group name="a">\na {{ b }}\n</group>\n```']);
    assert.ok(gc.isModelRunner(runner));
    assert.equal(gc.isModelRunner({ load() {} }), false);
    await runner.load();
    const out = await gc.modelCandidate(runner, ['a 1'], { command: 'show a' });
    assert.equal(out.template, '<group name="a">\na {{ b }}\n</group>\n');
    assert.equal(runner.calls.length, 1);
    assert.match(runner.calls[0][runner.calls[0].length - 1].content, /CLI command: show a/);
    const ac = new AbortController();
    ac.abort();
    await assert.rejects(gc.modelCandidate(runner, ['a 1'], { signal: ac.signal }), { name: 'AbortError' });
    await assert.rejects(gc.modelCandidate({}, ['a 1']), TypeError);
});

/** fakeWebLLM is a stand-in for the @mlc-ai/web-llm module. */
function fakeWebLLM(opts = {}) {
    const log = [];
    const mod = {
        log,
        async CreateMLCEngine(modelId, config) {
            log.push(['create', modelId, Object.keys(config).sort()]);
            config.initProgressCallback({ progress: 0.5, text: 'Fetching param cache[1/2]' });
            config.initProgressCallback({ progress: 1, text: 'Finished' });
            let pending = null;
            return {
                chat: {
                    completions: {
                        create(req) {
                            log.push(['create-completion', req.messages.length, req.temperature, req.max_tokens]);
                            if (opts.hang) {
                                return new Promise((resolve, reject) => { pending = reject; });
                            }
                            return Promise.resolve({ choices: [{ message: { content: 'reply to ' + req.messages[req.messages.length - 1].content } }] });
                        },
                    },
                },
                interruptGenerate() {
                    log.push(['interrupt']);
                    if (pending) pending(new Error('interrupted'));
                },
                async unload() {
                    log.push(['unload']);
                },
            };
        },
    };
    return mod;
}

test('the WebLLM runner imports WebLLM lazily, pinned, and drives it as a ModelRunner', async () => {
    assert.match(WEBLLM_VERSION, /^\d+\.\d+\.\d+$/);
    assert.equal(WEBLLM_URL, `https://cdn.jsdelivr.net/npm/@mlc-ai/web-llm@${WEBLLM_VERSION}/+esm`);
    const web = fakeWebLLM();
    let imports = 0;
    const runner = createWebLLMRunner('Example-Coder-3B-q4f16_1-MLC', { importer: async () => { imports++; return web; }, maxTokens: 256 });
    assert.ok(gc.isModelRunner(runner));
    assert.equal(imports, 0, 'nothing is imported until load()');
    await assert.rejects(runner.generate([{ role: 'user', content: 'x' }]), /not loaded/);
    const progress = [];
    await Promise.all([runner.load(p => progress.push(p)), runner.load()]);
    assert.equal(imports, 1);
    assert.deepEqual(progress, [{ progress: 0.5, text: 'Fetching param cache[1/2]' }, { progress: 1, text: 'Finished' }]);
    assert.deepEqual(web.log[0], ['create', 'Example-Coder-3B-q4f16_1-MLC', ['initProgressCallback']]);
    const reply = await runner.generate([{ role: 'system', content: 's' }, { role: 'user', content: 'u' }]);
    assert.equal(reply, 'reply to u');
    assert.deepEqual(web.log[1], ['create-completion', 2, 0.2, 256]);
    await runner.unload();
    assert.deepEqual(web.log[2], ['unload']);
    await assert.rejects(runner.generate([{ role: 'user', content: 'x' }]), /not loaded/);
    assert.equal(gc.buildProvenance({ generator: 'model', runner }).model_id, 'Example-Coder-3B-q4f16_1-MLC');
    assert.equal(runner.modelVersion, `web-llm@${WEBLLM_VERSION}`);
});

test('the WebLLM runner interrupts generation when its signal aborts', async () => {
    const web = fakeWebLLM({ hang: true });
    const runner = createWebLLMRunner('m', { importer: async () => web });
    await runner.load();
    const ac = new AbortController();
    const p = runner.generate([{ role: 'user', content: 'x' }], { signal: ac.signal });
    ac.abort();
    await assert.rejects(p, { name: 'AbortError' });
    assert.ok(web.log.some(e => e[0] === 'interrupt'));
    const pre = new AbortController();
    pre.abort();
    await assert.rejects(runner.generate([{ role: 'user', content: 'x' }], { signal: pre.signal }), { name: 'AbortError' });
    // unload() while a load is still running: the model it makes is freed.
    let release;
    const slowWeb = fakeWebLLM();
    let calls = 0;
    const slow = createWebLLMRunner('m', { importer: () => (calls++ === 0 ? new Promise(r => { release = () => r(slowWeb); }) : Promise.resolve(fakeWebLLM())) });
    const loading = slow.load();
    await new Promise(r => setImmediate(r));
    await slow.unload();
    release();
    await assert.rejects(loading, /unloaded while it loaded/);
    assert.deepEqual(slowWeb.log.map(e => e[0]), ['create', 'unload']);
    await assert.rejects(slow.generate([{ role: 'user', content: 'x' }]), /not loaded/);
    await slow.load();
    assert.equal(await slow.generate([{ role: 'user', content: 'y' }]), 'reply to y');
    // A failed import can be retried.
    let n = 0;
    const flaky = createWebLLMRunner('m', { importer: async () => { if (n++ === 0) throw new Error('offline'); return fakeWebLLM(); } });
    await assert.rejects(flaky.load(), /offline/);
    await flaky.load();
});

// ------------------------------------------------------------- provenance

test('buildProvenance gives the fields manifest.yaml records', async () => {
    const hash = await gc.referenceDocHash('abc');
    assert.equal(hash, 'sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    assert.deepEqual(gc.buildProvenance({ generator: 'hybrid', modelId: 'm', modelVersion: 'v1', allowlistVersion: 2, referenceDoc: { name: 'cli-guide.pdf', hash } }), {
        generator: 'hybrid', model_id: 'm', model_version: 'v1', generator_version: gc.GENERATOR_VERSION, allowlist_version: 2,
        reference_doc: { name: 'cli-guide.pdf', hash },
    });
    assert.deepEqual(gc.buildProvenance({ generator: 'heuristic', modelId: 'ignored', allowlistVersion: 2 }), { generator: 'heuristic', generator_version: gc.GENERATOR_VERSION, allowlist_version: 2 });
    assert.throws(() => gc.buildProvenance({ generator: 'human' }), /heuristic, model or hybrid/);
    assert.throws(() => gc.buildProvenance({ referenceDoc: { name: 'x', hash: 'md5:1' } }), /sha256/);
});

test('the provenance goes through the engine\'s generated save', withEngine(async (t, bridge) => {
    const files = {
        'library.yaml': enc('format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n'),
        'example-os/platform.yaml': enc('platform: Example OS\n'),
    };
    const samples = gc.normalizeSamples(TABLE);
    const template = gc.heuristicTemplate(samples);
    const check = await gc.checkCandidate(bridge, { samples }, template, { generator: 'heuristic' });
    assert.ok(check.gate1.passed, JSON.stringify(check.gate1.failures));
    const provenance = gc.buildProvenance({ generator: 'model', modelId: 'example-model', modelVersion: 'v1', allowlistVersion: check.allowlistVersion });
    const res = await bridge.engineSaveGenerated(files, {
        platform: 'Example OS', software_version: 'unknown', command: 'show ports', template, schema: null, provenance,
        samples: samples.map(s => ({ name: s.name, text: s.text, expect_empty: false })), created: '2026-12-03T10:00:00Z',
    });
    assert.equal(res.error, '', JSON.stringify(res.problems));
    const manifest = new TextDecoder().decode(res.files[templatesFile(res.result.path)]);
    assert.match(manifest, /model_id: example-model/);
    assert.match(manifest, /model_version: v1/);
    assert.match(manifest, new RegExp(`generator_version: ${gc.GENERATOR_VERSION}`));
    assert.match(manifest, new RegExp(`allowlist_version: ${check.allowlistVersion}`));

    assert.match(manifest, /generator: model\n/);

    // The save records the true provenance: a heuristic candidate's
    // generator (no model), the allowlist version it was checked under, and
    // the reference doc's name and hash, never its text.
    const docHash = await gc.referenceDocHash('guide text, never saved');
    const heur = gc.buildProvenance({ generator: 'heuristic', allowlistVersion: check.allowlistVersion, referenceDoc: { name: 'guide.txt', hash: docHash } });
    const res2 = await bridge.engineSaveGenerated(files, {
        platform: 'Example OS', software_version: 'unknown', command: 'show ports', template, schema: null, provenance: heur,
        samples: samples.map(s => ({ name: s.name, text: s.text, expect_empty: false })), created: '2026-12-03T10:00:00Z',
    });
    assert.equal(res2.error, '', JSON.stringify(res2.problems));
    const m2 = new TextDecoder().decode(res2.files[templatesFile(res2.result.path)]);
    assert.match(m2, /generator: heuristic\n/);
    assert.doesNotMatch(m2, /model_id/);
    assert.match(m2, new RegExp(`reference_doc:\\n\\s+name: guide.txt\\n\\s+hash: ${docHash}`));
    assert.doesNotMatch(m2, /never saved/);

    // A hybrid with an older allowlist; unknown generators and versions are refused.
    const hyb = await bridge.engineSaveGenerated(files, {
        platform: 'Example OS', software_version: 'unknown', command: 'show ports', template, schema: null,
        provenance: gc.buildProvenance({ generator: 'hybrid', modelId: 'm', allowlistVersion: 1 }),
        samples: [], created: '2026-12-03T10:00:00Z',
    });
    assert.equal(hyb.error, '');
    assert.match(new TextDecoder().decode(hyb.files[templatesFile(hyb.result.path)]), /generator: hybrid\n[\s\S]*allowlist_version: 1\n/);
    for (const bad of [{ generator: 'human' }, { generator: 'model', model_id: 'm', allowlist_version: 99 }, { generator: 'hybrid' }]) {
        const r = await bridge.engineSaveGenerated(files, {
            platform: 'Example OS', software_version: 'unknown', command: 'show ports', template, schema: null, provenance: bad,
            samples: [], created: '2026-12-03T10:00:00Z',
        });
        assert.notEqual(r.error, '', JSON.stringify(bad));
    }
}));

test('normalizeSamples names samples validly and distinctly', () => {
    assert.deepEqual(gc.normalizeSamples(['a', { name: 'Edge 1', text: 'b' }, { name: 'edge-1', text: 'c' }, { name: '!!', text: 'd', expect_empty: true }]), [
        { name: 'sample-1', text: 'a', expect_empty: false },
        { name: 'edge-1', text: 'b', expect_empty: false },
        { name: 'sample-3', text: 'c', expect_empty: false },
        { name: 'sample-4', text: 'd', expect_empty: true },
    ]);
});

// -------------------------------------------------- allowlist v4 (#561)

test('legendPairs reads a legend line as gate 1 checks it', () => {
    const { legendPairs } = gc._internal;
    assert.deepEqual(legendPairs('Codes: L - local, C - connected, S - static'), [
        { key: 'L', meaning: 'local' }, { key: 'C', meaning: 'connected' }, { key: 'S', meaning: 'static' }]);
    assert.deepEqual(legendPairs('       IA - OSPF inter area, + - replicated route   '), [
        { key: 'IA', meaning: 'OSPF inter area' }, { key: '+', meaning: 'replicated route' }]);
    assert.deepEqual(legendPairs('* - active   D - dynamic   S - static'), [
        { key: '*', meaning: 'active' }, { key: 'D', meaning: 'dynamic' }, { key: 'S', meaning: 'static' }]);
    assert.deepEqual(legendPairs('o - ODR, P - periodic downloaded static route'), [
        { key: 'o', meaning: 'ODR' }, { key: 'P', meaning: 'periodic downloaded static route' }]);
    // No " - " between words: no pair.
    assert.deepEqual(legendPairs('Gateway of last resort is not set'), []);
    assert.deepEqual(legendPairs('a-b c-d'), []);
    // A meaning ends where the legend's entry ends: at "," or ";", or two
    // or more blanks, before the next "KEY - ", or at the line's end
    // (#570 review).
    assert.deepEqual(legendPairs('Codes: C - connected route - x, L - local'), [
        { key: 'C', meaning: 'connected route - x' }, { key: 'L', meaning: 'local' }]);
    assert.deepEqual(legendPairs('Codes: S - Switch - Layer 2, L - local'), [
        { key: 'S', meaning: 'Switch - Layer 2' }, { key: 'L', meaning: 'local' }]);
    assert.deepEqual(legendPairs('        U - in use      N - not in use, no aggregation'), [
        { key: 'U', meaning: 'in use' }, { key: 'N', meaning: 'not in use, no aggregation' }]);
    assert.deepEqual(legendPairs('        I - stand-alone s - suspended'), [
        { key: 'I', meaning: 'stand-alone s - suspended' }]);
    assert.deepEqual(legendPairs('Codes: C - connected; L - local,'), [
        { key: 'C', meaning: 'connected' }, { key: 'L', meaning: 'local' }]);
    assert.deepEqual(legendPairs('Q: U - Untagged, T - Tagged'), [
        { key: 'U', meaning: 'Untagged' }, { key: 'T', meaning: 'Tagged' }]);
});

test('legendTables names no table after a one-letter label', () => {
    const text = `Codes: * - Default VLAN, G - GVRP VLANs, R - Remote Port Mirroring VLANs, P - Primary, C - Community, I - Isolated
       O - Openflow
Q: U - Untagged, T - Tagged
   x - Dot1x untagged, X - Dot1x tagged
   G - GVRP tagged, M - Vlan-stack, H - VSN tagged

    NUM    Status    Description                     Q Ports
*   1      Active                                    U Po1(Te 0/0)
    10     Active                                    T Te 0/1
    20     Active                                    U Te 0/2
`;
    const tpl = gc.heuristicTemplate([{ name: 'v', text }]);
    assert.match(tpl, /<lookup name="(codes|legend)" load="json">\n\{"U":"Untagged","T":"Tagged",/);
    assert.doesNotMatch(tpl, /<lookup name="q"|lookup\("q"/);
});

const LEGEND_ROUTES = `Route codes
   C - connected, L - local, S - static
   O - OSPF, B - BGP

C    192.0.2.0/24 is directly connected, Ethernet0
L    192.0.2.1/32 is directly connected, Ethernet0
C    198.51.100.0/24 is directly connected, Ethernet1
L    198.51.100.1/32 is directly connected, Ethernet1
`;

test('heuristicTemplate reads a code column through a lookup built from the legend it ignores', withEngine(async (t, bridge) => {
    const samples = [{ name: 'r1', text: LEGEND_ROUTES }];
    const tpl = gc.heuristicTemplate(samples);
    // The legend's second line is the void group's too, not a data group's (#576).
    assert.match(tpl, /<lookup name="legend" load="json">\n\{"C":"connected","L":"local","S":"static","O":"OSPF","B":"BGP"\}\n<\/lookup>/);
    assert.doesNotMatch(tpl, /<group name="cs/);
    // The code column (#605): one capture of the legend keys' characters.
    assert.match(tpl, /\{\{ protocol \| re\("\[BCLOS\]\{1,4\}\(\?: \+\[BCLOS\]\{1,3\}\)\?"\) \| lookup\("legend", add_field="protocol_meaning"\) \| _start_ \}\}/);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.equal(r.allowlistVersion, await gc.latestAllowlistVersion(bridge));
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const rows = JSON.stringify(r.samples[0].output);
    assert.match(rows, /"protocol":"C"[^}]*"protocol_meaning":"connected"|"protocol_meaning":"connected"[^}]*"protocol":"C"/);
    assert.match(rows, /"protocol_meaning":"local"/);
}));

test('a "Codes:" legend line is the void group\'s, not a label: value data line, and a lookup reads it (#576)', withEngine(async (t, bridge) => {
    // Before #576 the line was read as data, so no lookup could read it.
    const samples = [{ name: 'r1', text: 'Codes: C - connected, L - local\n\nC    192.0.2.0/24 is directly connected, Ethernet0\nL    192.0.2.1/32 is directly connected, Ethernet0\n' }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /<group void="">\nCodes: C - connected, L - local \{\{ _start_ \}\}\n<\/group>/);
    assert.match(tpl, /<lookup name="codes" load="json">\n\{"C":"connected","L":"local"\}\n<\/lookup>/);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    assert.doesNotMatch(JSON.stringify(r.samples[0].output), /connected, L/);
}));

// #570 review 2: a meaning that holds what reads as the next entry (a
// tab, or ", KEY - " / ", TWO WORDS - ", or the same after two blanks;
// #570 review 3) is one gate 1 refuses, so the heuristic drops the pair.
const LEGEND_SWALLOW = `Codes: S - static, E - EGP
       C - connected, L - local, B - BGP, B I - iBGP, R - RIP\tD - EIGRP, O - OSPF, M - mobile  I A - inter area

C    192.0.2.0/24 is directly connected, Ethernet0
L    192.0.2.1/32 is directly connected, Ethernet0
C    198.51.100.0/24 is directly connected, Ethernet1
L    198.51.100.1/32 is directly connected, Ethernet1
`;

test('heuristicTemplate drops a legend pair whose meaning swallows the next entry', withEngine(async (t, bridge) => {
    const samples = [{ name: 'r1', text: LEGEND_SWALLOW }];
    const tpl = gc.heuristicTemplate(samples);
    const table = /<lookup name="(\w+)" load="json">\n(.*)\n<\/lookup>/.exec(tpl);
    assert.ok(table, tpl);
    const pairs = JSON.parse(table[2]);
    assert.equal(pairs.C, 'connected');
    assert.equal(pairs.L, 'local');
    assert.equal(pairs.O, 'OSPF');
    assert.equal(pairs.B, undefined);
    assert.equal(pairs.R, undefined);
    assert.equal(pairs.M, undefined);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.deepEqual(r.gate1.failures.filter(f => f.rule === 'allowlist'), []);
}));

// #570 review 2: show port-channel summary's legend, read as data by a
// group, has a column of "-": "-" is a key itself ("- - Out-of-Sync"), but
// that column is the legend's dashes, not a code.
const LEGEND_DASH_COLUMN = `Flags
------------------------ ---------------------------- -------------------------
   a - LACP Active            p - LACP Passive           * - static fallback
   F - Fallback enabled       f - Fallback configured    ^ - individual fallback
   U - In Use                 D - Down
   + - In-Sync                - - Out-of-Sync            i - incompatible with agg
   P - bundled in Po          s - suspended              G - Aggregable
   I - Individual             S - ShortTimeout           w - wait for agg

Number of channels in use: 2
Number of aggregators: 2

   Port-Channel       Protocol    Ports
------------------ ------------- -----------------
   Po1(U)             LACP(a)     Et1(PG+) Et2(PG+)
   Po2(U)             LACP(a)     Et3(PG+) Et4(PG+)
`;

test('heuristicTemplate adds no lookup on a legend\'s own dash column', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'a', text: LEGEND_DASH_COLUMN },
        { name: 'b', text: LEGEND_DASH_COLUMN.replace('D - Down\n', 'D - Down\n   C - Transmit disabled      M - Exceeds maximum weight\n') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /<lookup|lookup\(/);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.deepEqual(r.gate1.failures.filter(f => f.rule === 'allowlist'), []);
}));

// #576: show etherchannel summary's legend (invented ports and counts).
// Lines of two or more "KEY - meaning" entries ("U - in use  N - not in
// use, no aggregation", "R - Layer3  S - Layer2") were read as data rows of
// groups of their own, and a lookup put on their key column.
const LEGEND_ETHERCHANNEL = `Flags:  D - down        P - bundled in port-channel
        I - stand-alone s - suspended
        H - Hot-standby (LACP only)
        R - Layer3      S - Layer2
        U - in use      N - not in use, no aggregation
        f - failed to allocate aggregator

        M - not in use, no aggregation due to minimum links not met
        u - unsuitable for bundling
        d - default port

Number of channel-groups in use: 3
Number of aggregators:           3

Group  Port-channel  Protocol    Ports
------+-------------+-----------+-----------------------------------------------
2      Po2(SU)         LACP      Te1/4(P)       Te2/4(P)
5      Po5(SU)         LACP      Te1/5(P)       Te2/5(P)
9      Po9(SU)         LACP      Te3/1(P)
`;

test('heuristicTemplate voids legend lines: no data group reads them, no lookup on them (#576)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'a', text: LEGEND_ETHERCHANNEL },
        { name: 'b', text: LEGEND_ETHERCHANNEL.replace('U - in use      N - not in use, no aggregation', 'U - in use      f - failed to allocate aggregator').replace(/\n9 .*\n/, '\n') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    const voided = ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '');
    const legends = samples.flatMap(s => s.text.split('\n')).filter(l => gc._internal.legendPairs(l).length >= 2);
    assert.ok(legends.length >= 6, legends.join('\n'));
    // Every legend line is the void group's.
    legends.forEach(l => assert.ok(voided.includes(l.trim().replace(/\s+/g, ' ')), `not voided: ${l}\n${tpl}`));
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    const out = JSON.stringify(r.samples.map(s => s.output));
    // No record holds a legend's text.
    for (const word of ['Layer3', 'Layer2', 'stand-alone', 'Hot-standby', 'in use', 'suspended']) {
        assert.doesNotMatch(out, new RegExp(`"[^"]*${word}[^"]*"`), `${word} read as data:\n${tpl}\n${out}`);
    }
    // The port-channel rows are still read.
    assert.match(out, /Po2\(SU\)/);
    assert.match(out, /Te3\/1\(P\)/);
}));

test('a table row of "-" cells is no legend line (#576)', () => {
    const { isLegendLine } = gc._internal;
    assert.equal(isLegendLine('        U - in use      N - not in use, no aggregation'), true);
    assert.equal(isLegendLine('Flags:  D - down        P - bundled in port-channel'), true);
    assert.equal(isLegendLine('        R - Layer3      S - Layer2'), true);
    assert.equal(isLegendLine('Codes: L - local, C - connected, S - static'), true);
    assert.equal(isLegendLine('   + - In-Sync                - - Out-of-Sync            i - incompatible with agg'), true);
    assert.equal(isLegendLine('        u - unsuitable for bundling'), false);
    assert.equal(isLegendLine('1    enet  100001     1500  -      -      -        -    -        0      0'), false);
    assert.equal(isLegendLine('  1/1/1      en    en    1000   Full     -     DIS  10000    Full     -    AUTO  en   dis'), false);
    assert.equal(isLegendLine('111               -                    te1/0/1,te1/0/4                    -               permanent     Required'), false);
    assert.equal(isLegendLine('       -     -  eth  02aa-bbcc-0001 dynamic  0 /1 /1   -    -           1'), false);
    assert.equal(isLegendLine('2     -      *CE6850-48S4Q-EI    Offline  -     Unregistered -         NA'), false);
});

// #576 review: a client-status record (invented names and ports) whose
// "Auth Precedence" value is written as "KEY - meaning" entries.
const AUTH_STATUS = precedence => ['a1', 'a2'].map((h, n) => `Client 02:aa:bb:cc:00:0${n + 1}, host-${h}
============================
  Session Details
  ---------------
    Port         : 1/1/${n + 4}
    Session Time : 53409${n}6s

  Authentication Details
  ----------------------
    Status          : mac-auth Authenticated
    Auth Precedence : ${precedence}

  Authorization Details
  ----------------------
    Role   : role-a
    Status : Applied
`).join('\n');

test('a label : value line among padded ones, or whose entries change meaning, is data, not a legend (#576 review)', withEngine(async (t, bridge) => {
    const one = [{ name: 'a', text: AUTH_STATUS('mac-auth - Authenticated, dot1x - Not attempted') }];
    const two = one.concat([{ name: 'b', text: AUTH_STATUS('dot1x - Authenticated, mac-auth - Not attempted') }]);
    for (const samples of [one, two]) {
        const tpl = gc.heuristicTemplate(samples);
        assert.doesNotMatch(tpl, /Auth Precedence : mac-auth - Authenticated/, tpl);
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
        assert.equal(r.error, '');
        assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
        const out = JSON.stringify(r.samples.map(s => s.output));
        assert.match(out, /"auth_precedence":"mac-auth - Authenticated, dot1x - Not attempted"/, tpl);
        if (samples.length === 2) assert.match(out, /"auth_precedence":"dot1x - Authenticated, mac-auth - Not attempted"/, tpl);
    }
}));

test('markLegends: a lone labelled line is data only among padded label : value lines; a label whose keys change meaning is data (#576 review)', () => {
    const { markLegends, lineInfo } = gc._internal;
    const marked = (text, varying) => {
        const lines = text.split('\n').map((raw, i) => lineInfo(raw, 's', i));
        markLegends(lines, varying);
        return lines.filter(L => L.legend).map(L => L.raw.trim());
    };
    // Among padded label : value lines: data.
    assert.deepEqual(marked('    Status          : mac-auth Authenticated\n    Auth Precedence : mac-auth - Authenticated, dot1x - Not attempted\n'), []);
    // A legend with a space before its colon stays one: by itself past
    // blank lines, with lines of its own under it, or among other legends.
    assert.deepEqual(marked('02:aa:bb:cc:00:01  v101(0101) 0000  d m P  1:1\n\nFlags : d - Dynamic, s - Static, p - Permanent,\n        x - IPX, l - lockdown MAC\n'),
        ['Flags : d - Dynamic, s - Static, p - Permanent,', 'x - IPX, l - lockdown MAC']);
    assert.deepEqual(marked(' Status codes  : u - used, s - suppressed, h - history\n Origin codes  : i - IGP, e - EGP, ? - incomplete\n'),
        ['Status codes  : u - used, s - suppressed, h - history', 'Origin codes  : i - IGP, e - EGP, ? - incomplete']);
    assert.deepEqual(marked('\nCodes : C - connected, S - static\n\n'), ['Codes : C - connected, S - static']);
    // A label in varying (its keys change meaning) is no legend's.
    assert.deepEqual(marked('\nAuth Precedence : mac-auth - Authenticated, dot1x - Not attempted\n\n', new Set(['Auth Precedence'])), []);});

test('a legend whose meanings differ only in case across samples stays a legend (#576 review)', () => {
    const tpl = gc.heuristicTemplate([
        { name: 'a', text: 'Flags: X - disabled, I - invalid, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.6/30       192.0.2.4       ether1\n 1 D 198.51.100.53/24   198.51.100.0    lte1\n' },
        { name: 'b', text: 'Flags: X - DISABLED, I - INVALID, D - DYNAMIC\n #   ADDRESS            NETWORK         INTERFACE\n 0   203.0.113.6/30     203.0.113.4     ether2\n 2 X 203.0.113.99/27    203.0.113.96    ether3\n' },
    ]);
    const voided = ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '');
    assert.match(voided, /Flags: X - disabled, I - invalid, D - dynamic/, tpl);
    assert.match(voided, /Flags: X - DISABLED, I - INVALID, D - DYNAMIC/, tpl);
    assert.doesNotMatch(tpl, /\{\{ flags/, tpl);
});

test('a legend line whose meaning runs on over a misspelt entry in one sample stays a legend (#576 review)', () => {
    const rows = '\nDevice ID        Local Intrfce     Holdtme    Capability  Platform  Port ID\nedge-a           Gig 0/1           151             R S I  C3750     Gig 0/2\n';
    const tpl = gc.heuristicTemplate([
        { name: 'a', text: 'Capability Codes: R - Router, T - Trans Bridge, B- Source Route Bridge\n                  S - Switch, H - Host, I - IGMP, r - Repeater, P - Phone\n' + rows },
        { name: 'b', text: 'Capability Codes: R - Router, T - Trans Bridge, B - Source Route Bridge\n                  S - Switch, H - Host, I - IGMP, r - Repeater, P - Phone\n' + rows.replace('edge-a', 'edge-b') },
    ]);
    const voided = ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '');
    assert.match(voided, /Capability Codes: R - Router, T - Trans Bridge, B- Source Route Bridge/, tpl);
    assert.match(voided, /Capability Codes: R - Router, T - Trans Bridge, B - Source Route Bridge/, tpl);
});

test('heuristicTemplate puts no lookup on a column whose code starts a legend\'s two-word key (#576 review)', withEngine(async (t, bridge) => {
    // "B E" rows: col1 "B" is no "B - Other BGP Routes".
    const samples = [{ name: 'r', text: `Codes: C - connected, S - static, K - kernel,
       O - OSPF, IA - OSPF inter area, B - Other BGP Routes,
       B I - iBGP, B E - eBGP, R - RIP, A B - BGP Aggregate

Gateway of last resort is not set

 B E    192.0.2.0/24 [200/0] via 198.51.100.5, Ethernet18
 B E    192.0.2.64/26 [200/0] via 198.51.100.5, Ethernet18
 C      203.0.113.0/30 is directly connected, Ethernet20
 B I    192.0.2.128/25 [200/0] via 198.51.100.9, Ethernet19
 C      203.0.113.8/30 is directly connected, Ethernet21
` }];
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const out = JSON.stringify(r.samples[0].output);
    assert.match(out, /192\.0\.2\.128\/25/);
    assert.doesNotMatch(out, /Other BGP Routes/, tpl);
}));

test('heuristicTemplate drops a key that means one thing on one ignored or labelled line and another elsewhere (#576 review)', withEngine(async (t, bridge) => {
    // "i - internal" on the Status codes line, "i - IGP" on the Origin
    // codes line: the status column's "i" is no IGP.
    const samples = [{ name: 'b', text: `BGP table version is 22, local router ID is 192.0.2.1
Status codes: s suppressed, d damped, h history, * valid, > best, i - internal,
              r RIB-failure, S Stale, m multipath, b backup-path, x best-external
Origin codes: i - IGP, e - EGP, ? - incomplete

   Network          Next Hop            Metric LocPrf Weight Path
*  i 192.0.2.0/24   203.0.113.2              0    100      0 i
*> i 198.51.100.0/24 203.0.113.2             0    100      0 i
*  i 203.0.113.0/24 203.0.113.4              0    100      0 e
*> i 203.0.113.64/26 203.0.113.4             0    100      0 i
` }];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /"i":"IGP"/, tpl);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const out = JSON.stringify(r.samples[0].output);
    assert.match(out, /203\.0\.113\.64\/26/);
    assert.doesNotMatch(out, /IGP/, tpl);
}));

test('a legend whose first line is led by words is voided with its next line (#576 review)', withEngine(async (t, bridge) => {
    const legend = ['MAC flags (S - static MAC, D - dynamic MAC, L - locally learned, P - Persistent static, C - Control MAC',
        '           SE - statistics enabled, NM - non configured MAC, R - remote PE MAC, O - ovsdb MAC)'];
    const samples = [{ name: 'm', text: `
${legend.join('\n')}


Ethernet switching table : 3 entries, 3 learned
Routing instance : default-switch
    Vlan                MAC                 MAC         Age    Logical                NH        RTR
    name                address             flags              interface              Index     ID
    Vlan2               02:aa:bb:cc:00:30   DR            -   ae3.0                  0         0
    Vlan100             02:aa:bb:cc:00:cd   DL            -   xe-0/0/51:0.0          0         0
    Vlan1011            02:aa:bb:cc:00:07   DL            -   ae100.0                0         0
` }];
    assert.equal(gc._internal.isLegendLine(legend[0]), true);
    // A lead of words with two blanks in a row is a table row's.
    assert.equal(gc._internal.isLegendLine('Gi0/1  up, A - one, B - two'), false);
    const tpl = gc.heuristicTemplate(samples);
    const voided = ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '');
    legend.forEach(l => assert.ok(voided.includes(l.trim().replace(/\s+/g, ' ')), `not voided: ${l}\n${tpl}`));
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    const out = JSON.stringify(r.samples[0].output);
    assert.doesNotMatch(out, /static MAC|ovsdb/, tpl);
    assert.match(out, /02:aa:bb:cc:00:07/);
}));

test('legendTables reads no legend line a data line matches (#576 review)', () => {
    const { legendTables, lineInfo } = gc._internal;
    const lines = ['C - connected, S - static', '', 'S    192.0.2.0/24'].map((raw, i) => lineInfo(raw, 's', i));
    const L = lines[0];
    const ctx = groups => ({ voidLines: [L], voidTextOf: new Map([[L, 'legend']]), voids: new Map([['legend', true]]), groups });
    // Ignored and read by no data line: a table.
    assert.deepEqual(legendTables(ctx([]), [lines]).map(t => [t.name, [...t.pairs]]), [['legend', [['C', 'connected'], ['S', 'static']]]]);
    // A data line that matches it too ("{{ code }} {{ rest | ORPHRASE }}"):
    // its pairs are data, which gate 1 wouldn't allow as a table's.
    const catchAll = { indent: '', parts: [{ name: 'code', type: 'word' }, { name: 'rest', type: 'phrase' }] };
    assert.deepEqual(legendTables(ctx([{ lines: [catchAll], children: [] }]), [lines]), []);
});

const OPT_MAC_TABLE = `Address          Age  MAC Address     State       Interface
192.0.2.1          5  02aa.bbcc.0001  Reachable   Gi0/1
192.0.2.2          -                  Incomplete  Gi0/2
192.0.2.3         10  02aa.bbcc.0003  Reachable   Gi0/3
`;

test('heuristicTemplate writes an optional MAC as a <vars> regex with its alternation', withEngine(async (t, bridge) => {
    const samples = [{ name: 'arp', text: OPT_MAC_TABLE }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /^<vars>\nOPT_MAC = "\(\?:\(\?:\[0-9a-fA-F\]\{2\}\[:\.-\]\)\{5\}\[0-9a-fA-F\]\{2\}\|\(\?:\[0-9a-fA-F\]\{4\}\[:\.-\]\)\{2\}\[0-9a-fA-F\]\{4\}\)\?"\n<\/vars>\n/);
    assert.match(tpl, /\{\{ mac_address \| re\("OPT_MAC"\) \}\}/);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '');
    assert.ok(r.gate1.passed, JSON.stringify(r.gate1.failures));
    assert.equal(r.unmatched, 0);
    const out = JSON.stringify(r.samples[0].output);
    assert.match(out, /"mac_address":"02aa.bbcc.0001"/);
    assert.match(out, /"mac_address":""/);
}));
