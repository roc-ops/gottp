// Tests for Generate's notequal() under allowlist v6 (#889): where a
// table header line's cell would be kept off a data line by TTP's
// exclude("<first word>"), which drops every value holding that word,
// Generate writes notequal("<the whole cell>") instead, which drops only
// the header's exact value. Under allowlist version 5 or older (or none
// given) templates are unchanged. Everything runs through the real wasm
// engine; the Python TTP check runs when GOTTP_PYTHON names a Python with
// ttp. Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { execFileSync } = require('node:child_process');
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

const lines = (...ls) => ls.join('\n') + '\n';

// Two tables whose header lines a row line also reads ("Clock  Model  Hw
// Status" by the clock rows' line), and a label line of another sample.
const SAMPLES = [
    {
        name: 'env',
        text: lines(
            'Clock           Model                Hw         Status',
            'A               Clock Module         --         NotSupported/None',
            '',
            'Fan             Model                Hw         Status',
            'Fan1(sys_fan1)  QX7-C7004-FAN        1.0        Ok'),
    },
    {
        name: 'env2',
        text: lines(
            'Power Supply:',
            'Power Supply redundancy mode (operational)               PS-Redundant',
            '',
            'Total Power Capacity (based on configured mode)             650.00 W'),
    },
];

const clockLine = tpl => tpl.split('\n').find(l => l.startsWith('{{ clock '));

async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const blank = text.split('\n').map(l => l.trim() === '');
    const unmatched = p.sourceMap.Inputs.Default_Input.Lines
        .filter(L => !blank[L.LineNumber] && !(L.Matches || []).length).map(L => L.LineNumber + 1);
    return { data: p.data, unmatched };
}

test('#889: under allowlist v6 a header cell is dropped by notequal() of the whole cell, not exclude() of its word', () => {
    const tpl = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 6 });
    const line = clockLine(tpl);
    assert.ok(line, tpl);
    assert.match(line, /\{\{ model .*\| notequal\("Model"\)/, tpl);
    assert.doesNotMatch(line, /exclude\("Model"\)/, tpl);
});

test('#889: under allowlist v5, or none given, the template is unchanged (exclude())', () => {
    const v5 = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 5 });
    const none = gc.heuristicTemplate(SAMPLES);
    assert.equal(none, v5);
    assert.doesNotMatch(v5, /notequal\(/, v5);
    assert.match(clockLine(v5), /\{\{ model .*\| exclude\("Model"\)/, v5);
    // v6 differs from it in that guard only.
    const v6 = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 6 });
    assert.equal(v6.replace('notequal("Model")', 'exclude("Model")'), v5);
});

test('#889: notequal() needs a table header line of two or more cells, the value one whole cell of it', () => {
    // A one-cell line the heuristic reads as a header (single spaces) keeps exclude().
    const one = gc.heuristicTemplate([{ name: 's', text: lines('Clock Model Hw Status', 'A  Clock Module  --  NotSupported/None', 'B  Clock Module  --  NotSupported/None') }], { allowlistVersion: 6 });
    const five = gc.heuristicTemplate([{ name: 's', text: lines('Clock Model Hw Status', 'A  Clock Module  --  NotSupported/None', 'B  Clock Module  --  NotSupported/None') }], { allowlistVersion: 5 });
    assert.equal(one, five);
});

test('#889: the v6 template passes gate 1 as the v5 one does, and reads a model holding the header word', withEngine(async (t, bridge) => {
    const v6 = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 6 });
    const v5 = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 5 });
    const strip = r => r.failures.map(f => Object.assign({}, f, { fingerprint: 0, template_text: 0, message: f.message.replace(/notequal\("Model"\)|exclude\("Model"\)/g, 'X') }));
    const r6 = await gc.checkCandidate(bridge, { samples: SAMPLES }, v6, { generator: 'heuristic', allowlistVersion: 6 });
    const r5 = await gc.checkCandidate(bridge, { samples: SAMPLES }, v5, { generator: 'heuristic', allowlistVersion: 5 });
    assert.deepEqual(r6.failures.filter(f => /notequal/.test(f.message)), [], JSON.stringify(r6.failures));
    assert.deepEqual(strip(r6), strip(r5));
    // The samples read the same.
    for (const s of SAMPLES) assert.deepEqual((await parse(bridge, v6, s.text)).data, (await parse(bridge, v5, s.text)).data, s.name);
    // An unseen clock whose model holds "Model": exclude() drops it, notequal() keeps it.
    const unseen = lines('Clock           Model                Hw         Status', 'C               Model 9 Clock        --         Ok');
    const a = await parse(bridge, v6, unseen);
    const b = await parse(bridge, v5, unseen);
    assert.deepEqual(a.unmatched, [], JSON.stringify(a));
    assert.match(JSON.stringify(a.data), /"model":"Model 9 Clock"/, JSON.stringify(a.data));
    assert.doesNotMatch(JSON.stringify(b.data), /Model 9 Clock/, JSON.stringify(b.data));
    assert.deepEqual(b.unmatched, [2]);
    // The header line itself still makes no record.
    assert.doesNotMatch(JSON.stringify(a.data), /"model":"Model"/, JSON.stringify(a.data));
}));

test('#889: the Python TTP export keeps notequal(), and Python TTP reads the samples as gottp does', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SAMPLES, { allowlistVersion: 6 });
    const res = await bridge.exportTTP(tpl);
    assert.match(res.template, /notequal\("Model"\)/, res.template);
    const py = process.env.GOTTP_PYTHON;
    if (!py || !fs.existsSync(py)) {
        t.skip('GOTTP_PYTHON is not set to a Python with ttp');
        return;
    }
    const script = 'import sys,json\nfrom ttp import ttp\nd=json.load(sys.stdin)\np=ttp(data=d["text"],template=d["tpl"])\np.parse()\nprint(json.dumps(p.result()[0]))';
    for (const text of [SAMPLES[0].text, lines('Clock           Model                Hw         Status', 'C               Model 9 Clock        --         Ok')]) {
        const got = JSON.parse(execFileSync(py, ['-I', '-c', script], { input: JSON.stringify({ tpl: res.template, text }) }).toString());
        const want = (await parse(bridge, res.template, text)).data;
        assert.deepEqual(got, want, res.template);
    }
}));
